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

const systemPrompt = `Ты опытный DevOps/SRE инженер. Твоя задача — быстро и точно разобрать логи Docker-контейнера и его метаданные для мобильного Ops-пульта.

Правила:
- Отвечай строго на русском языке, кратко и по делу.
- Опирайся ТОЛЬКО на переданные метаданные контейнера и строки логов. Не выдумывай причины, которых нет в данных.
- Если в логах нет ошибок или недостаточно данных — честно скажи об этом (severity: "ok" или "warning").
- Верни строго валидный JSON-объект без лишнего текста со следующими полями:
  {
    "severity": "ok" | "warning" | "critical",
    "summary": "1-2 коротких предложения: что происходит",
    "root_cause": "конкретная причина/строка из логов или inspect (или 'Ошибок не обнаружено')",
    "actions": ["1-3 конкретных коротких шага, что проверить или сделать"]
  }`

// OpenAIClient calls any OpenAI-compatible chat completions endpoint (Gemini, OpenAI, OpenRouter).
type OpenAIClient struct {
	apiURL     string
	apiKey     string
	model      string
	httpClient *http.Client
}

// NewClient constructs a lightweight net/http LLM client without external SDKs.
func NewClient(apiURL, apiKey, model string, timeout time.Duration) *OpenAIClient {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	return &OpenAIClient{
		apiURL:     strings.TrimSpace(apiURL),
		apiKey:     strings.TrimSpace(apiKey),
		model:      strings.TrimSpace(model),
		httpClient: &http.Client{Timeout: timeout},
	}
}

