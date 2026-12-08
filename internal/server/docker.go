package server

import (
	"errors"
	"net/http"

	"dockyboty/internal/docker"
)

func (s *Server) handleListContainers(w http.ResponseWriter, r *http.Request) {
	if s.docker == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "docker client unavailable"})
		return
	}

	containers, err := s.docker.ListContainers(r.Context())
	if err != nil {
		writeDockerErr(w, err)
		return
	}
	if containers == nil {
		containers = []docker.Container{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"containers": containers})
}

func (s *Server) handleInspectContainer(w http.ResponseWriter, r *http.Request) {
	if s.docker == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "docker client unavailable"})
		return
	}

	id := r.PathValue("id")
	detail, err := s.docker.InspectContainer(r.Context(), id)
	if err != nil {
		writeDockerErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"container": detail})
}

func (s *Server) handleContainerAction(w http.ResponseWriter, r *http.Request) {
	if s.docker == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "docker client unavailable"})
		return
	}

	id := r.PathValue("id")
	action := r.PathValue("action")

	var err error
	switch action {
	case "start":
		err = s.docker.StartContainer(r.Context(), id)
	case "stop":
		err = s.docker.StopContainer(r.Context(), id)
	case "restart":
		err = s.docker.RestartContainer(r.Context(), id)
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported action: must be start, stop, or restart"})
		return
	}

	if err != nil {
		writeDockerErr(w, err)
		return
	}

	s.logger.Info("container action executed", "id", id, "action", action)
	writeJSON(w, http.StatusOK, map[string]string{
		"status": "ok",
		"id":     id,
		"action": action,
	})
}

func writeDockerErr(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, docker.ErrInvalidID), errors.Is(err, docker.ErrInvalidAction):
		status = http.StatusBadRequest
	case errors.Is(err, docker.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, docker.ErrUnavailable):
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
