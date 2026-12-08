package server

import (
	"context"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"dockyboty/internal/metrics"
)

type metricsInitPayload struct {
	Type    string             `json:"type"`
	Current *metrics.Snapshot  `json:"current,omitempty"`
	History []metrics.Snapshot `json:"history"`
}

type metricsTickPayload struct {
	Type     string           `json:"type"`
	Snapshot metrics.Snapshot `json:"snapshot"`
}

func (s *Server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	if s.metrics == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "metrics collector unavailable"})
		return
	}

	var currentPtr *metrics.Snapshot
	if latest, ok := s.metrics.Latest(); ok {
		currentPtr = &latest
	}
	history := s.metrics.History()
	if history == nil {
		history = []metrics.Snapshot{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"current": currentPtr,
		"history": history,
	})
}

func (s *Server) handleWSMetrics(w http.ResponseWriter, r *http.Request) {
	if s.metrics == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "metrics collector unavailable"})
		return
	}

	// Auth is enforced by Telegram initData HMAC middleware rather than browser cookies.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		s.logger.Debug("ws metrics accept failed", "err", err)
		return
	}
	defer conn.CloseNow()

	ctx := conn.CloseRead(r.Context())

	ch, unsub := s.metrics.Subscribe()
	defer unsub()

	var currentPtr *metrics.Snapshot
	if latest, ok := s.metrics.Latest(); ok {
		currentPtr = &latest
	}
	history := s.metrics.History()
	if history == nil {
		history = []metrics.Snapshot{}
	}

	if err := writeWSJSON(ctx, conn, metricsInitPayload{
		Type:    "init",
		Current: currentPtr,
		History: history,
	}); err != nil {
		return
	}

	for {
		select {
		case <-ctx.Done():
			_ = conn.Close(websocket.StatusNormalClosure, "")
			return
		case snap, ok := <-ch:
			if !ok {
				_ = conn.Close(websocket.StatusNormalClosure, "")
				return
			}
			if err := writeWSJSON(ctx, conn, metricsTickPayload{
				Type:     "tick",
				Snapshot: snap,
			}); err != nil {
				return
			}
		}
	}
}

func writeWSJSON(parent context.Context, conn *websocket.Conn, v any) error {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	return wsjson.Write(ctx, conn, v)
}
