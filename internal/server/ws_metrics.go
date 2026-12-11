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

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if s.metrics == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "metrics collector unavailable"})
		return
	}

	rangeKey := r.URL.Query().Get("range")
	if rangeKey == "" {
		rangeKey = "live"
	}

	var currentPtr *metrics.Snapshot
	if latest, ok := s.metrics.Latest(); ok {
		currentPtr = &latest
	}
	history := s.metrics.HistoryRange(rangeKey)
	if history == nil {
		history = []metrics.Snapshot{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"range":   rangeKey,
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

	ctx, cancel := s.startWSKeepalive(conn.CloseRead(r.Context()), conn)
	defer cancel()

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

func (s *Server) startWSKeepalive(parent context.Context, conn *websocket.Conn) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	interval := s.wsPingInterval
	timeout := s.wsPingTimeout
	if interval <= 0 || timeout <= 0 {
		return ctx, cancel
	}

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				pingCtx, pingCancel := context.WithTimeout(ctx, timeout)
				err := conn.Ping(pingCtx)
				pingCancel()
				if err != nil {
					s.logger.Debug("ws keepalive ping failed, closing connection", "err", err)
					cancel()
					return
				}
			}
		}
	}()

	return ctx, cancel
}

func writeWSJSON(parent context.Context, conn *websocket.Conn, v any) error {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	return wsjson.Write(ctx, conn, v)
}
