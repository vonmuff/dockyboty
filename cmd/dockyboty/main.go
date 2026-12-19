package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"dockyboty/internal/ai"
	"dockyboty/internal/alerts"
	"dockyboty/internal/auth"
	"dockyboty/internal/bot"
	"dockyboty/internal/config"
	"dockyboty/internal/docker"
	"dockyboty/internal/metrics"
	"dockyboty/internal/server"
	"dockyboty/web"
)

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "-healthcheck" || os.Args[1] == "--healthcheck") {
		os.Exit(runHealthcheck())
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("failed to load config", "err", err)
		os.Exit(1)
	}

	if cfg.DevAuthBypass {
		logger.Warn("DEV_AUTH_BYPASS is enabled — DO NOT USE IN PRODUCTION")
	}

	staticFS, err := web.StaticFS()
	if err != nil {
		logger.Error("failed to load embedded static assets", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Collect host metrics every 2s and keep 180 points (~6 minutes) in memory.
	collector := metrics.NewCollector(cfg.HostProc, cfg.HostRoot, 2*time.Second, 180)
	go collector.Run(ctx)

	var dockerClient docker.Client
	if cfg.MockDocker {
		logger.Info("using mock docker client")
		dockerClient = docker.NewMockClient()
	} else {
		dockerClient = docker.NewClient(cfg.DockerSocket)
	}

	var aiAnalyzer ai.Analyzer
	if cfg.AIAPIKey != "" {
		logger.Info("ai log triage enabled", "model", cfg.AIModel)
		aiAnalyzer = ai.NewCachedAnalyzer(
			ai.NewClient(cfg.AIAPIURL, cfg.AIAPIKey, cfg.AIModel, cfg.AITimeout),
			15*time.Minute,
			32,
		)
	} else if cfg.MockDocker {
		logger.Info("using mock ai analyzer")
		aiAnalyzer = ai.NewCachedAnalyzer(ai.NewMockAnalyzer(), 15*time.Minute, 32)
	}

	tgBot := bot.New(cfg.BotToken, cfg.AdminID, cfg.WebAppURL, logger)
	go func() {
		menuCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := tgBot.SetupMenuButton(menuCtx); err != nil {
			logger.Warn("failed to set telegram menu button", "err", err)
		}
	}()

	alertsMgr := alerts.NewManager(
		cfg.AlertRAMThreshold,
		cfg.AlertDiskThreshold,
		cfg.AlertCooldown,
		cfg.SSLDomains,
		cfg.SSLWarnDays,
		collector,
		dockerClient,
		tgBot,
		logger,
	)
	if aiAnalyzer != nil {
		alertsMgr.SetAnalyzer(aiAnalyzer)
	}
	go alertsMgr.Run(ctx)

	opsTools := ai.NewOpsTools(ai.OpsDeps{
		Metrics: collector,
		Docker:  dockerClient,
		GetAlerts: func() any {
			return map[string]any{
				"rules":  alertsMgr.Rules(),
				"alerts": alertsMgr.List(),
				"ssl":    alertsMgr.SSLStatuses(),
			}
		},
	})

	var opsAgent ai.Agent
	if cfg.AIAPIKey != "" {
		opsAgent = ai.NewAgent(cfg.AIAPIURL, cfg.AIAPIKey, cfg.AIModel, 30*time.Second, opsTools)
	} else if cfg.MockDocker {
		opsAgent = ai.NewMockAgent(opsTools)
	}

	verifier := auth.NewVerifier(cfg.BotToken, cfg.AdminID, cfg.AuthMaxAge, cfg.DevAuthBypass)
	srv := server.New(cfg.ListenAddr, verifier, collector, dockerClient, alertsMgr, aiAnalyzer, staticFS, logger)
	if cfg.WebAppURL != "" {
		srv.SetAllowedOrigin(cfg.WebAppURL)
	}
	if opsAgent != nil {
		srv.SetAgent(opsAgent)
	}

	if err := srv.Run(ctx); err != nil {
		logger.Error("server exited with error", "err", err)
		os.Exit(1)
	}
	logger.Info("dockyboty stopped cleanly")
}

func runHealthcheck() int {
	addr := strings.TrimSpace(os.Getenv("LISTEN_ADDR"))
	if addr == "" {
		addr = ":8080"
	}
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + addr + "/healthz")
	if err != nil {
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
