package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"dockyboty/internal/ai"
	"dockyboty/internal/auth"
	"dockyboty/internal/docker"
)

func TestAIStatusAndDisabledAnalyze(t *testing.T) {
	verifier := auth.NewVerifier("", 0, time.Hour, true)
	mockDocker := docker.NewMockClient()
	srv := New(":0", verifier, nil, mockDocker, nil, nil, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/ai/status", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var st struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil || st.Enabled {
		t.Fatalf("expected enabled=false, got body=%s err=%v", rec.Body.String(), err)
	}

	req2 := httptest.NewRequest(http.MethodPost, "/api/containers/dockyboty/analyze", nil)
	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when ai disabled, got %d", rec2.Code)
	}
}

func TestAnalyzeContainer_WithMockAnalyzer(t *testing.T) {
	verifier := auth.NewVerifier("", 0, time.Hour, true)
	mockDocker := docker.NewMockClient()
	srv := New(":0", verifier, nil, mockDocker, nil, ai.NewMockAnalyzer(), nil, nil)

	// 1) Status reports enabled=true
	reqSt := httptest.NewRequest(http.MethodGet, "/api/ai/status", nil)
	recSt := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recSt, reqSt)
	if recSt.Code != http.StatusOK || !bytes.Contains(recSt.Body.Bytes(), []byte(`"enabled":true`)) {
		t.Fatalf("expected enabled=true, got %d %s", recSt.Code, recSt.Body.String())
	}

	containers, err := mockDocker.ListContainers(context.Background())
	if err != nil || len(containers) == 0 {
		t.Fatalf("expected mock containers, err=%v", err)
	}
	targetID := containers[0].ID

	// 2) Analyze with explicit lines in body
	body := bytes.NewBufferString(`{"lines":["fatal: connection refused to postgres:5432"]}`)
	req := httptest.NewRequest(http.MethodPost, "/api/containers/"+targetID+"/analyze", body)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var res struct {
		Diagnosis ai.Diagnosis `json:"diagnosis"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if res.Diagnosis.Severity != "critical" || res.Diagnosis.LinesUsed != 1 {
		t.Fatalf("unexpected diagnosis: %+v", res.Diagnosis)
	}

	// 3) Analyze with empty body fetches tail from docker.StreamLogs
	reqEmpty := httptest.NewRequest(http.MethodPost, "/api/containers/"+targetID+"/analyze", nil)
	recEmpty := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recEmpty, reqEmpty)
	if recEmpty.Code != http.StatusOK {
		t.Fatalf("expected 200 for empty body analyze, got %d: %s", recEmpty.Code, recEmpty.Body.String())
	}
	var resEmpty struct {
		Diagnosis ai.Diagnosis `json:"diagnosis"`
	}
	if err := json.Unmarshal(recEmpty.Body.Bytes(), &resEmpty); err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if resEmpty.Diagnosis.LinesUsed == 0 {
		t.Fatalf("expected lines fetched from StreamLogs, got %+v", resEmpty.Diagnosis)
	}
}

func TestAIAsk_WithMockAgent(t *testing.T) {
	verifier := auth.NewVerifier("", 0, time.Hour, true)
	mockDocker := docker.NewMockClient()
	srv := New(":0", verifier, nil, mockDocker, nil, nil, nil, nil)

	// Without agent -> 503
	reqOff := httptest.NewRequest(http.MethodPost, "/api/ai/ask", bytes.NewBufferString(`{"question":"status?"}`))
	recOff := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recOff, reqOff)
	if recOff.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when agent disabled, got %d", recOff.Code)
	}

	// Attach mock agent
	tools := ai.NewOpsTools(ai.OpsDeps{Docker: mockDocker})
	srv.SetAgent(ai.NewMockAgent(tools))

	// Empty question -> 400
	reqBad := httptest.NewRequest(http.MethodPost, "/api/ai/ask", bytes.NewBufferString(`{"question":"   "}`))
	recBad := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on empty question, got %d", recBad.Code)
	}

	// Valid question -> 200
	reqOK := httptest.NewRequest(http.MethodPost, "/api/ai/ask", bytes.NewBufferString(`{"question":"Как контейнеры?"}`))
	recOK := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recOK.Code, recOK.Body.String())
	}
	var out struct {
		Result ai.AgentAnswer `json:"result"`
	}
	if err := json.Unmarshal(recOK.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if out.Result.Answer == "" || len(out.Result.ToolsUsed) == 0 {
		t.Fatalf("unexpected agent result: %+v", out.Result)
	}
}
