package alerts

import (
	"context"
	"fmt"
	"html"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"dockyboty/internal/ai"
	"dockyboty/internal/docker"
	"dockyboty/internal/metrics"
)

const (
	SeverityInfo     = "info"
	SeverityRecovery = "recovery"
	SeverityWarning  = "warning"
	SeverityCritical = "critical"

	hysteresisMargin = 8.0
)

// Alert represents a triggered operational event kept in memory and sent to Telegram.
type Alert struct {
	ID        string `json:"id"`
	Key       string `json:"key"`
	Source    string `json:"source"`
	Severity  string `json:"severity"`
	Title     string `json:"title"`
	Message   string `json:"message"`
	Timestamp int64  `json:"ts"`
}

// RulesConfig describes active alert thresholds exposed to the UI.
type RulesConfig struct {
	RAMThreshold  float64  `json:"ram_threshold"`
	DiskThreshold float64  `json:"disk_threshold"`
	CooldownSec   int64    `json:"cooldown_sec"`
	SSLDomains    []string `json:"ssl_domains"`
	SSLWarnDays   int      `json:"ssl_warn_days"`
}

// Notifier delivers alert text to the administrator (implemented by internal/bot).
type Notifier interface {
	SendAlert(ctx context.Context, text string) error
}

// Provider exposes read-only alert history and rule state to the HTTP server.
type Provider interface {
	List() []Alert
	SSLStatuses() []SSLStatus
	Rules() RulesConfig
}

// Manager monitors host metrics, Docker events, and SSL certificates with cooldown deduplication.
type Manager struct {
	rules    RulesConfig
	cooldown time.Duration
	maxItems int

	metrics  metrics.Provider
	docker   docker.Client
	notifier Notifier
	analyzer ai.Analyzer
	logger   *slog.Logger
	now      func() time.Time
	sslCheck func(ctx context.Context, domain string, warnDays int, now time.Time) SSLStatus

	seq atomic.Uint64

	mu       sync.RWMutex
	history  []Alert
	lastSent map[string]time.Time
	active   map[string]bool
	sslState []SSLStatus
}

// NewManager creates an alerts Manager with explicit dependencies.
func NewManager(
	ramThreshold, diskThreshold float64,
	cooldown time.Duration,
	sslDomains []string,
	sslWarnDays int,
	metricsProvider metrics.Provider,
	dockerClient docker.Client,
	notifier Notifier,
	logger *slog.Logger,
) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	if sslDomains == nil {
		sslDomains = []string{}
	}
	return &Manager{
		rules: RulesConfig{
			RAMThreshold:  ramThreshold,
			DiskThreshold: diskThreshold,
			CooldownSec:   int64(cooldown.Seconds()),
			SSLDomains:    sslDomains,
			SSLWarnDays:   sslWarnDays,
		},
		cooldown: cooldown,
		maxItems: 100,
		metrics:  metricsProvider,
		docker:   dockerClient,
		notifier: notifier,
		logger:   logger,
		now:      time.Now,
		sslCheck: CheckSSLDomain,
		history:  make([]Alert, 0, 32),
		lastSent: make(map[string]time.Time),
		active:   make(map[string]bool),
		sslState: make([]SSLStatus, 0, len(sslDomains)),
	}
}

// SetAnalyzer attaches an optional AI analyzer used to enrich crash/OOM alerts.
func (m *Manager) SetAnalyzer(a ai.Analyzer) {
	m.mu.Lock()
	m.analyzer = a
	m.mu.Unlock()
}

// Run starts background watchers for metrics, Docker events, and SSL expiry until ctx is canceled.
func (m *Manager) Run(ctx context.Context) {
	var wg sync.WaitGroup

	if m.metrics != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.watchMetrics(ctx)
		}()
	}

	if m.docker != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.watchDockerEvents(ctx)
		}()
	}

	if len(m.rules.SSLDomains) > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.watchSSL(ctx)
		}()
	}

	wg.Wait()
}

// List returns recent alerts in reverse chronological order (newest first).
func (m *Manager) List() []Alert {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]Alert, len(m.history))
	for i := range m.history {
		out[i] = m.history[len(m.history)-1-i]
	}
	return out
}

// SSLStatuses returns the latest certificate check results.
func (m *Manager) SSLStatuses() []SSLStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]SSLStatus, len(m.sslState))
	copy(out, m.sslState)
	return out
}

// Rules returns active alert thresholds.
func (m *Manager) Rules() RulesConfig {
	return m.rules
}

