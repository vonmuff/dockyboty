package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dockyboty/internal/docker"
)

func TestOpenAIAgent_MultiStepToolCalling(t *testing.T) {
	var step atomic.Int32
	var receivedBodies []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		receivedBodies = append(receivedBodies, string(b))
		cur := step.Add(1)

		w.Header().Set("Content-Type", "application/json")
		switch cur {
		case 1:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{
						"message": map[string]any{
							"role": "assistant",
							"tool_calls": []map[string]any{
								{
									"id":   "call_1",
									"type": "function",
									"function": map[string]any{
										"name":      "list_containers",
										"arguments": "{}",
									},
									"extra_content": map[string]any{
										"google": map[string]any{
											"thought_signature": "sig_test_123",
										},
									},
								},
							},
						},
					},
				},
			})
		case 2:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{
						"message": map[string]any{
							"role": "assistant",
							"tool_calls": []map[string]any{
								{
									"id":   "call_2",
									"type": "function",
									"function": map[string]any{
										"name":      "get_container_logs",
										"arguments": `{"target":"dockyboty","tail":5}`,
									},
								},
							},
						},
					},
				},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{
						"message": map[string]any{
							"role":    "assistant",
							"content": "Контейнер dockyboty работает, в логах есть редкие предупреждения upstream.",
						},
					},
				},
			})
		}
	}))
	defer srv.Close()

	tools := NewOpsTools(OpsDeps{
		Docker: docker.NewMockClient(),
		GetAlerts: func() any {
			return map[string]any{"alerts": []any{}}
		},
	})

	agent := NewAgent(srv.URL, "test-key", "gemini-3.5-flash-lite", 10*time.Second, tools)
	res, err := agent.Ask(context.Background(), "Что происходит с dockyboty?")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Steps != 3 {
		t.Fatalf("expected 3 steps, got %d", res.Steps)
	}
	if len(res.ToolsUsed) != 2 || res.ToolsUsed[0] != "list_containers" || res.ToolsUsed[1] != "get_container_logs" {
		t.Fatalf("unexpected tools used: %#v", res.ToolsUsed)
	}
	if !strings.Contains(res.Answer, "dockyboty") {
		t.Fatalf("unexpected answer: %q", res.Answer)
	}
	if len(receivedBodies) != 3 || !strings.Contains(receivedBodies[2], "mock log line") {
		t.Fatalf("expected tool logs to be fed back to model on step 3")
	}
	if !strings.Contains(receivedBodies[1], "sig_test_123") {
		t.Fatalf("expected Gemini thought_signature extra_content to be preserved on next step: %s", receivedBodies[1])
	}
}

func TestOpenAIAgent_MaxStepsStopsLoop(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if cur < 5 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{
						"message": map[string]any{
							"role": "assistant",
							"tool_calls": []map[string]any{
								{
									"id":   "call_loop",
									"type": "function",
									"function": map[string]any{
										"name":      "get_alerts_and_ssl",
										"arguments": "{}",
									},
								},
							},
						},
					},
				},
			})
			return
		}
		// Final step has tools omitted -> model returns text.
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"role":    "assistant",
						"content": "Итоговый ответ на финальном шаге.",
					},
				},
			},
		})
	}))
	defer srv.Close()

	tools := NewOpsTools(OpsDeps{
		GetAlerts: func() any { return map[string]any{"alerts": []any{}} },
	})
	agent := NewAgent(srv.URL, "k", "gemini-3.5-flash-lite", 5*time.Second, tools)
	res, err := agent.Ask(context.Background(), "Проверь алерты")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Steps != 5 || len(res.ToolsUsed) != 4 {
		t.Fatalf("expected 5 steps and 4 tool calls, got steps=%d tools=%d", res.Steps, len(res.ToolsUsed))
	}
}

func TestMockAgent_Ask(t *testing.T) {
	tools := NewOpsTools(OpsDeps{
		Docker: docker.NewMockClient(),
	})
	m := NewMockAgent(tools)
	res, err := m.Ask(context.Background(), "Как дела?")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Model != "mock" || !strings.Contains(res.Answer, "Контейнеры:") {
		t.Fatalf("unexpected mock agent answer: %+v", res)
	}
}
