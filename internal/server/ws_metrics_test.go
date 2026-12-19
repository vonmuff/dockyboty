package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"dockyboty/internal/auth"
	"dockyboty/internal/metrics"
)

func TestServer_MetricsRESTAndWebSocket(t *testing.T) {
	collector := metrics.NewCollector("/proc", "/", time.Second, 16)
	collector.CollectOnce()

	verifier := auth.NewVerifier("", 1, time.Hour, true)
	srv := New(":0", verifier, collector, nil, nil, nil, nil, nil)

	// REST /api/metrics
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected /api/metrics 200, got %d", rec.Code)
	}
	var restBody struct {
		Current *metrics.Snapshot  `json:"current"`
		History []metrics.Snapshot `json:"history"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &restBody); err != nil {
		t.Fatalf("decode rest body: %v", err)
	}
	if restBody.Current == nil || len(restBody.History) != 1 {
		t.Fatalf("unexpected rest payload: %+v", restBody)
	}

	// WebSocket /ws/metrics
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/metrics"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	defer conn.CloseNow()

	var initMsg metricsInitPayload
	if err := wsjson.Read(ctx, conn, &initMsg); err != nil {
		t.Fatalf("ws read init: %v", err)
	}
	if initMsg.Type != "init" || initMsg.Current == nil || len(initMsg.History) != 1 {
		t.Fatalf("unexpected init message: %+v", initMsg)
	}

	// Trigger another tick and expect live push
	collector.CollectOnce()

	var tickMsg metricsTickPayload
	if err := wsjson.Read(ctx, conn, &tickMsg); err != nil {
		t.Fatalf("ws read tick: %v", err)
	}
	if tickMsg.Type != "tick" || tickMsg.Snapshot.Timestamp == 0 {
		t.Fatalf("unexpected tick message: %+v", tickMsg)
	}
}

func TestServer_WSKeepalivePingSucceeds(t *testing.T) {
	collector := metrics.NewCollector("/proc", "/", time.Second, 8)
	collector.CollectOnce()

	verifier := auth.NewVerifier("", 1, time.Hour, true)
	srv := New(":0", verifier, collector, nil, nil, nil, nil, nil)
	srv.wsPingInterval = 40 * time.Millisecond
	srv.wsPingTimeout = 500 * time.Millisecond

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/metrics"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	defer conn.CloseNow()

	var initMsg metricsInitPayload
	if err := wsjson.Read(ctx, conn, &initMsg); err != nil {
		t.Fatalf("ws read init: %v", err)
	}

	// Wait across multiple ping cycles while client reads; connection must stay healthy.
	go func() {
		time.Sleep(110 * time.Millisecond)
		collector.CollectOnce()
	}()

	var tickMsg metricsTickPayload
	if err := wsjson.Read(ctx, conn, &tickMsg); err != nil {
		t.Fatalf("ws read tick after keepalive pings: %v", err)
	}
	if tickMsg.Type != "tick" {
		t.Fatalf("expected tick after keepalive, got %+v", tickMsg)
	}
}

func TestServer_MetricsRangeQuery(t *testing.T) {
	collector := metrics.NewCollector("/proc", "/", time.Second, 8)
	base := time.Unix(1700000000, 0).Truncate(time.Minute)
	for m := 0; m < 90; m++ {
		collector.RecordSnapshot(metrics.Snapshot{
			Timestamp:  base.Add(time.Duration(m) * time.Minute).UnixMilli(),
			CPUPercent: 25,
		})
	}

	verifier := auth.NewVerifier("", 1, time.Hour, true)
	srv := New(":0", verifier, collector, nil, nil, nil, nil, nil)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/metrics?range=1h", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"range":"1h"`) {
		t.Fatalf("expected range=1h in response: %s", rec.Body.String())
	}
}

func TestServer_WSTicketAndOriginCheck(t *testing.T) {
	collector := metrics.NewCollector("/proc", "/", time.Second, 8)
	collector.CollectOnce()

	verifier := auth.NewVerifier("secret_bot_token", 42, time.Hour, false)
	srv := New(":0", verifier, collector, nil, nil, nil, nil, nil)
	srv.SetAllowedOrigin("https://ops.example.com")

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Issue a ticket directly for admin user.
	ticket, err := verifier.IssueWSTicket(auth.User{ID: 42, FirstName: "Admin"})
	if err != nil {
		t.Fatalf("issue ticket: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/metrics?ticket=" + ticket

	// Disallowed Origin must be rejected before upgrade.
	_, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"https://evil.example.com"}},
	})
	if err == nil {
		t.Fatal("expected websocket dial with foreign origin to fail")
	}
	if resp != nil && resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign origin, got %d", resp.StatusCode)
	}

	// Fresh ticket with allowed Origin must succeed.
	ticket2, err := verifier.IssueWSTicket(auth.User{ID: 42, FirstName: "Admin"})
	if err != nil {
		t.Fatalf("issue ticket2: %v", err)
	}
	wsURL2 := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/metrics?ticket=" + ticket2
	conn, _, err := websocket.Dial(ctx, wsURL2, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"https://ops.example.com"}},
	})
	if err != nil {
		t.Fatalf("expected websocket dial with allowed origin to succeed: %v", err)
	}
	defer conn.CloseNow()
}
