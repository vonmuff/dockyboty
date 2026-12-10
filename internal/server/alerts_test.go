package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"dockyboty/internal/alerts"
	"dockyboty/internal/auth"
)

func TestServer_AlertsEndpoint(t *testing.T) {
	mgr := alerts.NewManager(90, 85, time.Minute, []string{"example.com"}, 14, nil, nil, nil, nil)
	mgr.Trigger(context.Background(), alerts.Alert{
		Key:      "test:1",
		Source:   "system",
		Severity: alerts.SeverityWarning,
		Title:    "Test",
		Message:  "Hello",
	})

	verifier := auth.NewVerifier("", 1, time.Hour, true)
	srv := New(":0", verifier, nil, nil, mgr, nil, nil, nil)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/alerts", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	var body struct {
		Alerts []alerts.Alert     `json:"alerts"`
		SSL    []alerts.SSLStatus `json:"ssl"`
		Rules  alerts.RulesConfig `json:"rules"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode /api/alerts: %v", err)
	}
	if len(body.Alerts) != 1 || body.Rules.RAMThreshold != 90 {
		t.Fatalf("unexpected alerts response: %+v", body)
	}
}
