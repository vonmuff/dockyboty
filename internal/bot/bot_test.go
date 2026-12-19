package bot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBot_WhitelistAndCommands(t *testing.T) {
	var mu sync.Mutex
	var sent []map[string]any

	mux := http.NewServeMux()
	mux.HandleFunc("POST /botTEST_TOKEN/sendMessage", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode sendMessage: %v", err)
		}
		mu.Lock()
		sent = append(sent, body)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	ts := httptest.NewServer(mux)
	defer ts.Close()

	b := New("TEST_TOKEN", 42, "https://ops.example.com", func(_ context.Context) string {
		return "<b>Status OK</b>"
	}, nil)
	b.baseURL = ts.URL
	b.httpClient = ts.Client()

	ctx := context.Background()

	// Non-admin user must be silently ignored
	b.handleUpdate(ctx, update{
		UpdateID: 1,
		Message: &message{
			From: &user{ID: 999, FirstName: "Stranger"},
			Chat: chat{ID: 999},
			Text: "/start",
		},
	})
	if len(sent) != 0 {
		t.Fatalf("expected 0 messages for non-admin, got %d", len(sent))
	}

	// Admin /start -> includes web_app button
	b.handleUpdate(ctx, update{
		UpdateID: 2,
		Message: &message{
			From: &user{ID: 42, FirstName: "Admin"},
			Chat: chat{ID: 42},
			Text: "/start",
		},
	})
	if len(sent) != 1 {
		t.Fatalf("expected 1 message after /start, got %d", len(sent))
	}
	if sent[0]["reply_markup"] == nil {
		t.Fatal("expected inline web_app keyboard in /start reply")
	}

	// Admin /status -> uses statusProvider
	b.handleUpdate(ctx, update{
		UpdateID: 3,
		Message: &message{
			From: &user{ID: 42, FirstName: "Admin"},
			Chat: chat{ID: 42},
			Text: "/status",
		},
	})
	if len(sent) != 2 || !strings.Contains(sent[1]["text"].(string), "Status OK") {
		t.Fatalf("unexpected /status reply: %+v", sent)
	}

	// Admin /analyze without provider
	b.handleUpdate(ctx, update{
		UpdateID: 4,
		Message: &message{
			From: &user{ID: 42, FirstName: "Admin"},
			Chat: chat{ID: 42},
			Text: "/analyze api",
		},
	})
	if len(sent) != 3 || !strings.Contains(sent[2]["text"].(string), "AI_API_KEY") {
		t.Fatalf("expected AI_API_KEY hint when provider missing, got %+v", sent)
	}

	// Admin /analyze with provider
	b.SetAnalyzeProvider(func(_ context.Context, target string) string {
		return "<b>Разбор: " + target + "</b>"
	})
	b.handleUpdate(ctx, update{
		UpdateID: 5,
		Message: &message{
			From: &user{ID: 42, FirstName: "Admin"},
			Chat: chat{ID: 42},
			Text: "/analyze dockyboty",
		},
	})
	if len(sent) != 4 || !strings.Contains(sent[3]["text"].(string), "Разбор: dockyboty") {
		t.Fatalf("unexpected /analyze reply: %+v", sent)
	}

	// Admin /ask with provider
	b.SetAskProvider(func(_ context.Context, q string) string {
		return "<b>Агент:</b> " + q
	})
	b.handleUpdate(ctx, update{
		UpdateID: 6,
		Message: &message{
			From: &user{ID: 42, FirstName: "Admin"},
			Chat: chat{ID: 42},
			Text: "/ask как сервер?",
		},
	})
	if len(sent) != 5 || !strings.Contains(sent[4]["text"].(string), "Агент:</b> как сервер?") {
		t.Fatalf("unexpected /ask reply: %+v", sent)
	}

	// SendAlert -> delivers to adminID
	if err := b.SendAlert(ctx, "<b>RAM High</b>"); err != nil {
		t.Fatalf("SendAlert: %v", err)
	}
	if len(sent) != 6 || int64(sent[5]["chat_id"].(float64)) != 42 {
		t.Fatalf("unexpected SendAlert payload: %+v", sent[5])
	}
}

func TestBot_DispatchUpdateIsNonBlocking(t *testing.T) {
	statusDone := make(chan struct{}, 1)
	releaseAsk := make(chan struct{})

	mux := http.NewServeMux()
	mux.HandleFunc("POST /botTEST_TOKEN/sendMessage", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if text, _ := body["text"].(string); strings.Contains(text, "FastStatus") {
			select {
			case statusDone <- struct{}{}:
			default:
			}
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	ts := httptest.NewServer(mux)
	defer ts.Close()

	b := New("TEST_TOKEN", 42, "", func(_ context.Context) string {
		return "FastStatus"
	}, nil)
	b.baseURL = ts.URL
	b.httpClient = ts.Client()
	b.SetAskProvider(func(_ context.Context, _ string) string {
		<-releaseAsk
		return "SlowAnswer"
	})

	var wg sync.WaitGroup
	ctx := context.Background()
	b.dispatchUpdate(ctx, &wg, update{
		UpdateID: 1,
		Message:  &message{From: &user{ID: 42}, Chat: chat{ID: 42}, Text: "/ask slow"},
	})
	b.dispatchUpdate(ctx, &wg, update{
		UpdateID: 2,
		Message:  &message{From: &user{ID: 42}, Chat: chat{ID: 42}, Text: "/status"},
	})

	select {
	case <-statusDone:
	case <-time.After(2 * time.Second):
		close(releaseAsk)
		t.Fatal("/status was blocked by slow /ask command")
	}

	close(releaseAsk)
	wg.Wait()
}
