package ai

import (
	"context"
	"time"

	"dockyboty/internal/docker"
)

// Analyzer diagnoses container logs and runtime metadata using an LLM or mock backend.
type Analyzer interface {
	AnalyzeLogs(ctx context.Context, req LogRequest) (Diagnosis, error)
}

// LogRequest carries container runtime facts and recent log lines for triage.
type LogRequest struct {
	ContainerName string
	Image         string
	State         string
	Status        string
	Health        string
	ExitCode      int
	OOMKilled     bool
	RestartCount  int
	MemoryLimit   int64
	Lines         []string
}

// Diagnosis is the structured triage result returned to the UI or Telegram bot.
type Diagnosis struct {
	Severity  string   `json:"severity"`   // "ok", "warning", "critical"
	Summary   string   `json:"summary"`    // concise human explanation
	RootCause string   `json:"root_cause"` // concrete fact/line from logs or inspect
	Actions   []string `json:"actions"`    // concrete next steps
	Model     string   `json:"model"`
	LinesUsed int      `json:"lines_used"`
	Cached    bool     `json:"cached,omitempty"`
}

func LogRequestFromDetail(detail docker.ContainerDetail, lines []string) LogRequest {
	return LogRequest{
		ContainerName: detail.Name,
		Image:         detail.Image,
		State:         detail.State,
		Status:        detail.Status,
		Health:        detail.Health,
		ExitCode:      detail.ExitCode,
		OOMKilled:     detail.OOMKilled,
		RestartCount:  detail.RestartCount,
		MemoryLimit:   detail.MemoryLimit,
		Lines:         lines,
	}
}

func FetchLogLines(ctx context.Context, d docker.Client, containerID string, maxLines int) ([]string, error) {
	if maxLines <= 0 {
		maxLines = DefaultMaxLines
	}
	logCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	linesCh, errCh := d.StreamLogs(logCtx, containerID, maxLines, false)
	var lines []string
	for l := range linesCh {
		if l.Message != "" {
			lines = append(lines, l.Message)
		}
	}
	return lines, <-errCh
}

func BuildLogRequest(ctx context.Context, d docker.Client, containerID string, overrideLines []string, maxLines int) (LogRequest, error) {
	detail, err := d.InspectContainer(ctx, containerID)
	if err != nil {
		return LogRequest{}, err
	}
	lines := overrideLines
	if len(lines) == 0 {
		fetched, streamErr := FetchLogLines(ctx, d, containerID, maxLines)
		if streamErr != nil && len(fetched) == 0 {
			return LogRequest{}, streamErr
		}
		lines = fetched
	}
	return LogRequestFromDetail(detail, lines), nil
}