// EvaluateSnapshot checks a host metrics snapshot against RAM and Disk thresholds
// with hysteresis and recovery notifications.
func (m *Manager) EvaluateSnapshot(ctx context.Context, snap metrics.Snapshot) {
	if snap.MemTotal > 0 {
		m.evaluateThreshold(
			ctx,
			"system:ram",
			snap.MemPercent,
			m.rules.RAMThreshold,
			Alert{
				Key:      "system:ram",
				Source:   "system",
				Severity: SeverityCritical,
				Title:    "Высокое потребление RAM",
				Message:  fmt.Sprintf("Использовано %.1f%% памяти (порог %.0f%%)", snap.MemPercent, m.rules.RAMThreshold),
			},
			Alert{
				Key:      "system:ram:recovered",
				Source:   "system",
				Severity: SeverityRecovery,
				Title:    "RAM вернулась в норму",
				Message:  fmt.Sprintf("Использование памяти снизилось до %.1f%% (порог %.0f%%)", snap.MemPercent, m.rules.RAMThreshold),
			},
		)
	}

	if snap.DiskTotal > 0 {
		m.evaluateThreshold(
			ctx,
			"system:disk",
			snap.DiskPercent,
			m.rules.DiskThreshold,
			Alert{
				Key:      "system:disk",
				Source:   "system",
				Severity: SeverityWarning,
				Title:    "Заканчивается место на диске",
				Message:  fmt.Sprintf("Занято %.1f%% диска (порог %.0f%%)", snap.DiskPercent, m.rules.DiskThreshold),
			},
			Alert{
				Key:      "system:disk:recovered",
				Source:   "system",
				Severity: SeverityRecovery,
				Title:    "Место на диске в норме",
				Message:  fmt.Sprintf("Занято %.1f%% диска (порог %.0f%%)", snap.DiskPercent, m.rules.DiskThreshold),
			},
		)
	}
}

func (m *Manager) evaluateThreshold(ctx context.Context, key string, value, threshold float64, firingAlert, recoveryAlert Alert) {
	if value >= threshold {
		m.mu.Lock()
		m.active[key] = true
		m.mu.Unlock()
		m.Trigger(ctx, firingAlert)
		return
	}

	recoverAt := threshold - hysteresisMargin
	if recoverAt < 0 {
		recoverAt = 0
	}
	if value <= recoverAt {
		m.mu.Lock()
		wasActive := m.active[key]
		if wasActive {
			m.active[key] = false
			delete(m.lastSent, key)
		}
		m.mu.Unlock()

		if wasActive {
			m.recordAndNotify(ctx, recoveryAlert)
		}
	}
}

// EvaluateDockerEvent inspects a Docker lifecycle event and triggers alerts on crashes or OOM.
func (m *Manager) EvaluateDockerEvent(ctx context.Context, ev docker.Event) {
	name := ev.ContainerName
	if name == "" {
		name = ev.ContainerID
	}

	var fired bool
	switch ev.Action {
	case "oom":
		fired = m.Trigger(ctx, Alert{
			Key:      "docker:oom:" + name,
			Source:   "docker",
			Severity: SeverityCritical,
			Title:    fmt.Sprintf("OOM Kill: %s", name),
			Message:  fmt.Sprintf("Контейнер %s был убит из-за нехватки памяти (OOM)", name),
		})
	case "die":
		// Ignore clean stop/exit with code 0.
		if ev.ExitCode == "0" {
			return
		}
		code := ev.ExitCode
		if code == "" {
			code = "unknown"
		}
		fired = m.Trigger(ctx, Alert{
			Key:      "docker:die:" + name,
			Source:   "docker",
			Severity: SeverityCritical,
			Title:    fmt.Sprintf("Контейнер упал: %s", name),
			Message:  fmt.Sprintf("Контейнер %s завершился с кодом %s", name, code),
		})
	}

	if fired && ev.ContainerID != "" {
		m.mu.RLock()
		analyzer := m.analyzer
		m.mu.RUnlock()
		if analyzer != nil && m.docker != nil && m.notifier != nil {
			go m.sendCrashDiagnosis(ctx, analyzer, ev.ContainerID, name)
		}
	}
}

func (m *Manager) sendCrashDiagnosis(parentCtx context.Context, analyzer ai.Analyzer, containerID, fallbackName string) {
	diagCtx, cancel := context.WithTimeout(parentCtx, 25*time.Second)
	defer cancel()

	detail, err := m.docker.InspectContainer(diagCtx, containerID)
	if err != nil {
		detail.Name = fallbackName
	}

	logCtx, logCancel := context.WithTimeout(diagCtx, 5*time.Second)
	linesCh, errCh := m.docker.StreamLogs(logCtx, containerID, 60, false)
	var lines []string
	for l := range linesCh {
		if l.Message != "" {
			lines = append(lines, l.Message)
		}
	}
	<-errCh
	logCancel()

	diag, err := analyzer.AnalyzeLogs(diagCtx, ai.LogRequest{
		ContainerName: detail.Name,
		Image:         detail.Image,
		State:         detail.State,
		Status:        detail.Status,
		Health:        detail.Health,
		ExitCode:      detail.ExitCode,
		OOMKilled:     detail.OOMKilled,
		RestartCount:  detail.RestartCount,
		MemoryLimit:   detail.MemoryLimit,
		Lines:         lines,
	})
	if err != nil {
		m.logger.Warn("crash ai diagnosis failed", "container", detail.Name, "err", err)
		return
	}

	var b strings.Builder
	fmt.Fprintf(&b, "🔍 <b>Разбор: %s</b>\n%s", html.EscapeString(detail.Name), html.EscapeString(diag.Summary))
	if diag.RootCause != "" {
		fmt.Fprintf(&b, "\n\n<b>Причина:</b>\n<code>%s</code>", html.EscapeString(diag.RootCause))
	}
	if len(diag.Actions) > 0 {
		b.WriteString("\n\n<b>Что проверить:</b>")
		for _, step := range diag.Actions {
			fmt.Fprintf(&b, "\n• %s", html.EscapeString(step))
		}
	}
	if err := m.notifier.SendAlert(diagCtx, b.String()); err != nil {
		m.logger.Warn("failed to send crash diagnosis alert", "container", detail.Name, "err", err)
	}
}

