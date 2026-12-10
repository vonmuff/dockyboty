package main

import (
	"context"
	"fmt"
	"log/slog"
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

	tgBot := bot.New(
		cfg.BotToken,
		cfg.AdminID,
		cfg.WebAppURL,
		func(statusCtx context.Context) string {
			return formatStatusSummary(statusCtx, collector, dockerClient)
		},
		logger,
	)
	go tgBot.Run(ctx)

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
	go alertsMgr.Run(ctx)

	var aiAnalyzer ai.Analyzer
	if cfg.AIAPIKey != "" {
		logger.Info("ai log triage enabled", "model", cfg.AIModel)
		aiAnalyzer = ai.NewClient(cfg.AIAPIURL, cfg.AIAPIKey, cfg.AIModel, cfg.AITimeout)
	} else if cfg.MockDocker {
		logger.Info("using mock ai analyzer")
		aiAnalyzer = ai.NewMockAnalyzer()
	}

	verifier := auth.NewVerifier(cfg.BotToken, cfg.AdminID, cfg.AuthMaxAge, cfg.DevAuthBypass)
	srv := server.New(cfg.ListenAddr, verifier, collector, dockerClient, alertsMgr, aiAnalyzer, staticFS, logger)

	if err := srv.Run(ctx); err != nil {
		logger.Error("server exited with error", "err", err)
		os.Exit(1)
	}
	logger.Info("dockyboty stopped cleanly")
}

func formatStatusSummary(ctx context.Context, m metrics.Provider, d docker.Client) string {
	var b strings.Builder
	b.WriteString("<b>DockyBoty · Статус</b>\n")

	if snap, ok := m.Latest(); ok {
		fmt.Fprintf(&b, "\n<b>Хост:</b> <code>%s</code>\n", bot.EscapeHTML(snap.Hostname))
		fmt.Fprintf(&b, "CPU: <code>%.1f%%</code> (%d vCPU, load %.2f)\n", snap.CPUPercent, snap.CPUCores, snap.Load1)
		fmt.Fprintf(&b, "RAM: <code>%.1f%%</code> (%s / %s)\n", snap.MemPercent, formatBytes(snap.MemUsed), formatBytes(snap.MemTotal))
		fmt.Fprintf(&b, "Disk: <code>%.1f%%</code> (%s / %s)\n", snap.DiskPercent, formatBytes(snap.DiskUsed), formatBytes(snap.DiskTotal))
		fmt.Fprintf(&b, "Uptime: <code>%s</code>\n", formatUptime(snap.UptimeSec))
	} else {
		b.WriteString("\nМетрики ещё собираются...\n")
	}

	if d != nil {
		list, err := d.ListContainers(ctx)
		if err != nil {
			fmt.Fprintf(&b, "\nDocker: ошибка (%s)", bot.EscapeHTML(err.Error()))
		} else {
			running := 0
			for _, c := range list {
				if c.State == "running" {
					running++
				}
			}
			fmt.Fprintf(&b, "\n<b>Docker:</b> <code>%d/%d</code> running", running, len(list))
		}
	}

	return b.String()
}

func formatBytes(b uint64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := uint64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

func formatUptime(sec uint64) string {
	days := sec / 86400
	hours := (sec % 86400) / 3600
	mins := (sec % 3600) / 60
	if days > 0 {
		return fmt.Sprintf("%dd %dh %dm", days, hours, mins)
	}
	return fmt.Sprintf("%dh %dm", hours, mins)
}
