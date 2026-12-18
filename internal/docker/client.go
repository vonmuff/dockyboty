package docker

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// UnixClient communicates directly with the Docker Engine API over a Unix domain socket.
type UnixClient struct {
	baseURL      string
	apiClient    *http.Client
	streamClient *http.Client
}

// NewClient creates a Docker Engine API client backed by the given Unix socket path.
func NewClient(socketPath string) *UnixClient {
	if socketPath == "" {
		socketPath = "/var/run/docker.sock"
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socketPath)
		},
		MaxIdleConns:    10,
		IdleConnTimeout: 30 * time.Second,
	}
	return newClientWithHTTP(
		"http://docker",
		&http.Client{Transport: transport, Timeout: 15 * time.Second},
		&http.Client{Transport: transport},
	)
}

func newClientWithHTTP(baseURL string, apiClient, streamClient *http.Client) *UnixClient {
	return &UnixClient{
		baseURL:      strings.TrimRight(baseURL, "/"),
		apiClient:    apiClient,
		streamClient: streamClient,
	}
}

func validateID(id string) error {
	if id == "" || len(id) > 128 {
		return ErrInvalidID
	}
	for _, r := range id {
		isValid := (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') ||
			r == '_' || r == '-' || r == '.'
		if !isValid {
			return ErrInvalidID
		}
	}
	if strings.Contains(id, "..") {
		return ErrInvalidID
	}
	return nil
}

// ListContainers returns all containers (running and stopped).
func (c *UnixClient) ListContainers(ctx context.Context) ([]Container, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/containers/json?all=1", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.apiClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, readDockerError(resp)
	}

	var raw []struct {
		ID      string   `json:"Id"`
		Names   []string `json:"Names"`
		Image   string   `json:"Image"`
		State   string   `json:"State"`
		Status  string            `json:"Status"`
		Created int64             `json:"Created"`
		Labels  map[string]string `json:"Labels"`
		Ports   []struct {
			PrivatePort uint16 `json:"PrivatePort"`
			PublicPort  uint16 `json:"PublicPort"`
			Type        string `json:"Type"`
		} `json:"Ports"`
		NetworkSettings struct {
			Networks map[string]struct{} `json:"Networks"`
		} `json:"NetworkSettings"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, fmt.Errorf("decode containers list: %w", err)
	}

	out := make([]Container, 0, len(raw))
	for _, item := range raw {
		name := shortID(item.ID)
		if len(item.Names) > 0 {
			name = strings.TrimPrefix(item.Names[0], "/")
		}
		var ports []string
		seenPorts := make(map[string]struct{})
		for _, p := range item.Ports {
			var formatted string
			if p.PublicPort > 0 {
				formatted = fmt.Sprintf("%d->%d/%s", p.PublicPort, p.PrivatePort, p.Type)
			} else {
				formatted = fmt.Sprintf("%d/%s", p.PrivatePort, p.Type)
			}
			if _, ok := seenPorts[formatted]; !ok {
				seenPorts[formatted] = struct{}{}
				ports = append(ports, formatted)
			}
		}
		out = append(out, Container{
			ID:             item.ID,
			ShortID:        shortID(item.ID),
			Name:           name,
			Image:          item.Image,
			State:          item.State,
			Status:         item.Status,
			Created:        item.Created,
			Ports:          ports,
			Networks:       extractNetworkNames(item.NetworkSettings.Networks),
			ComposeProject: item.Labels["com.docker.compose.project"],
		})
	}

	// Keep running containers first, then alphabetical by name.
	sort.Slice(out, func(i, j int) bool {
		ri := out[i].State == "running"
		rj := out[j].State == "running"
		if ri != rj {
			return ri
		}
		return out[i].Name < out[j].Name
	})

	return out, nil
}

type rawInspect struct {
	ID           string `json:"Id"`
	Name         string `json:"Name"`
	Created      string `json:"Created"`
	RestartCount int    `json:"RestartCount"`
	State        struct {
		Status     string `json:"Status"`
		Running    bool   `json:"Running"`
		OOMKilled  bool   `json:"OOMKilled"`
		ExitCode   int    `json:"ExitCode"`
		StartedAt  string `json:"StartedAt"`
		FinishedAt string `json:"FinishedAt"`
		Health     *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
	Config struct {
		Image  string            `json:"Image"`
		Tty    bool              `json:"Tty"`
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	HostConfig struct {
		Memory int64 `json:"Memory"`
	} `json:"HostConfig"`
	NetworkSettings struct {
		Networks map[string]struct{} `json:"Networks"`
	} `json:"NetworkSettings"`
}

func (c *UnixClient) inspectRaw(ctx context.Context, id string) (rawInspect, error) {
	if err := validateID(id); err != nil {
		return rawInspect{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/containers/"+url.PathEscape(id)+"/json", nil)
	if err != nil {
		return rawInspect{}, err
	}
	resp, err := c.apiClient.Do(req)
	if err != nil {
		return rawInspect{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return rawInspect{}, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return rawInspect{}, readDockerError(resp)
	}

	var raw rawInspect
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return rawInspect{}, fmt.Errorf("decode inspect: %w", err)
	}
	return raw, nil
}

// InspectContainer returns detailed state and metadata for a single container.
func (c *UnixClient) InspectContainer(ctx context.Context, id string) (ContainerDetail, error) {
	raw, err := c.inspectRaw(ctx, id)
	if err != nil {
		return ContainerDetail{}, err
	}

	var createdUnix int64
	if t, err := time.Parse(time.RFC3339Nano, raw.Created); err == nil {
		createdUnix = t.Unix()
	}

	health := ""
	if raw.State.Health != nil {
		health = raw.State.Health.Status
	}

	return ContainerDetail{
		Container: Container{
			ID:       raw.ID,
			ShortID:  shortID(raw.ID),
			Name:     strings.TrimPrefix(raw.Name, "/"),
			Image:    raw.Config.Image,
			State:    raw.State.Status,
			Status:   raw.State.Status,
			Created:  createdUnix,
			Networks: extractNetworkNames(raw.NetworkSettings.Networks),
		},
		RestartCount:   raw.RestartCount,
		StartedAt:      raw.State.StartedAt,
		FinishedAt:     raw.State.FinishedAt,
		ExitCode:       raw.State.ExitCode,
		OOMKilled:      raw.State.OOMKilled,
		Health:         health,
		MemoryLimit:    raw.HostConfig.Memory,
		ComposeProject: raw.Config.Labels["com.docker.compose.project"],
		ComposeService: raw.Config.Labels["com.docker.compose.service"],
	}, nil
}

// ContainerStats fetches a one-shot CPU and memory snapshot via /containers/{id}/stats?stream=0.
func (c *UnixClient) ContainerStats(ctx context.Context, id string) (ContainerStats, error) {
	if err := validateID(id); err != nil {
		return ContainerStats{}, err
	}
	endpoint := c.baseURL + "/containers/" + url.PathEscape(id) + "/stats?stream=0"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ContainerStats{}, err
	}
	resp, err := c.apiClient.Do(req)
	if err != nil {
		return ContainerStats{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return ContainerStats{}, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return ContainerStats{}, readDockerError(resp)
	}

	var raw struct {
		CPUStats struct {
			CPUUsage struct {
				TotalUsage  uint64   `json:"total_usage"`
				PercpuUsage []uint64 `json:"percpu_usage"`
			} `json:"cpu_usage"`
			SystemCPUUsage uint64 `json:"system_cpu_usage"`
			OnlineCPUs     uint32 `json:"online_cpus"`
		} `json:"cpu_stats"`
		PreCPUStats struct {
			CPUUsage struct {
				TotalUsage uint64 `json:"total_usage"`
			} `json:"cpu_usage"`
			SystemCPUUsage uint64 `json:"system_cpu_usage"`
		} `json:"precpu_stats"`
		MemoryStats struct {
			Usage uint64            `json:"usage"`
			Limit uint64            `json:"limit"`
			Stats map[string]uint64 `json:"stats"`
		} `json:"memory_stats"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return ContainerStats{}, fmt.Errorf("decode container stats: %w", err)
	}

	var cpuPct float64
	if raw.CPUStats.CPUUsage.TotalUsage > raw.PreCPUStats.CPUUsage.TotalUsage &&
		raw.CPUStats.SystemCPUUsage > raw.PreCPUStats.SystemCPUUsage {
		cpuDelta := float64(raw.CPUStats.CPUUsage.TotalUsage - raw.PreCPUStats.CPUUsage.TotalUsage)
		sysDelta := float64(raw.CPUStats.SystemCPUUsage - raw.PreCPUStats.SystemCPUUsage)
		cpus := float64(raw.CPUStats.OnlineCPUs)
		if cpus == 0 {
			cpus = float64(len(raw.CPUStats.CPUUsage.PercpuUsage))
		}
		if cpus == 0 {
			cpus = 1
		}
		cpuPct = math.Round((cpuDelta/sysDelta)*cpus*1000) / 10
	}

	// Subtract inactive_file (cgroup v2) or cache (cgroup v1) to match `docker stats`.
	memUsed := raw.MemoryStats.Usage
	if inactive, ok := raw.MemoryStats.Stats["inactive_file"]; ok && memUsed >= inactive {
		memUsed -= inactive
	} else if cache, ok := raw.MemoryStats.Stats["cache"]; ok && memUsed >= cache {
		memUsed -= cache
	}

	var memPct float64
	if raw.MemoryStats.Limit > 0 {
		memPct = math.Round((float64(memUsed)/float64(raw.MemoryStats.Limit))*1000) / 10
	}

	return ContainerStats{
		CPUPercent: cpuPct,
		MemUsage:   memUsed,
		MemLimit:   raw.MemoryStats.Limit,
		MemPercent: memPct,
	}, nil
}

