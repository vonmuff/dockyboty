package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const agentSystemPrompt = `Ты — встроенный read-only Ops-агент DockyBoty для мониторинга VPS и Docker.
Отвечай на русском языке, кратко, практично и строго по фактам.

Правила:
- Всегда используй доступные инструменты, чтобы проверить реальное состояние сервера и контейнеров, прежде чем отвечать.
- Опирайся ТОЛЬКО на данные, полученные от инструментов. Если данных недостаточно — честно скажи об этом.
- У тебя только права чтения: ты не можешь перезапускать, останавливать или изменять контейнеры, но можешь предложить конкретный шаг пользователю.
- Пиши компактно (удобно читать с телефона): короткий вывод, ключевые факты/цифры и при необходимости 1–3 конкретных рекомендации. Без воды и без markdown-таблиц.`

// Agent answers free-form operational questions by calling read-only server tools.
type Agent interface {
	Ask(ctx context.Context, question string) (AgentAnswer, error)
}

// AgentAnswer contains the agent's final response and metadata about tools it invoked.
type AgentAnswer struct {
	Answer    string   `json:"answer"`
	ToolsUsed []string `json:"tools_used"`
	Steps     int      `json:"steps"`
	Model     string   `json:"model"`
}

// OpenAIAgent implements a bounded multi-step tool-calling loop over any OpenAI-compatible API.
type OpenAIAgent struct {
	apiURL     string
	apiKey     string
	model      string
	maxSteps   int
	httpClient *http.Client
	tools      []Tool
	toolByName map[string]Tool
}

// NewAgent creates a read-only Ops agent with explicit tools and a 5-step safety cap.
func NewAgent(apiURL, apiKey, model string, timeout time.Duration, tools []Tool) *OpenAIAgent {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	byName := make(map[string]Tool, len(tools))
	for _, t := range tools {
		byName[t.Name] = t
	}
	return &OpenAIAgent{
		apiURL:     strings.TrimSpace(apiURL),
		apiKey:     strings.TrimSpace(apiKey),
		model:      strings.TrimSpace(model),
		maxSteps:   5,
		httpClient: &http.Client{Timeout: timeout},
		tools:      tools,
		toolByName: byName,
	}
}

type agentChatRequest struct {
	Model       string             `json:"model"`
	Temperature float64            `json:"temperature"`
	Messages    []agentMessage     `json:"messages"`
	Tools       []agentToolSchema  `json:"tools,omitempty"`
	ToolChoice  string             `json:"tool_choice,omitempty"`
}

type agentMessage struct {
	Role         string          `json:"role"`
	Content      string          `json:"content,omitempty"`
	ToolCallID   string          `json:"tool_call_id,omitempty"`
	ToolCalls    []agentToolCall `json:"tool_calls,omitempty"`
	ExtraContent json.RawMessage `json:"extra_content,omitempty"`
}

type agentToolSchema struct {
	Type     string            `json:"type"`
	Function agentFunctionSpec `json:"function"`
}

type agentFunctionSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type agentToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
	ExtraContent json.RawMessage `json:"extra_content,omitempty"`
}

