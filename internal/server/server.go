package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"

	"dockyboty/internal/ai"
	"dockyboty/internal/alerts"
	"dockyboty/internal/auth"
	"dockyboty/internal/docker"
	"dockyboty/internal/metrics"
)

// Server serves the Mini App static files, REST API, and WebSocket streams.
type Server struct {
	httpServer     *http.Server
	logger         *slog.Logger
	verifier       *auth.Verifier
	metrics        metrics.Provider
	docker         docker.Client
	alerts         alerts.Provider
	ai             ai.Analyzer
	agent          ai.Agent
	staticFS       fs.FS
	etag              string
	assetVer          string
	indexHTML         []byte
	allowedOriginHost string
	wsPingInterval    time.Duration
	wsPingTimeout     time.Duration
	statsCache        *containerStatsCache
}

// New constructs the HTTP server with explicit dependencies.
func New(
	addr string,
	verifier *auth.Verifier,
	metricsProvider metrics.Provider,
	dockerClient docker.Client,
	alertsProvider alerts.Provider,
	aiAnalyzer ai.Analyzer,
	staticFS fs.FS,
	logger *slog.Logger,
) *Server {
	if logger == nil {
		logger = slog.Default()
	}

	etag, assetVer := computeStaticETag(staticFS)
	s := &Server{
		logger:         logger,
		verifier:       verifier,
		metrics:        metricsProvider,
		docker:         dockerClient,
		alerts:         alertsProvider,
		ai:             aiAnalyzer,
		staticFS:       staticFS,
		etag:           etag,
		assetVer:       assetVer,
		indexHTML:      buildVersionedIndex(staticFS, assetVer),
		wsPingInterval: 25 * time.Second,
		wsPingTimeout:  10 * time.Second,
		statsCache:     newContainerStatsCache(5 * time.Second),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.Handle("GET /api/me", verifier.Middleware(http.HandlerFunc(s.handleMe)))
	mux.Handle("POST /api/ws-token", verifier.Middleware(http.HandlerFunc(s.handleWSToken)))
	mux.Handle("GET /api/metrics", verifier.Middleware(http.HandlerFunc(s.handleMetrics)))
	mux.Handle("GET /ws/metrics", verifier.WSMiddleware(http.HandlerFunc(s.handleWSMetrics)))
	mux.Handle("GET /api/containers", verifier.Middleware(http.HandlerFunc(s.handleListContainers)))
	mux.Handle("GET /api/containers/stats", verifier.Middleware(http.HandlerFunc(s.handleContainerStats)))
	mux.Handle("GET /api/containers/{id}", verifier.Middleware(http.HandlerFunc(s.handleInspectContainer)))
	mux.Handle("POST /api/containers/{id}/analyze", verifier.Middleware(http.HandlerFunc(s.handleAnalyzeContainer)))
	mux.Handle("POST /api/containers/{id}/{action}", verifier.Middleware(http.HandlerFunc(s.handleContainerAction)))
	mux.Handle("GET /api/docker/df", verifier.Middleware(http.HandlerFunc(s.handleDockerDiskUsage)))
	mux.Handle("POST /api/docker/prune/images", verifier.Middleware(http.HandlerFunc(s.handleDockerPruneImages)))
	mux.Handle("GET /ws/logs/{id}", verifier.WSMiddleware(http.HandlerFunc(s.handleWSLogs)))
	mux.Handle("GET /api/alerts", verifier.Middleware(http.HandlerFunc(s.handleAlerts)))
	mux.Handle("GET /api/ai/status", verifier.Middleware(http.HandlerFunc(s.handleAIStatus)))
	mux.Handle("POST /api/ai/ask", verifier.Middleware(http.HandlerFunc(s.handleAIAsk)))

	if staticFS != nil {
		fileServer := http.FileServerFS(staticFS)
		if s.assetVer != "" {
			prefix := "/v/" + s.assetVer + "/"
			mux.Handle(prefix, http.StripPrefix(prefix, s.immutableStaticMiddleware(fileServer)))
		}
		mux.Handle("/", s.staticCacheMiddleware(fileServer))
	}

	s.httpServer = &http.Server{
		Addr:              addr,
		Handler:           gzipMiddleware(mux),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	return s
}

// SetAgent attaches an optional read-only Ops agent for POST /api/ai/ask.
func (s *Server) SetAgent(a ai.Agent) {
	s.agent = a
}

// SetAllowedOrigin restricts WebSocket Origin checks to the host of rawURL.
func (s *Server) SetAllowedOrigin(rawURL string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		s.allowedOriginHost = ""
		return
	}
	if u, err := url.Parse(rawURL); err == nil && u.Host != "" {
		s.allowedOriginHost = u.Host
	}
}

func (s *Server) wsAcceptOptions() *websocket.AcceptOptions {
	if s.verifier != nil && s.verifier.DevBypass() {
		return &websocket.AcceptOptions{InsecureSkipVerify: true}
	}
	if s.allowedOriginHost != "" {
		return &websocket.AcceptOptions{OriginPatterns: []string{s.allowedOriginHost}}
	}
	return nil
}

// Handler returns the underlying HTTP handler (useful for httptest).
func (s *Server) Handler() http.Handler {
	return s.httpServer.Handler
}

// Run starts the HTTP server and shuts it down gracefully when ctx is canceled.
func (s *Server) Run(ctx context.Context) error {
	errCh := make(chan error, 1)
	go func() {
		s.logger.Info("http server listening", "addr", s.httpServer.Addr)
		if err := s.httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		s.logger.Info("shutting down http server")
		if err := s.httpServer.Shutdown(shutdownCtx); err != nil {
			return err
		}
		return <-errCh
	}
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	user, _ := auth.UserFromContext(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"user": user,
	})
}

func (s *Server) handleWSToken(w http.ResponseWriter, r *http.Request) {
	user, _ := auth.UserFromContext(r.Context())
	ticket, err := s.verifier.IssueWSTicket(user)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to issue ws ticket"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"ticket": ticket})
}

func (s *Server) immutableStaticMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		if s.etag != "" {
			w.Header().Set("ETag", s.etag)
			if r.Header.Get("If-None-Match") == s.etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) staticCacheMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Prevent stale HTML / unversioned files inside Telegram WebView while allowing 304 validation.
		w.Header().Set("Cache-Control", "no-cache")
		if s.etag != "" {
			w.Header().Set("ETag", s.etag)
			if r.Header.Get("If-None-Match") == s.etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
		if len(s.indexHTML) > 0 && (r.URL.Path == "/" || r.URL.Path == "/index.html") {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(s.indexHTML)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func buildVersionedIndex(staticFS fs.FS, assetVer string) []byte {
	if staticFS == nil || assetVer == "" {
		return nil
	}
	raw, err := fs.ReadFile(staticFS, "index.html")
	if err != nil {
		return nil
	}
	prefix := "/v/" + assetVer + "/"
	replacer := strings.NewReplacer(
		`href="/css/`, `href="`+prefix+`css/`,
		`src="/js/`, `src="`+prefix+`js/`,
		`href="/js/`, `href="`+prefix+`js/`,
	)
	return []byte(replacer.Replace(string(raw)))
}

func computeStaticETag(staticFS fs.FS) (string, string) {
	if staticFS == nil {
		return "", ""
	}
	h := sha256.New()
	_ = fs.WalkDir(staticFS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		data, readErr := fs.ReadFile(staticFS, path)
		if readErr != nil {
			return nil
		}
		h.Write([]byte(path))
		h.Write(data)
		return nil
	})
	ver := hex.EncodeToString(h.Sum(nil))[:16]
	return `"` + ver + `"`, ver
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
