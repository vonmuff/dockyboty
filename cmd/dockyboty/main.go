package main

import (
	"context"
	"fmt"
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

	tgBot := bot.New(
		cfg.BotToken,
		cfg.AdminID,
		cfg.WebAppURL,
		func(statusCtx context.Context) string {
			return formatStatusSummary(statusCtx, collector, dockerClient)
		},
		logger,
	)
	if aiAnalyzer != nil {
		tgBot.SetAnalyzeProvider(func(analyzeCtx context.Context, target string) string {
			return formatContainerAnalysis(analyzeCtx, dockerClient, aiAnalyzer, target)
		})
	}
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
	if opsAgent != nil {
		tgBot.SetAskProvider(func(askCtx context.Context, question string) string {
			return formatAgentAnswer(askCtx, opsAgent, question)
		})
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

func formatAgentAnswer(ctx context.Context, agent ai.Agent, question string) string {
	askCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()

	res, err := agent.Ask(askCtx, question)
	if err != nil {
		return fmt.Sprintf("Ошибка Ops-агента: <code>%s</code>", bot.EscapeHTML(err.Error()))
	}

	var b strings.Builder
	b.WriteString(bot.EscapeHTML(res.Answer))
	if len(res.ToolsUsed) > 0 {
		fmt.Fprintf(&b, "\n\n<i>Инструменты: %s</i>", bot.EscapeHTML(strings.Join(res.ToolsUsed, ", ")))
	}
	return b.String()
}

func formatContainerAnalysis(ctx context.Context, d docker.Client, analyzer ai.Analyzer, target string) string {
	opCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	containers, err := d.ListContainers(opCtx)
	if err != nil {
		return fmt.Sprintf("Не удалось получить список контейнеров: <code>%s</code>", bot.EscapeHTML(err.Error()))
	}

	var matchedID string
	for _, c := range containers {
		if c.Name == target || c.ID == target || c.ShortID == target {
			matchedID = c.ID
			break
		}
	}
	if matchedID == "" {
		return fmt.Sprintf("Контейнер <code>%s</code> не найден.", bot.EscapeHTML(target))
	}

	logReq, err := ai.BuildLogRequest(opCtx, d, matchedID, nil, ai.DefaultMaxLines)
	if err != nil {
		return fmt.Sprintf("Ошибка inspect: <code>%s</code>", bot.EscapeHTML(err.Error()))
	}

	diag, err := analyzer.AnalyzeLogs(opCtx, logReq)
	if err != nil {
		return fmt.Sprintf("Ошибка AI-разбора: <code>%s</code>", bot.EscapeHTML(err.Error()))
	}

	var b strings.Builder
	fmt.Fprintf(&b, "🔍 <b>Разбор: %s</b>\n%s", bot.EscapeHTML(logReq.ContainerName), bot.EscapeHTML(diag.Summary))
	if diag.RootCause != "" {
		fmt.Fprintf(&b, "\n\n<b>Причина:</b>\n<code>%s</code>", bot.EscapeHTML(diag.RootCause))
	}
	if len(diag.Actions) > 0 {
		b.WriteString("\n\n<b>Что проверить:</b>")
		for _, step := range diag.Actions {
			fmt.Fprintf(&b, "\n• %s", bot.EscapeHTML(step))
		}
	}
	return b.String()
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
