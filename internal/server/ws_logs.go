package server

import (
	"context"
	"net/http"
	"strconv"

	"github.com/coder/websocket"

	"dockyboty/internal/docker"
)

type wsLogPayload struct {
	Type  string          `json:"type"`
	Line  *docker.LogLine `json:"line,omitempty"`
	Error string          `json:"error,omitempty"`
}

func (s *Server) handleWSLogs(w http.ResponseWriter, r *http.Request) {
	if s.docker == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "docker client unavailable"})
		return
	}

	id := r.PathValue("id")
	tail := 100
	if rawTail := r.URL.Query().Get("tail"); rawTail != "" {
		if n, err := strconv.Atoi(rawTail); err == nil && n > 0 && n <= 2000 {
			tail = n
		}
	}
	follow := true
	if rawFollow := r.URL.Query().Get("follow"); rawFollow == "0" || rawFollow == "false" {
		follow = false
	}

	// Auth is enforced by Telegram initData HMAC middleware rather than browser cookies.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		s.logger.Debug("ws logs accept failed", "err", err)
		return
	}
	defer conn.CloseNow()

	ctx, cancel := context.WithCancel(conn.CloseRead(r.Context()))
	defer cancel()

	linesCh, errCh := s.docker.StreamLogs(ctx, id, tail, follow)

	for {
		select {
		case <-ctx.Done():
			_ = conn.Close(websocket.StatusNormalClosure, "")
			return
		case line, ok := <-linesCh:
			if !ok {
				if streamErr := <-errCh; streamErr != nil && ctx.Err() == nil {
					_ = writeWSJSON(ctx, conn, wsLogPayload{
						Type:  "error",
						Error: streamErr.Error(),
					})
				} else if ctx.Err() == nil {
					_ = writeWSJSON(ctx, conn, wsLogPayload{Type: "eof"})
				}
				_ = conn.Close(websocket.StatusNormalClosure, "")
				return
			}
			lineCopy := line
			if err := writeWSJSON(ctx, conn, wsLogPayload{
				Type: "log",
				Line: &lineCopy,
			}); err != nil {
				return
			}
		}
	}
}