// StartContainer starts a stopped container (304 already started is treated as nil).
func (c *UnixClient) StartContainer(ctx context.Context, id string) error {
	return c.postAction(ctx, id, "start")
}

// StopContainer gracefully stops a running container (304 already stopped is treated as nil).
func (c *UnixClient) StopContainer(ctx context.Context, id string) error {
	return c.postAction(ctx, id, "stop?t=10")
}

// RestartContainer restarts a container.
func (c *UnixClient) RestartContainer(ctx context.Context, id string) error {
	return c.postAction(ctx, id, "restart?t=10")
}

func (c *UnixClient) postAction(ctx context.Context, id, actionPath string) error {
	if err := validateID(id); err != nil {
		return err
	}
	endpoint := c.baseURL + "/containers/" + url.PathEscape(id) + "/" + actionPath
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return err
	}
	resp, err := c.apiClient.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusOK, http.StatusNotModified:
		return nil
	case http.StatusNotFound:
		return ErrNotFound
	default:
		return readDockerError(resp)
	}
}

// StreamLogs opens a Docker log stream and emits parsed lines until EOF or ctx cancellation.
func (c *UnixClient) StreamLogs(ctx context.Context, id string, tail int, follow bool) (<-chan LogLine, <-chan error) {
	lines := make(chan LogLine, 64)
	errCh := make(chan error, 1)

	go func() {
		defer close(lines)
		defer close(errCh)

		raw, err := c.inspectRaw(ctx, id)
		if err != nil {
			errCh <- err
			return
		}

		if tail <= 0 {
			tail = 100
		}
		if tail > 2000 {
			tail = 2000
		}

		q := url.Values{}
		q.Set("stdout", "1")
		q.Set("stderr", "1")
		q.Set("timestamps", "1")
		q.Set("tail", strconv.Itoa(tail))
		if follow {
			q.Set("follow", "1")
		}

		endpoint := c.baseURL + "/containers/" + url.PathEscape(id) + "/logs?" + q.Encode()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			errCh <- err
			return
		}
		resp, err := c.streamClient.Do(req)
		if err != nil {
			if ctx.Err() == nil {
				errCh <- fmt.Errorf("%w: %v", ErrUnavailable, err)
			}
			return
		}
		defer resp.Body.Close()

		if resp.StatusCode == http.StatusNotFound {
			errCh <- ErrNotFound
			return
		}
		if resp.StatusCode != http.StatusOK {
			errCh <- readDockerError(resp)
			return
		}

		if raw.Config.Tty {
			err = readTTYLogs(ctx, resp.Body, lines)
		} else {
			err = readMultiplexedLogs(ctx, resp.Body, lines)
		}
		if err != nil && ctx.Err() == nil {
			errCh <- err
		}
	}()

	return lines, errCh
}

