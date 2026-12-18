package docker

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"
)

// MockClient is an in-memory Docker Client for local UI development and testing without Docker.
type MockClient struct {
	mu               sync.Mutex
	containers       map[string]*ContainerDetail
	subscribers      map[chan Event]struct{}
	unusedImages     int
	unusedImageBytes int64
}

// NewMockClient creates a MockClient pre-populated with realistic sample containers.
func NewMockClient() *MockClient {
	now := time.Now()
	items := []*ContainerDetail{
		{
			Container: Container{
				ID:      "a1b2c3d4e5f60001a1b2c3d4e5f60001",
				ShortID: "a1b2c3d4e5f6",
				Name:    "nginx-proxy",
				Image:   "nginx:1.27-alpine",
				State:   "running",
				Status:  "Up 14 days",
				Created: now.Add(-14 * 24 * time.Hour).Unix(),
				Ports:    []string{"80->80/tcp", "443->443/tcp"},
				Networks: []string{"app_net", "edge"},
			},
			StartedAt:      now.Add(-14 * 24 * time.Hour).UTC().Format(time.RFC3339),
			Health:         "healthy",
			MemoryLimit:    128 * 1024 * 1024,
			ComposeProject: "infra",
			ComposeService: "nginx",
		},
		{
			Container: Container{
				ID:      "b2c3d4e5f6a10002b2c3d4e5f6a10002",
				ShortID: "b2c3d4e5f6a1",
				Name:    "dockyboty",
				Image:   "ghcr.io/vonmuff/dockyboty:latest",
				State:   "running",
				Status:  "Up 3 hours",
				Created: now.Add(-3 * time.Hour).Unix(),
				Ports:    []string{"8080->8080/tcp"},
				Networks: []string{"edge", "ops_net"},
			},
			StartedAt:      now.Add(-3 * time.Hour).UTC().Format(time.RFC3339),
			Health:         "healthy",
			MemoryLimit:    64 * 1024 * 1024,
			ComposeProject: "ops",
			ComposeService: "dockyboty",
		},
		{
			Container: Container{
				ID:      "c3d4e5f6a1b20003c3d4e5f6a1b20003",
				ShortID: "c3d4e5f6a1b2",
				Name:    "postgres-main",
				Image:   "postgres:16-alpine",
				State:   "running",
				Status:  "Up 6 days",
				Created: now.Add(-6 * 24 * time.Hour).Unix(),
				Ports:    []string{"5432/tcp"},
				Networks: []string{"app_net"},
			},
			RestartCount:   1,
			StartedAt:      now.Add(-6 * 24 * time.Hour).UTC().Format(time.RFC3339),
			Health:         "healthy",
			MemoryLimit:    384 * 1024 * 1024,
			ComposeProject: "app",
			ComposeService: "db",
		},
		{
			Container: Container{
				ID:      "d4e5f6a1b2c30004d4e5f6a1b2c30004",
				ShortID: "d4e5f6a1b2c3",
				Name:    "backup-worker",
				Image:   "alpine:3.20",
				State:   "exited",
				Status:  "Exited (0) 2 hours ago",
				Created:  now.Add(-24 * time.Hour).Unix(),
				Networks: []string{"app_net", "ops_net"},
			},
			FinishedAt:     now.Add(-2 * time.Hour).UTC().Format(time.RFC3339),
			ExitCode:       0,
			ComposeProject: "ops",
			ComposeService: "backup",
		},
	}

	m := &MockClient{
		containers:       make(map[string]*ContainerDetail, len(items)),
		subscribers:      make(map[chan Event]struct{}),
		unusedImages:     3,
		unusedImageBytes: 284 * 1024 * 1024,
	}
	for _, it := range items {
		it.Container.ComposeProject = it.ComposeProject
		m.containers[it.ID] = it
	}
	return m
}

func (m *MockClient) findLocked(id string) (*ContainerDetail, bool) {
	if c, ok := m.containers[id]; ok {
		return c, true
	}
	for _, c := range m.containers {
		if c.ShortID == id || c.Name == id {
			return c, true
		}
	}
	return nil, false
}

