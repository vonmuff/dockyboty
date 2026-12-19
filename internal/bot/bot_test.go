package bot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestBot_SendAlertAndSetupMenuButton(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	var payloads []map[string]any

	mux := http.NewServeMux()
	record := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode %s: %v", name, err)
			}
			mu.Lock()
			calls = append(calls, name)
			payloads = append(payloads, body)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}
	mux.HandleFunc("POST /botTEST_TOKEN/sendMessage", record("sendMessage"))
	mux.HandleFunc("POST /botTEST_TOKEN/setChatMenuButton", record("setChatMenuButton"))

	ts := httptest.NewServer(mux)
	defer ts.Close()

	b := New("TEST_TOKEN", 42, "https://ops.example.com", nil)
	b.baseURL = ts.URL
	b.httpClient = ts.Client()

	ctx := context.Background()

	if err := b.SetupMenuButton(ctx); err != nil {
		t.Fatalf("SetupMenuButton: %v", err)
	}
	if err := b.SendAlert(ctx, "<b>RAM High</b>"); err != nil {
		t.Fatalf("SendAlert: %v", err)
	}

	if len(calls) != 2 || calls[0] != "setChatMenuButton" || calls[1] != "sendMessage" {
		t.Fatalf("unexpected calls: %v", calls)
	}
	if int64(payloads[0]["chat_id"].(float64)) != 42 {
		t.Fatalf("unexpected menu button payload: %+v", payloads[0])
	}
	if int64(payloads[1]["chat_id"].(float64)) != 42 || payloads[1]["text"] != "<b>RAM High</b>" {
		t.Fatalf("unexpected sendMessage payload: %+v", payloads[1])
	}
}

func TestBot_NoopWhenUnconfigured(t *testing.T) {
	b := New("", 0, "", nil)
	ctx := context.Background()
	if err := b.SetupMenuButton(ctx); err != nil {
		t.Fatalf("expected nil error when disabled, got %v", err)
	}
	if err := b.SendAlert(ctx, "test"); err != nil {
		t.Fatalf("expected nil error when disabled, got %v", err)
	}
}
