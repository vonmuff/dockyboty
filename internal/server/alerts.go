package server

import (
	"net/http"

	"dockyboty/internal/alerts"
)

func (s *Server) handleAlerts(w http.ResponseWriter, _ *http.Request) {
	if s.alerts == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "alerts manager unavailable"})
		return
	}

	list := s.alerts.List()
	if list == nil {
		list = []alerts.Alert{}
	}
	ssl := s.alerts.SSLStatuses()
	if ssl == nil {
		ssl = []alerts.SSLStatus{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"alerts": list,
		"ssl":    ssl,
		"rules":  s.alerts.Rules(),
	})
}