func (m *MockClient) emitLocked(ev Event) {
	for ch := range m.subscribers {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (m *MockClient) ListContainers(_ context.Context) ([]Container, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := make([]Container, 0, len(m.containers))
	for _, c := range m.containers {
		out = append(out, c.Container)
	}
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

func (m *MockClient) InspectContainer(_ context.Context, id string) (ContainerDetail, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	c, ok := m.findLocked(id)
	if !ok {
		return ContainerDetail{}, ErrNotFound
	}
	return *c, nil
}

func (m *MockClient) ContainerStats(_ context.Context, id string) (ContainerStats, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	c, ok := m.findLocked(id)
	if !ok {
		return ContainerStats{}, ErrNotFound
	}
	if c.State != "running" {
		return ContainerStats{}, nil
	}

	limit := uint64(c.MemoryLimit)
	if limit == 0 {
		limit = 1024 * 1024 * 1024
	}
	switch c.Name {
	case "nginx-proxy":
		return ContainerStats{CPUPercent: 0.3, MemUsage: 18 * 1024 * 1024, MemLimit: limit, MemPercent: 14.1}, nil
	case "dockyboty":
		return ContainerStats{CPUPercent: 0.1, MemUsage: 11 * 1024 * 1024, MemLimit: limit, MemPercent: 17.2}, nil
	case "postgres-main":
		return ContainerStats{CPUPercent: 1.8, MemUsage: 148 * 1024 * 1024, MemLimit: limit, MemPercent: 38.5}, nil
	default:
		return ContainerStats{CPUPercent: 0.5, MemUsage: 32 * 1024 * 1024, MemLimit: limit, MemPercent: 6.2}, nil
	}
}

func (m *MockClient) StartContainer(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	c, ok := m.findLocked(id)
	if !ok {
		return ErrNotFound
	}
	c.State = "running"
	c.Status = "Up Less than a second"
	c.StartedAt = time.Now().UTC().Format(time.RFC3339)
	m.emitLocked(Event{
		Action:        "start",
		ContainerID:   c.ID,
		ContainerName: c.Name,
		Image:         c.Image,
		Time:          time.Now().Unix(),
	})
	return nil
}

func (m *MockClient) StopContainer(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	c, ok := m.findLocked(id)
	if !ok {
		return ErrNotFound
	}
	c.State = "exited"
	c.Status = "Exited (0) Just now"
	c.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	m.emitLocked(Event{
		Action:        "stop",
		ContainerID:   c.ID,
		ContainerName: c.Name,
		Image:         c.Image,
		ExitCode:      "0",
		Time:          time.Now().Unix(),
	})
	return nil
}

func (m *MockClient) RestartContainer(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	c, ok := m.findLocked(id)
	if !ok {
		return ErrNotFound
	}
	c.State = "running"
	c.Status = "Up Less than a second"
	c.RestartCount++
	c.StartedAt = time.Now().UTC().Format(time.RFC3339)
	m.emitLocked(Event{
		Action:        "restart",
		ContainerID:   c.ID,
		ContainerName: c.Name,
		Image:         c.Image,
		Time:          time.Now().Unix(),
	})
	return nil
}

func (m *MockClient) StreamLogs(ctx context.Context, id string, tail int, follow bool) (<-chan LogLine, <-chan error) {
	lines := make(chan LogLine, 32)
	errCh := make(chan error, 1)

	m.mu.Lock()
	c, ok := m.findLocked(id)
	var name string
	if ok {
		name = c.Name
	}
	m.mu.Unlock()

	go func() {
		defer close(lines)
		defer close(errCh)

		if !ok {
			errCh <- ErrNotFound
			return
		}

		if tail <= 0 {
			tail = 10
		}
		if tail > 20 {
			tail = 20
		}

		base := time.Now().Add(-time.Duration(tail) * time.Second)
		for i := 0; i < tail; i++ {
			stream := "stdout"
			msg := fmt.Sprintf("[%s] mock log line #%d status=ok latency=%dms", name, i+1, 4+(i%15))
			if i%7 == 6 {
				stream = "stderr"
				msg = fmt.Sprintf("[%s] warn: slow upstream response (%dms)", name, 240+i*5)
			}
			select {
			case lines <- LogLine{
				Stream:    stream,
				Timestamp: base.Add(time.Duration(i) * time.Second).UTC().Format(time.RFC3339Nano),
				Message:   msg,
			}:
			case <-ctx.Done():
				return
			}
		}

		if !follow {
			return
		}

		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		seq := tail
		for {
			select {
			case <-ctx.Done():
				return
			case t := <-ticker.C:
				seq++
				select {
				case lines <- LogLine{
					Stream:    "stdout",
					Timestamp: t.UTC().Format(time.RFC3339Nano),
					Message:   fmt.Sprintf("[%s] live heartbeat #%d", name, seq),
				}:
				case <-ctx.Done():
					return
				}
			}
		}
	}()

	return lines, errCh
}

func (m *MockClient) WatchEvents(ctx context.Context) (<-chan Event, <-chan error) {
	ch := make(chan Event, 16)
	errCh := make(chan error, 1)

	m.mu.Lock()
	m.subscribers[ch] = struct{}{}
	m.mu.Unlock()

	go func() {
		<-ctx.Done()
		m.mu.Lock()
		delete(m.subscribers, ch)
		close(ch)
		m.mu.Unlock()
		close(errCh)
	}()

	return ch, errCh
}

func (m *MockClient) DiskUsage(_ context.Context) (DiskUsage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	activeImages := len(m.containers)
	activeBytes := int64(420 * 1024 * 1024)
	return DiskUsage{
		ImagesSize:        activeBytes + m.unusedImageBytes,
		ImagesReclaimable: m.unusedImageBytes,
		ImagesCount:       activeImages + m.unusedImages,
		UnusedImagesCount: m.unusedImages,
		ContainersSize:    38 * 1024 * 1024,
		VolumesSize:       165 * 1024 * 1024,
		BuildCacheSize:    92 * 1024 * 1024,
	}, nil
}

func (m *MockClient) PruneImages(_ context.Context) (PruneResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	res := PruneResult{
		DeletedCount:   m.unusedImages,
		SpaceReclaimed: uint64(m.unusedImageBytes),
	}
	m.unusedImages = 0
	m.unusedImageBytes = 0
	return res, nil
}
