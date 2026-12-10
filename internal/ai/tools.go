package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"dockyboty/internal/docker"
	"dockyboty/internal/metrics"
)

// ToolHandler executes a single read-only agent tool and returns a compact JSON/text payload.
type ToolHandler func(ctx context.Context, args json.RawMessage) (string, error)

// Tool describes an OpenAI-compatible function tool exposed to the Ops agent.
type Tool struct {
	Name        string
	Description string
	Parameters  map[string]any
	Execute     ToolHandler
}

// OpsDeps provides strictly read-only access to host metrics, Docker, and alerts.
type OpsDeps struct {
	Metrics   metrics.Provider
	Docker    docker.Client
	GetAlerts func() any
}

// NewOpsTools builds the 5 read-only tools available to the Ops agent.
func NewOpsTools(deps OpsDeps) []Tool {
	return []Tool{
		{
			Name:        "get_host_metrics",
			Description: "Получить текущие метрики хоста: CPU, RAM, Swap, Disk, LoadAvg, Uptime и сеть.",
			Parameters: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
			Execute: func(_ context.Context, _ json.RawMessage) (string, error) {
				if deps.Metrics == nil {
					return `{"error":"metrics unavailable"}`, nil
				}
				snap, ok := deps.Metrics.Latest()
				if !ok {
					return `{"error":"no metrics collected yet"}`, nil
				}
				return marshalCompact(snap), nil
			},
		},
		{
			Name:        "list_containers",
			Description: "Получить список всех Docker-контейнеров (имя, образ, state, status, compose_project).",
			Parameters: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
			Execute: func(ctx context.Context, _ json.RawMessage) (string, error) {
				if deps.Docker == nil {
					return `{"error":"docker unavailable"}`, nil
				}
				list, err := deps.Docker.ListContainers(ctx)
				if err != nil {
					return "", err
				}
				return marshalCompact(map[string]any{"containers": list}), nil
			},
		},
		{
			Name:        "inspect_container",
			Description: "Получить детальный inspect контейнера (health, exit_code, oom_killed, restart_count, memory_limit, ports) и текущее потребление CPU/RAM.",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"target": map[string]any{
						"type":        "string",
						"description": "Имя или ID контейнера",
					},
				},
				"required": []string{"target"},
			},
			Execute: func(ctx context.Context, raw json.RawMessage) (string, error) {
				if deps.Docker == nil {
					return `{"error":"docker unavailable"}`, nil
				}
				var args struct {
					Target string `json:"target"`
				}
				if err := json.Unmarshal(raw, &args); err != nil || strings.TrimSpace(args.Target) == "" {
					return "", errors.New("target container name or id is required")
				}
				id, err := resolveContainerID(ctx, deps.Docker, strings.TrimSpace(args.Target))
				if err != nil {
					return marshalCompact(map[string]string{"error": err.Error()}), nil
				}
				detail, err := deps.Docker.InspectContainer(ctx, id)
				if err != nil {
					return "", err
				}
				out := map[string]any{"container": detail}
				if detail.State == "running" {
					if st, stErr := deps.Docker.ContainerStats(ctx, id); stErr == nil {
						out["stats"] = st
					}
				}
				return marshalCompact(out), nil
			},
		},
		{
			Name:        "get_container_logs",
			Description: "Получить последние строки логов контейнера (до 80 строк, секреты автоматически замаскированы).",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"target": map[string]any{
						"type":        "string",
						"description": "Имя или ID контейнера",
					},
					"tail": map[string]any{
						"type":        "integer",
						"description": "Количество последних строк (по умолчанию 50, максимум 80)",
					},
				},
				"required": []string{"target"},
			},
			Execute: func(ctx context.Context, raw json.RawMessage) (string, error) {
				if deps.Docker == nil {
					return `{"error":"docker unavailable"}`, nil
				}
				var args struct {
					Target string `json:"target"`
					Tail   int    `json:"tail"`
				}
				if err := json.Unmarshal(raw, &args); err != nil || strings.TrimSpace(args.Target) == "" {
					return "", errors.New("target container name or id is required")
				}
				tail := args.Tail
				if tail <= 0 {
					tail = 50
				}
				if tail > 80 {
					tail = 80
				}

				id, err := resolveContainerID(ctx, deps.Docker, strings.TrimSpace(args.Target))
				if err != nil {
					return marshalCompact(map[string]string{"error": err.Error()}), nil
				}

				logCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				linesCh, errCh := deps.Docker.StreamLogs(logCtx, id, tail, false)
				var rawLines []string
				for l := range linesCh {
					if l.Message != "" {
						rawLines = append(rawLines, l.Message)
					}
				}
				if streamErr := <-errCh; streamErr != nil && len(rawLines) == 0 {
					return "", streamErr
				}

				cleaned := SanitizeLines(rawLines, tail, 6*1024)
				return marshalCompact(map[string]any{
					"target": args.Target,
					"lines":  cleaned,
				}), nil
			},
		},
		{
			Name:        "get_alerts_and_ssl",
			Description: "Получить активные пороги мониторинга, последние сработавшие алерты и статус SSL-сертификатов.",
			Parameters: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
			Execute: func(_ context.Context, _ json.RawMessage) (string, error) {
				if deps.GetAlerts == nil {
					return `{"error":"alerts unavailable"}`, nil
				}
				return marshalCompact(deps.GetAlerts()), nil
			},
		},
	}
}

func resolveContainerID(ctx context.Context, d docker.Client, target string) (string, error) {
	containers, err := d.ListContainers(ctx)
	if err != nil {
		return "", err
	}
	low := strings.ToLower(target)
	for _, c := range containers {
		if c.Name == target || c.ID == target || c.ShortID == target || strings.ToLower(c.Name) == low {
			return c.ID, nil
		}
	}
	return "", fmt.Errorf("container %q not found", target)
}

func marshalCompact(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf(`{"error":%q}`, err.Error())
	}
	const maxToolBytes = 8 * 1024
	if len(b) > maxToolBytes {
		return string(b[:maxToolBytes]) + "...(truncated)"
	}
	return string(b)
}