// WatchEvents streams Docker container lifecycle events until ctx is canceled.
func (c *UnixClient) WatchEvents(ctx context.Context) (<-chan Event, <-chan error) {
	events := make(chan Event, 32)
	errCh := make(chan error, 1)

	go func() {
		defer close(events)
		defer close(errCh)

		filters := url.QueryEscape(`{"type":["container"]}`)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/events?filters="+filters, nil)
		if err != nil {
			errCh <- err
			return
		}
		resp, err := c.streamClient.Do(req)
		if err != nil {
			if ctx.Err() == nil {
				errCh <- fmt.Errorf("%w: %v", ErrUnavailable, err)
			}
			return
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			errCh <- readDockerError(resp)
			return
		}

		dec := json.NewDecoder(resp.Body)
		for {
			var raw struct {
				Action string `json:"Action"`
				Time   int64  `json:"time"`
				Actor  struct {
					ID         string            `json:"ID"`
					Attributes map[string]string `json:"Attributes"`
				} `json:"Actor"`
			}
			if err := dec.Decode(&raw); err != nil {
				if err != io.EOF && ctx.Err() == nil {
					errCh <- err
				}
				return
			}

			ev := Event{
				Action:        raw.Action,
				ContainerID:   raw.Actor.ID,
				ContainerName: raw.Actor.Attributes["name"],
				Image:         raw.Actor.Attributes["image"],
				ExitCode:      raw.Actor.Attributes["exitCode"],
				Time:          raw.Time,
			}
			select {
			case events <- ev:
			case <-ctx.Done():
				return
			}
		}
	}()

	return events, errCh
}