type agentChatResponse struct {
	Choices []struct {
		Message agentMessage `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// Ask runs the bounded tool-calling loop and returns the agent's final answer.
func (a *OpenAIAgent) Ask(ctx context.Context, question string) (AgentAnswer, error) {
	question = strings.TrimSpace(question)
	if question == "" {
		return AgentAnswer{}, errors.New("question is required")
	}
	if a.apiKey == "" {
		return AgentAnswer{}, errors.New("ai api key is not configured")
	}
	if a.apiURL == "" {
		return AgentAnswer{}, errors.New("ai api url is not configured")
	}

	schemas := make([]agentToolSchema, 0, len(a.tools))
	for _, t := range a.tools {
		schemas = append(schemas, agentToolSchema{
			Type: "function",
			Function: agentFunctionSpec{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  t.Parameters,
			},
		})
	}

	messages := []agentMessage{
		{Role: "system", Content: agentSystemPrompt},
		{Role: "user", Content: question},
	}

	var toolsUsed []string
	for step := 1; step <= a.maxSteps; step++ {
		reqPayload := agentChatRequest{
			Model:       a.model,
			Temperature: 0.2,
			Messages:    messages,
		}
		// On the final step omit tools so the model must produce a final answer.
		if step < a.maxSteps && len(schemas) > 0 {
			reqPayload.Tools = schemas
			reqPayload.ToolChoice = "auto"
		}

		msg, err := a.callModel(ctx, reqPayload)
		if err != nil {
			return AgentAnswer{}, err
		}

		if len(msg.ToolCalls) == 0 {
			answer := strings.TrimSpace(msg.Content)
			if answer == "" {
				return AgentAnswer{}, errors.New("ai agent returned empty answer")
			}
			return AgentAnswer{
				Answer:    answer,
				ToolsUsed: toolsUsed,
				Steps:     step,
				Model:     a.model,
			}, nil
		}

		messages = append(messages, agentMessage{
			Role:         "assistant",
			Content:      msg.Content,
			ToolCalls:    msg.ToolCalls,
			ExtraContent: msg.ExtraContent,
		})

		for _, tc := range msg.ToolCalls {
			toolName := tc.Function.Name
			toolsUsed = append(toolsUsed, toolName)

			tool, ok := a.toolByName[toolName]
			var result string
			if !ok {
				result = fmt.Sprintf(`{"error":"unknown tool %s"}`, toolName)
			} else {
				args := json.RawMessage(tc.Function.Arguments)
				if len(bytes.TrimSpace(args)) == 0 {
					args = json.RawMessage(`{}`)
				}
				out, execErr := tool.Execute(ctx, args)
				if execErr != nil {
					result = fmt.Sprintf(`{"error":%q}`, execErr.Error())
				} else {
					result = out
				}
			}

			messages = append(messages, agentMessage{
				Role:       "tool",
				ToolCallID: tc.ID,
				Content:    result,
			})
		}
	}

	return AgentAnswer{}, errors.New("ai agent exceeded maximum reasoning steps")
}

func (a *OpenAIAgent) callModel(ctx context.Context, payload agentChatRequest) (agentMessage, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return agentMessage{}, fmt.Errorf("marshal agent request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.apiURL, bytes.NewReader(body))
	if err != nil {
		return agentMessage{}, fmt.Errorf("build agent request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+a.apiKey)

	resp, err := a.httpClient.Do(httpReq)
	if err != nil {
		return agentMessage{}, fmt.Errorf("agent request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return agentMessage{}, fmt.Errorf("read agent response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(respBody))
		if len(msg) > 240 {
			msg = msg[:240] + "..."
		}
		return agentMessage{}, fmt.Errorf("ai api status %d: %s", resp.StatusCode, msg)
	}

	var parsed agentChatResponse
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return agentMessage{}, fmt.Errorf("decode agent response: %w", err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return agentMessage{}, fmt.Errorf("ai api error: %s", parsed.Error.Message)
	}
	if len(parsed.Choices) == 0 {
		return agentMessage{}, errors.New("ai api returned no choices")
	}
	return parsed.Choices[0].Message, nil
}

// MockAgent runs local read-only tools directly for MOCK_DOCKER development without an API key.
type MockAgent struct {
	toolByName map[string]Tool
}

// NewMockAgent returns a deterministic local Ops agent using the provided read-only tools.
func NewMockAgent(tools []Tool) *MockAgent {
	byName := make(map[string]Tool, len(tools))
	for _, t := range tools {
		byName[t.Name] = t
	}
	return &MockAgent{toolByName: byName}
}

func (m *MockAgent) Ask(ctx context.Context, question string) (AgentAnswer, error) {
	question = strings.TrimSpace(question)
	if question == "" {
		return AgentAnswer{}, errors.New("question is required")
	}

	var used []string
	var parts []string

	if t, ok := m.toolByName["get_host_metrics"]; ok {
		if raw, err := t.Execute(ctx, json.RawMessage(`{}`)); err == nil {
			used = append(used, "get_host_metrics")
			var snap struct {
				Hostname    string  `json:"hostname"`
				CPUPercent  float64 `json:"cpu_percent"`
				MemPercent  float64 `json:"mem_percent"`
				DiskPercent float64 `json:"disk_percent"`
			}
			if json.Unmarshal([]byte(raw), &snap) == nil && snap.Hostname != "" {
				parts = append(parts, fmt.Sprintf("Хост %s: CPU %.1f%%, RAM %.1f%%, Disk %.1f%%.", snap.Hostname, snap.CPUPercent, snap.MemPercent, snap.DiskPercent))
			}
		}
	}

	if t, ok := m.toolByName["list_containers"]; ok {
		if raw, err := t.Execute(ctx, json.RawMessage(`{}`)); err == nil {
			used = append(used, "list_containers")
			var res struct {
				Containers []struct {
					Name  string `json:"name"`
					State string `json:"state"`
				} `json:"containers"`
			}
			if json.Unmarshal([]byte(raw), &res) == nil {
				running := 0
				var stopped []string
				for _, c := range res.Containers {
					if c.State == "running" {
						running++
					} else {
						stopped = append(stopped, c.Name)
					}
				}
				line := fmt.Sprintf("Контейнеры: %d/%d запущено.", running, len(res.Containers))
				if len(stopped) > 0 {
					line += fmt.Sprintf(" Остановлены: %s.", strings.Join(stopped, ", "))
				}
				parts = append(parts, line)
			}
		}
	}

	if len(parts) == 0 {
		parts = append(parts, "Локальный mock-агент проверил состояние, критических проблем не найдено.")
	}

	return AgentAnswer{
		Answer:    strings.Join(parts, "\n"),
		ToolsUsed: used,
		Steps:     len(used),
		Model:     "mock",
	}, nil
}
