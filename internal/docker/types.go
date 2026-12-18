package docker

import (
	"context"
	"errors"
)

var (
	ErrNotFound      = errors.New("container not found")
	ErrInvalidID     = errors.New("invalid container id")
	ErrUnavailable   = errors.New("docker daemon unavailable")
	ErrInvalidAction = errors.New("invalid container action")
)

// Container is a compact summary of a Docker container for list views.
type Container struct {
	ID             string   `json:"id"`
	ShortID        string   `json:"short_id"`
	Name           string   `json:"name"`
	Image          string   `json:"image"`
	State          string   `json:"state"`
	Status         string   `json:"status"`
	Created        int64    `json:"created"`
	Ports          []string `json:"ports,omitempty"`
	Networks       []string `json:"networks,omitempty"`
	ComposeProject string   `json:"compose_project,omitempty"`
}

// ContainerDetail holds extended metadata returned by inspect.
type ContainerDetail struct {
	Container
	RestartCount   int    `json:"restart_count"`
	StartedAt      string `json:"started_at,omitempty"`
	FinishedAt     string `json:"finished_at,omitempty"`
	ExitCode       int    `json:"exit_code"`
	OOMKilled      bool   `json:"oom_killed"`
	Health         string `json:"health,omitempty"`
	MemoryLimit    int64  `json:"memory_limit,omitempty"`
	ComposeProject string `json:"compose_project,omitempty"`
	ComposeService string `json:"compose_service,omitempty"`
}

// LogLine represents a single parsed log entry from a container.
type LogLine struct {
	Stream    string `json:"stream"`
	Timestamp string `json:"ts,omitempty"`
	Message   string `json:"message"`
}

// Event represents a Docker container lifecycle event.
type Event struct {
	Action        string `json:"action"`
	ContainerID   string `json:"container_id"`
	ContainerName string `json:"container_name"`
	Image         string `json:"image,omitempty"`
	ExitCode      string `json:"exit_code,omitempty"`
	Time          int64  `json:"time"`
}

// ContainerStats holds a point-in-time CPU and memory reading for a container.
type ContainerStats struct {
	CPUPercent float64 `json:"cpu_percent"`
	MemUsage   uint64  `json:"mem_usage"`
	MemLimit   uint64  `json:"mem_limit"`
	MemPercent float64 `json:"mem_percent"`
}

// DiskUsage summarizes Docker storage consumption from GET /system/df.
type DiskUsage struct {
	ImagesSize        int64 `json:"images_size"`
	ImagesReclaimable int64 `json:"images_reclaimable"`
	ImagesCount       int   `json:"images_count"`
	UnusedImagesCount int   `json:"unused_images_count"`
	ContainersSize    int64 `json:"containers_size"`
	VolumesSize       int64 `json:"volumes_size"`
	BuildCacheSize    int64 `json:"build_cache_size"`
}

// PruneResult reports how many images and bytes were freed by image pruning.
type PruneResult struct {
	DeletedCount   int    `json:"deleted_count"`
	SpaceReclaimed uint64 `json:"space_reclaimed"`
}

// Client abstracts Docker Engine API operations for both live Unix socket and mock modes.
type Client interface {
	ListContainers(ctx context.Context) ([]Container, error)
	InspectContainer(ctx context.Context, id string) (ContainerDetail, error)
	ContainerStats(ctx context.Context, id string) (ContainerStats, error)
	StartContainer(ctx context.Context, id string) error
	StopContainer(ctx context.Context, id string) error
	RestartContainer(ctx context.Context, id string) error
	StreamLogs(ctx context.Context, id string, tail int, follow bool) (<-chan LogLine, <-chan error)
	WatchEvents(ctx context.Context) (<-chan Event, <-chan error)
	DiskUsage(ctx context.Context) (DiskUsage, error)
	PruneImages(ctx context.Context) (PruneResult, error)
}
