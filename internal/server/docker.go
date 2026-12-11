package server

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"dockyboty/internal/docker"
)

type containerStatsCache struct {
	ttl time.Duration

	mu        sync.Mutex
	cachedAt  time.Time
	data      map[string]docker.ContainerStats
	inFlight  chan struct{}
	lastError error
}

func newContainerStatsCache(ttl time.Duration) *containerStatsCache {
	return &containerStatsCache{ttl: ttl}
}

func (c *containerStatsCache) invalidate() {
	c.mu.Lock()
	c.cachedAt = time.Time{}
	c.mu.Unlock()
}

func (c *containerStatsCache) getOrFetch(ctx context.Context, fetch func(context.Context) (map[string]docker.ContainerStats, error)) (map[string]docker.ContainerStats, error) {
	for {
		c.mu.Lock()
		if c.data != nil && time.Since(c.cachedAt) < c.ttl {
			out := copyStatsMap(c.data)
			c.mu.Unlock()
			return out, nil
		}
		if c.inFlight != nil {
			waitCh := c.inFlight
			c.mu.Unlock()
			select {
			case <-waitCh:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}

		waitCh := make(chan struct{})
		c.inFlight = waitCh
		c.mu.Unlock()

		// Use a detached timeout so one canceled caller does not abort a shared fetch.
		fetchCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		res, err := fetch(fetchCtx)
		cancel()

		c.mu.Lock()
		if err == nil {
			c.data = res
			c.cachedAt = time.Now()
		}
		c.lastError = err
		c.inFlight = nil
		close(waitCh)
		out := copyStatsMap(res)
		c.mu.Unlock()

		return out, err
	}
}

func copyStatsMap(src map[string]docker.ContainerStats) map[string]docker.ContainerStats {
	out := make(map[string]docker.ContainerStats, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func (s *Server) handleListContainers(w http.ResponseWriter, r *http.Request) {
	if s.docker == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "docker client unavailable"})
		return
	}

	containers, err := s.docker.ListContainers(r.Context())
	if err != nil {
		writeDockerErr(w, err)
		return
	}
	if containers == nil {
		containers = []docker.Container{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"containers": containers})
}

func (s *Server) handleContainerStats(w http.ResponseWriter, r *http.Request) {
	if s.docker == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "docker client unavailable"})
		return
	}

	statsMap, err := s.statsCache.getOrFetch(r.Context(), func(ctx context.Context) (map[string]docker.ContainerStats, error) {
		containers, err := s.docker.ListContainers(ctx)
		if err != nil {
			return nil, err
		}

		var (
			mu  sync.Mutex
			wg  sync.WaitGroup
			sem = make(chan struct{}, 4)
			out = make(map[string]docker.ContainerStats)
		)

		for _, c := range containers {
			if c.State != "running" {
				continue
			}
			wg.Add(1)
			go func(id string) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}

				st, stErr := s.docker.ContainerStats(ctx, id)
				if stErr != nil {
					return
				}
				mu.Lock()
				out[id] = st
				mu.Unlock()
			}(c.ID)
		}
		wg.Wait()
		return out, nil
	})
	if err != nil {
		writeDockerErr(w, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"stats": statsMap})
}

func (s *Server) handleInspectContainer(w http.ResponseWriter, r *http.Request) {
	if s.docker == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "docker client unavailable"})
		return
	}

	id := r.PathValue("id")
	detail, err := s.docker.InspectContainer(r.Context(), id)
	if err != nil {
		writeDockerErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"container": detail})
}

func (s *Server) handleContainerAction(w http.ResponseWriter, r *http.Request) {
	if s.docker == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "docker client unavailable"})
		return
	}

	id := r.PathValue("id")
	action := r.PathValue("action")

	var err error
	switch action {
	case "start":
		err = s.docker.StartContainer(r.Context(), id)
	case "stop":
		err = s.docker.StopContainer(r.Context(), id)
	case "restart":
		err = s.docker.RestartContainer(r.Context(), id)
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported action: must be start, stop, or restart"})
		return
	}

	if err != nil {
		writeDockerErr(w, err)
		return
	}

	if s.statsCache != nil {
		s.statsCache.invalidate()
	}

	s.logger.Info("container action executed", "id", id, "action", action)
	writeJSON(w, http.StatusOK, map[string]string{
		"status": "ok",
		"id":     id,
		"action": action,
	})
}

func (s *Server) handleDockerDiskUsage(w http.ResponseWriter, r *http.Request) {
	if s.docker == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "docker client unavailable"})
		return
	}
	df, err := s.docker.DiskUsage(r.Context())
	if err != nil {
		writeDockerErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"disk_usage": df})
}

func (s *Server) handleDockerPruneImages(w http.ResponseWriter, r *http.Request) {
	if s.docker == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "docker client unavailable"})
		return
	}
	res, err := s.docker.PruneImages(r.Context())
	if err != nil {
		writeDockerErr(w, err)
		return
	}
	s.logger.Info("docker unused images pruned", "deleted", res.DeletedCount, "reclaimed_bytes", res.SpaceReclaimed)
	writeJSON(w, http.StatusOK, map[string]any{"result": res})
}

func writeDockerErr(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, docker.ErrInvalidID), errors.Is(err, docker.ErrInvalidAction):
		status = http.StatusBadRequest
	case errors.Is(err, docker.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, docker.ErrUnavailable):
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
