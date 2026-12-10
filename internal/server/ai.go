package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"dockyboty/internal/ai"
)

type analyzeRequestBody struct {
	Lines []string `json:"lines"`
}

func (s *Server) handleAIStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": s.ai != nil,
	})
}

func (s *Server) handleAnalyzeContainer(w http.ResponseWriter, r *http.Request) {
	if s.ai == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "ai analyzer is not configured"})
		return
	}
	if s.docker == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "docker client unavailable"})
		return
	}

	id := r.PathValue("id")
	var body analyzeRequestBody
	if r.Body != nil {
		dec := json.NewDecoder(io.LimitReader(r.Body, 128*1024))
		if err := dec.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
			return
		}
	}

	detail, err := s.docker.InspectContainer(r.Context(), id)
	if err != nil {
		writeDockerErr(w, err)
		return
	}

	lines := body.Lines
	if len(lines) == 0 {
		logCtx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		linesCh, errCh := s.docker.StreamLogs(logCtx, id, ai.DefaultMaxLines, false)
		for l := range linesCh {
			if l.Message != "" {
				lines = append(lines, l.Message)
			}
		}
		if streamErr := <-errCh; streamErr != nil && len(lines) == 0 {
			cancel()
			writeDockerErr(w, streamErr)
			return
		}
		cancel()
	}

	diag, err := s.ai.AnalyzeLogs(r.Context(), ai.LogRequest{
		ContainerName: detail.Name,
		Image:         detail.Image,
		State:         detail.State,
		Status:        detail.Status,
		Health:        detail.Health,
		ExitCode:      detail.ExitCode,
		OOMKilled:     detail.OOMKilled,
		RestartCount:  detail.RestartCount,
		MemoryLimit:   detail.MemoryLimit,
		Lines:         lines,
	})
	if err != nil {
		s.logger.Warn("ai log analysis failed", "container", detail.Name, "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"diagnosis": diag})
}
