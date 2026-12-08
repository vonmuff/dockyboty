package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"dockyboty/internal/auth"
	"dockyboty/internal/config"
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

	verifier := auth.NewVerifier(cfg.BotToken, cfg.AdminID, cfg.AuthMaxAge, cfg.DevAuthBypass)
	srv := server.New(cfg.ListenAddr, verifier, staticFS, logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := srv.Run(ctx); err != nil {
		logger.Error("server exited with error", "err", err)
		os.Exit(1)
	}
	logger.Info("dockyboty stopped cleanly")
}
