package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"dockyboty/internal/auth"
	"dockyboty/internal/config"
	"dockyboty/internal/docker"
	"dockyboty/internal/metrics"
	"dockyboty/internal/server"
	"dockyboty/web"
)

func main() {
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

	verifier := auth.NewVerifier(cfg.BotToken, cfg.AdminID, cfg.AuthMaxAge, cfg.DevAuthBypass)
	srv := server.New(cfg.ListenAddr, verifier, collector, dockerClient, staticFS, logger)

	if err := srv.Run(ctx); err != nil {
		logger.Error("server exited with error", "err", err)
		os.Exit(1)
	}
	logger.Info("dockyboty stopped cleanly")
}
