package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOpenAIClient_AnalyzeLogs_SuccessAndFence(t *testing.T) {
	var gotAuth string
	var gotBody string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"content": "```json\n{\"severity\":\"critical\",\"summary\":\"Контейнер упал по OOM.\",\"root_cause\":\"OOMKilled=true\",\"actions\":[\"Увеличить лимит RAM\"]}\n```",
					},
				},
			},
		})
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "secret-key", "gemini-2.5-flash", 5*time.Second)
	diag, err := client.AnalyzeLogs(context.Background(), LogRequest{
		ContainerName: "api",
		Image:         "myapp:latest",
		State:         "exited",
		Status:        "Exited (137) 1m ago",
		ExitCode:      137,
		OOMKilled:     true,
		RestartCount:  3,
		Lines: []string{
			"connecting to postgres://u:supersecret@db:5432/app",
			"fatal: out of memory",
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotAuth != "Bearer secret-key" {
		t.Fatalf("unexpected auth header: %q", gotAuth)
	}
	if strings.Contains(gotBody, "supersecret") {
		t.Fatal("expected secret to be sanitized before sending to AI API")
	}
	if !strings.Contains(gotBody, "oom_killed: true") {
		t.Fatal("expected inspect metadata in prompt")
	}
	if diag.Severity != "critical" || diag.Summary == "" || diag.Model != "gemini-2.5-flash" || diag.LinesUsed != 2 {
		t.Fatalf("unexpected diagnosis: %+v", diag)
	}
}

func TestOpenAIClient_AnalyzeLogs_HTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"rate limit"}}`))
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "k", "gemini-2.5-flash", 5*time.Second)
	if _, err := client.AnalyzeLogs(context.Background(), LogRequest{ContainerName: "api"}); err == nil {
		t.Fatal("expected error on 429 response")
	}
}

func TestMockAnalyzer(t *testing.T) {
	m := NewMockAnalyzer()
	diag, err := m.AnalyzeLogs(context.Background(), LogRequest{
		ContainerName: "dockyboty",
		Lines:         []string{"[dockyboty] warn: slow upstream response (270ms)"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if diag.Severity != "warning" || diag.Model != "mock" || diag.LinesUsed != 1 {
		t.Fatalf("unexpected mock diagnosis: %+v", diag)
	}
}