func readTTYLogs(ctx context.Context, r io.Reader, out chan<- LogLine) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 512*1024)
	for scanner.Scan() {
		line := parseTimestampedLine("stdout", scanner.Text())
		select {
		case out <- line:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return scanner.Err()
}

func readMultiplexedLogs(ctx context.Context, r io.Reader, out chan<- LogLine) error {
	var header [8]byte
	for {
		if _, err := io.ReadFull(r, header[:]); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return nil
			}
			return err
		}

		stream := "stdout"
		if header[0] == 2 {
			stream = "stderr"
		}
		size := binary.BigEndian.Uint32(header[4:8])
		if size == 0 {
			continue
		}
		if size > 2*1024*1024 {
			return fmt.Errorf("docker log frame too large: %d bytes", size)
		}

		payload := make([]byte, size)
		if _, err := io.ReadFull(r, payload); err != nil {
			return err
		}

		text := strings.TrimRight(string(payload), "\r\n")
		for _, part := range strings.Split(text, "\n") {
			part = strings.TrimRight(part, "\r")
			line := parseTimestampedLine(stream, part)
			select {
			case out <- line:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}

func parseTimestampedLine(stream, raw string) LogLine {
	if ts, msg, ok := strings.Cut(raw, " "); ok && len(ts) >= 20 && strings.Contains(ts, "T") {
		if _, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			return LogLine{Stream: stream, Timestamp: ts, Message: msg}
		}
	}
	return LogLine{Stream: stream, Message: raw}
}

func readDockerError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var msg struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &msg); err == nil && msg.Message != "" {
		return fmt.Errorf("docker api (%d): %s", resp.StatusCode, msg.Message)
	}
	return fmt.Errorf("docker api (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
}

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// DiskUsage fetches Docker storage usage from GET /system/df.
func (c *UnixClient) DiskUsage(ctx context.Context) (DiskUsage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/system/df", nil)
	if err != nil {
		return DiskUsage{}, err
	}
	resp, err := c.apiClient.Do(req)
	if err != nil {
		return DiskUsage{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return DiskUsage{}, readDockerError(resp)
	}

	var raw struct {
		Images []struct {
			Size       int64 `json:"Size"`
			SharedSize int64 `json:"SharedSize"`
			Containers int64 `json:"Containers"`
		} `json:"Images"`
		Containers []struct {
			SizeRw int64 `json:"SizeRw"`
		} `json:"Containers"`
		Volumes []struct {
			UsageData *struct {
				Size int64 `json:"Size"`
			} `json:"UsageData"`
		} `json:"Volumes"`
		BuildCache []struct {
			Size int64 `json:"Size"`
		} `json:"BuildCache"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4*1024*1024)).Decode(&raw); err != nil {
		return DiskUsage{}, fmt.Errorf("decode docker df: %w", err)
	}

	var out DiskUsage
	out.ImagesCount = len(raw.Images)
	for _, img := range raw.Images {
		if img.Size > 0 {
			out.ImagesSize += img.Size
		}
		if img.Containers == 0 {
			out.UnusedImagesCount++
			reclaim := img.Size - img.SharedSize
			if reclaim < 0 {
				reclaim = img.Size
			}
			if reclaim > 0 {
				out.ImagesReclaimable += reclaim
			}
		}
	}
	for _, cnt := range raw.Containers {
		if cnt.SizeRw > 0 {
			out.ContainersSize += cnt.SizeRw
		}
	}
	for _, vol := range raw.Volumes {
		if vol.UsageData != nil && vol.UsageData.Size > 0 {
			out.VolumesSize += vol.UsageData.Size
		}
	}
	for _, bc := range raw.BuildCache {
		if bc.Size > 0 {
			out.BuildCacheSize += bc.Size
		}
	}
	return out, nil
}

// PruneImages removes all unused Docker images (not referenced by any container).
func (c *UnixClient) PruneImages(ctx context.Context) (PruneResult, error) {
	filters := url.QueryEscape(`{"dangling":["false"]}`)
	endpoint := c.baseURL + "/images/prune?filters=" + filters
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return PruneResult{}, err
	}
	resp, err := c.apiClient.Do(req)
	if err != nil {
		return PruneResult{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return PruneResult{}, readDockerError(resp)
	}

	var raw struct {
		ImagesDeleted []struct {
			Untagged string `json:"Untagged"`
			Deleted  string `json:"Deleted"`
		} `json:"ImagesDeleted"`
		SpaceReclaimed uint64 `json:"SpaceReclaimed"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2*1024*1024)).Decode(&raw); err != nil {
		return PruneResult{}, fmt.Errorf("decode prune images: %w", err)
	}

	deleted := 0
	for _, item := range raw.ImagesDeleted {
		if item.Untagged != "" {
			deleted++
		}
	}
	if deleted == 0 {
		for _, item := range raw.ImagesDeleted {
			if item.Deleted != "" {
				deleted++
			}
		}
	}
	return PruneResult{
		DeletedCount:   deleted,
		SpaceReclaimed: raw.SpaceReclaimed,
	}, nil
}

func extractNetworkNames(nets map[string]struct{}) []string {
	if len(nets) == 0 {
		return nil
	}
	names := make([]string, 0, len(nets))
	for name := range nets {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			names = append(names, trimmed)
		}
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)
	return names
}
