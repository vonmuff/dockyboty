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
	"dockyboty/internal/docker"
)

func TestServer_ContainersRESTAndWSLogs(t *testing.T) {
	mockDocker := docker.NewMockClient()
	verifier := auth.NewVerifier("", 1, time.Hour, true)
	srv := New(":0", verifier, nil, mockDocker, nil, nil, nil, nil)

	// List containers
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/containers", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var listResp struct {
		Containers []docker.Container `json:"containers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listResp.Containers) == 0 {
		t.Fatal("expected non-empty mock container list")
	}

	id := listResp.Containers[0].ID

	// Container stats (cached)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/containers/stats", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected /api/containers/stats 200, got %d", rec.Code)
	}
	var statsResp struct {
		Stats map[string]docker.ContainerStats `json:"stats"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &statsResp); err != nil {
		t.Fatalf("decode stats: %v", err)
	}
	if len(statsResp.Stats) == 0 || statsResp.Stats[id].MemUsage == 0 {
		t.Fatalf("expected non-empty running container stats, got %+v", statsResp.Stats)
	}

	// Inspect container
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/containers/"+id, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected inspect 200, got %d", rec.Code)
	}

	// Stop container
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/containers/"+id+"/stop", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected stop 200, got %d", rec.Code)
	}

	// Invalid action -> 400
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/containers/"+id+"/destroy", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid action, got %d", rec.Code)
	}

	// WebSocket live-tail logs (follow=0 for deterministic EOF)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/logs/" + id + "?tail=3&follow=0"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("ws dial logs: %v", err)
	}
	defer conn.CloseNow()

	logCount := 0
	for {
		var msg wsLogPayload
		if err := wsjson.Read(ctx, conn, &msg); err != nil {
			t.Fatalf("ws read log: %v", err)
		}
		if msg.Type == "log" && msg.Line != nil {
			logCount++
			continue
		}
		if msg.Type == "eof" {
			break
		}
		t.Fatalf("unexpected ws log payload: %+v", msg)
	}
	if logCount != 3 {
		t.Fatalf("expected 3 log lines, got %d", logCount)
	}
}

func TestServer_DockerDiskUsageAndPrune(t *testing.T) {
	mockDocker := docker.NewMockClient()
	verifier := auth.NewVerifier("", 1, time.Hour, true)
	srv := New(":0", verifier, nil, mockDocker, nil, nil, nil, nil)

	// 1) GET /api/docker/df -> reports 3 unused images
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/docker/df", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /api/docker/df, got %d", rec.Code)
	}
	var dfRes struct {
		DiskUsage docker.DiskUsage `json:"disk_usage"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &dfRes); err != nil {
		t.Fatalf("decode df: %v", err)
	}
	if dfRes.DiskUsage.UnusedImagesCount != 3 || dfRes.DiskUsage.ImagesReclaimable <= 0 {
		t.Fatalf("unexpected initial df: %+v", dfRes.DiskUsage)
	}

	// 2) POST /api/docker/prune/images -> deletes 3 images
	recPrune := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recPrune, httptest.NewRequest(http.MethodPost, "/api/docker/prune/images", nil))
	if recPrune.Code != http.StatusOK {
		t.Fatalf("expected 200 for prune, got %d: %s", recPrune.Code, recPrune.Body.String())
	}
	var pruneRes struct {
		Result docker.PruneResult `json:"result"`
	}
	if err := json.Unmarshal(recPrune.Body.Bytes(), &pruneRes); err != nil {
		t.Fatalf("decode prune: %v", err)
	}
	if pruneRes.Result.DeletedCount != 3 || pruneRes.Result.SpaceReclaimed == 0 {
		t.Fatalf("unexpected prune result: %+v", pruneRes.Result)
	}

	// 3) Second /api/docker/df -> 0 unused images left
	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/api/docker/df", nil))
	var dfRes2 struct {
		DiskUsage docker.DiskUsage `json:"disk_usage"`
	}
	_ = json.Unmarshal(rec2.Body.Bytes(), &dfRes2)
	if dfRes2.DiskUsage.UnusedImagesCount != 0 {
		t.Fatalf("expected 0 unused images after prune, got %+v", dfRes2.DiskUsage)
	}
}