// Trigger applies cooldown deduplication, stores the alert, and notifies Telegram.
// Returns true if the alert fired (was not suppressed by cooldown).
func (m *Manager) Trigger(ctx context.Context, a Alert) bool {
	now := m.now()

	m.mu.Lock()
	if last, ok := m.lastSent[a.Key]; ok && m.cooldown > 0 && now.Sub(last) < m.cooldown {
		m.mu.Unlock()
		return false
	}
	m.lastSent[a.Key] = now
	m.mu.Unlock()

	m.recordAndNotify(ctx, a)
	return true
}

func (m *Manager) recordAndNotify(ctx context.Context, a Alert) {
	now := m.now()
	id := m.seq.Add(1)
	a.ID = fmt.Sprintf("%d-%d", now.Unix(), id)
	a.Timestamp = now.UnixMilli()

	m.mu.Lock()
	m.history = append(m.history, a)
	if len(m.history) > m.maxItems {
		m.history = m.history[len(m.history)-m.maxItems:]
	}
	m.mu.Unlock()

	if m.notifier != nil {
		icon := "⚠️"
		switch a.Severity {
		case SeverityCritical:
			icon = "🚨"
		case SeverityRecovery:
			icon = "✅"
		case SeverityInfo:
			icon = "ℹ️"
		}
		text := fmt.Sprintf("%s <b>%s</b>\n%s", icon, html.EscapeString(a.Title), html.EscapeString(a.Message))
		if err := m.notifier.SendAlert(ctx, text); err != nil {
			m.logger.Warn("failed to send telegram alert", "key", a.Key, "err", err)
		}
	}
}

func (m *Manager) watchMetrics(ctx context.Context) {
	ch, unsub := m.metrics.Subscribe()
	defer unsub()

	for {
		select {
		case <-ctx.Done():
			return
		case snap, ok := <-ch:
			if !ok {
				return
			}
			m.EvaluateSnapshot(ctx, snap)
		}
	}
}

func (m *Manager) watchDockerEvents(ctx context.Context) {
	backoff := 2 * time.Second

	for {
		if ctx.Err() != nil {
			return
		}
		evCh, errCh := m.docker.WatchEvents(ctx)
		for ev := range evCh {
			backoff = 2 * time.Second
			m.EvaluateDockerEvent(ctx, ev)
		}
		if err := <-errCh; err != nil && ctx.Err() == nil {
			m.logger.Debug("docker events stream disconnected", "err", err, "retry_in", backoff)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func (m *Manager) watchSSL(ctx context.Context) {
	m.runSSLChecks(ctx)

	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.runSSLChecks(ctx)
		}
	}
}

func (m *Manager) runSSLChecks(ctx context.Context) {
	now := m.now()
	results := make([]SSLStatus, 0, len(m.rules.SSLDomains))
	for _, domain := range m.rules.SSLDomains {
		if ctx.Err() != nil {
			return
		}
		st := m.sslCheck(ctx, domain, m.rules.SSLWarnDays, now)
		results = append(results, st)

		if st.Error != "" {
			m.Trigger(ctx, Alert{
				Key:      "ssl:err:" + st.Domain,
				Source:   "ssl",
				Severity: SeverityWarning,
				Title:    fmt.Sprintf("Ошибка проверки SSL: %s", st.Domain),
				Message:  st.Error,
			})
		} else if !st.OK {
			sev := SeverityWarning
			if st.DaysLeft <= 3 {
				sev = SeverityCritical
			}
			m.Trigger(ctx, Alert{
				Key:      "ssl:exp:" + st.Domain,
				Source:   "ssl",
				Severity: sev,
				Title:    fmt.Sprintf("Истекает SSL: %s", st.Domain),
				Message:  fmt.Sprintf("До истечения сертификата осталось %d дн. (до %s)", st.DaysLeft, st.ExpiresAt),
			})
		}
	}

	m.mu.Lock()
	m.sslState = results
	m.mu.Unlock()
}