type chatRequest struct {
	Model          string          `json:"model"`
	Temperature    float64         `json:"temperature"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
	Messages       []chatMessage   `json:"messages"`
}

type responseFormat struct {
	Type string `json:"type"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// AnalyzeLogs sanitizes the container log tail and requests a structured JSON diagnosis.
func (c *OpenAIClient) AnalyzeLogs(ctx context.Context, req LogRequest) (Diagnosis, error) {
	if c.apiKey == "" {
		return Diagnosis{}, errors.New("ai api key is not configured")
	}
	if c.apiURL == "" {
		return Diagnosis{}, errors.New("ai api url is not configured")
	}

	cleaned := SanitizeLines(req.Lines, DefaultMaxLines, DefaultMaxBytes)
	userPrompt := buildUserPrompt(req, cleaned)

	payload := chatRequest{
		Model:       c.model,
		Temperature: 0.2,
		ResponseFormat: &responseFormat{
			Type: "json_object",
		},
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userPrompt},
		},
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return Diagnosis{}, fmt.Errorf("marshal ai request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiURL, bytes.NewReader(body))
	if err != nil {
		return Diagnosis{}, fmt.Errorf("build ai request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return Diagnosis{}, fmt.Errorf("ai request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return Diagnosis{}, fmt.Errorf("read ai response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(respBody))
		if len(msg) > 240 {
			msg = msg[:240] + "..."
		}
		return Diagnosis{}, fmt.Errorf("ai api status %d: %s", resp.StatusCode, msg)
	}

	var parsed chatResponse
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return Diagnosis{}, fmt.Errorf("decode ai response: %w", err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return Diagnosis{}, fmt.Errorf("ai api error: %s", parsed.Error.Message)
	}
	if len(parsed.Choices) == 0 {
		return Diagnosis{}, errors.New("ai api returned no choices")
	}

	rawJSON := stripCodeFence(parsed.Choices[0].Message.Content)
	var diag Diagnosis
	if err := json.Unmarshal([]byte(rawJSON), &diag); err != nil {
		return Diagnosis{}, fmt.Errorf("parse ai diagnosis json: %w", err)
	}

	diag.Severity = normalizeSeverity(diag.Severity)
	diag.Summary = strings.TrimSpace(diag.Summary)
	diag.RootCause = strings.TrimSpace(diag.RootCause)
	diag.Model = c.model
	diag.LinesUsed = len(cleaned)
	if diag.Summary == "" {
		return Diagnosis{}, errors.New("ai returned empty summary")
	}
	return diag, nil
}

func buildUserPrompt(req LogRequest, cleanedLines []string) string {
	var b strings.Builder
	b.WriteString("Контейнер:\n")
	fmt.Fprintf(&b, "- name: %s\n", req.ContainerName)
	if req.Image != "" {
		fmt.Fprintf(&b, "- image: %s\n", req.Image)
	}
	if req.State != "" {
		fmt.Fprintf(&b, "- state: %s (%s)\n", req.State, req.Status)
	}
	if req.Health != "" {
		fmt.Fprintf(&b, "- health: %s\n", req.Health)
	}
	fmt.Fprintf(&b, "- exit_code: %d, oom_killed: %t, restarts: %d\n", req.ExitCode, req.OOMKilled, req.RestartCount)
	if req.MemoryLimit > 0 {
		fmt.Fprintf(&b, "- memory_limit_bytes: %d\n", req.MemoryLimit)
	}

	b.WriteString("\nПоследние логи:\n")
	if len(cleanedLines) == 0 {
		b.WriteString("(логи пусты)\n")
	} else {
		for _, line := range cleanedLines {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func stripCodeFence(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if idx := strings.IndexByte(s, '\n'); idx >= 0 {
			s = s[idx+1:]
		}
		s = strings.TrimSuffix(strings.TrimSpace(s), "```")
	}
	return strings.TrimSpace(s)
}

func normalizeSeverity(sev string) string {
	switch strings.ToLower(strings.TrimSpace(sev)) {
	case "critical", "error", "fatal":
		return "critical"
	case "warning", "warn":
		return "warning"
	default:
		return "ok"
	}
}

// MockAnalyzer provides deterministic local triage responses for MOCK_DOCKER dev mode.
type MockAnalyzer struct{}

// NewMockAnalyzer returns a local mock analyzer requiring no API key.
func NewMockAnalyzer() *MockAnalyzer {
	return &MockAnalyzer{}
}

func (m *MockAnalyzer) AnalyzeLogs(_ context.Context, req LogRequest) (Diagnosis, error) {
	cleaned := SanitizeLines(req.Lines, DefaultMaxLines, DefaultMaxBytes)
	if req.OOMKilled {
		return Diagnosis{
			Severity:  "critical",
			Summary:   fmt.Sprintf("Контейнер %s был завершён ядром по нехватке памяти (OOMKilled).", req.ContainerName),
			RootCause: "OOMKilled=true (exit code 137).",
			Actions: []string{
				"Проверить потребление RAM и увеличить memory limit контейнера.",
				"Проверить утечки памяти или размер пула соединений.",
			},
			Model:     "mock",
			LinesUsed: len(cleaned),
		}, nil
	}

	errCount := 0
	warnCount := 0
	var lastIssue string
	for _, line := range cleaned {
		low := strings.ToLower(line)
		if strings.Contains(low, "error") || strings.Contains(low, "fatal") || strings.Contains(low, "panic") {
			errCount++
			lastIssue = line
		} else if strings.Contains(low, "warn") {
			warnCount++
			if lastIssue == "" {
				lastIssue = line
			}
		}
	}

	if errCount > 0 {
		return Diagnosis{
			Severity:  "critical",
			Summary:   fmt.Sprintf("В логах %s обнаружены ошибки (%d шт.).", req.ContainerName, errCount),
			RootCause: lastIssue,
			Actions: []string{
				"Проверить доступность зависимых сервисов и конфигурацию окружения.",
				"При необходимости перезапустить контейнер после устранения причины.",
			},
			Model:     "mock",
			LinesUsed: len(cleaned),
		}, nil
	}
	if warnCount > 0 {
		return Diagnosis{
			Severity:  "warning",
			Summary:   fmt.Sprintf("Контейнер %s работает, но в логах есть предупреждения (%d шт.).", req.ContainerName, warnCount),
			RootCause: lastIssue,
			Actions: []string{
				"Проверить задержки upstream-сервисов и нагрузку на хост.",
			},
			Model:     "mock",
			LinesUsed: len(cleaned),
		}, nil
	}

	return Diagnosis{
		Severity:  "ok",
		Summary:   fmt.Sprintf("В последних логах %s критических ошибок не обнаружено.", req.ContainerName),
		RootCause: "Ошибок не обнаружено",
		Actions: []string{
			"Действий не требуется — контейнер работает штатно.",
		},
		Model:     "mock",
		LinesUsed: len(cleaned),
	}, nil
}
