package alerts

import (
	"context"
	"sync"
	"testing"
	"time"

	"dockyboty/internal/ai"
	"dockyboty/internal/docker"
	"dockyboty/internal/metrics"
)

type fakeNotifier struct {
	mu       sync.Mutex
	messages []string
}

func (f *fakeNotifier) SendAlert(_ context.Context, text string) error {
	f.mu.Lock()
	f.messages = append(f.messages, text)
	f.mu.Unlock()
	return nil
}

func TestManager_CooldownAndThresholds(t *testing.T) {
	notifier := &fakeNotifier{}
	currentTime := time.Unix(1700000000, 0)

	m := NewManager(90, 85, 10*time.Minute, nil, 14, nil, nil, notifier, nil)
	m.now = func() time.Time { return currentTime }

	ctx := context.Background()

	// Below thresholds -> no alerts
	m.EvaluateSnapshot(ctx, metrics.Snapshot{MemTotal: 100, MemPercent: 50, DiskTotal: 100, DiskPercent: 40})
	if len(m.List()) != 0 {
		t.Fatalf("expected 0 alerts, got %d", len(m.List()))
	}

	// Exceed RAM -> fires once
	m.EvaluateSnapshot(ctx, metrics.Snapshot{MemTotal: 100, MemPercent: 95, DiskTotal: 100, DiskPercent: 40})
	if len(m.List()) != 1 || len(notifier.messages) != 1 {
		t.Fatalf("expected 1 RAM alert, got list=%d sent=%d", len(m.List()), len(notifier.messages))
	}

	// Still within cooldown -> suppressed
	currentTime = currentTime.Add(5 * time.Minute)
	m.EvaluateSnapshot(ctx, metrics.Snapshot{MemTotal: 100, MemPercent: 96, DiskTotal: 100, DiskPercent: 40})
	if len(m.List()) != 1 {
		t.Fatalf("expected cooldown suppression, got %d alerts", len(m.List()))
	}

	// After cooldown -> fires again
	currentTime = currentTime.Add(6 * time.Minute)
	m.EvaluateSnapshot(ctx, metrics.Snapshot{MemTotal: 100, MemPercent: 97, DiskTotal: 100, DiskPercent: 88})
	if len(m.List()) != 3 {
		t.Fatalf("expected 3 alerts (RAM + Disk), got %d", len(m.List()))
	}
	// Newest first
	if m.List()[0].Key != "system:disk" {
		t.Fatalf("expected newest alert first (system:disk), got %s", m.List()[0].Key)
	}
}

func TestManager_DockerEvents(t *testing.T) {
	notifier := &fakeNotifier{}
	m := NewManager(90, 85, time.Minute, nil, 14, nil, nil, notifier, nil)
	ctx := context.Background()

	// Clean exit 0 -> ignored
	m.EvaluateDockerEvent(ctx, docker.Event{Action: "die", ContainerName: "backup", ExitCode: "0"})
	if len(m.List()) != 0 {
		t.Fatalf("expected exit 0 to be ignored, got %d", len(m.List()))
	}

	// Crash exit 137 -> alert
	m.EvaluateDockerEvent(ctx, docker.Event{Action: "die", ContainerName: "api", ExitCode: "137"})
	// OOM -> alert
	m.EvaluateDockerEvent(ctx, docker.Event{Action: "oom", ContainerName: "api"})

	list := m.List()
	if len(list) != 2 {
		t.Fatalf("expected 2 docker alerts, got %d", len(list))
	}
	if list[0].Key != "docker:oom:api" || list[1].Key != "docker:die:api" {
		t.Fatalf("unexpected alert order/keys: %+v", list)
	}
}

func TestManager_DockerEventSendsAIDiagnosis(t *testing.T) {
	notifier := &fakeNotifier{}
	mockDocker := docker.NewMockClient()
	containers, err := mockDocker.ListContainers(context.Background())
	if err != nil || len(containers) == 0 {
		t.Fatalf("expected mock containers, err=%v", err)
	}

	m := NewManager(90, 85, 10*time.Minute, nil, 14, nil, mockDocker, notifier, nil)
	m.SetAnalyzer(ai.NewMockAnalyzer())

	ctx := context.Background()
	m.EvaluateDockerEvent(ctx, docker.Event{
		Action:        "die",
		ContainerID:   containers[0].ID,
		ContainerName: containers[0].Name,
		ExitCode:      "137",
	})

	// Wait briefly for the async diagnosis goroutine.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		notifier.mu.Lock()
		n := len(notifier.messages)
		notifier.mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	notifier.mu.Lock()
	defer notifier.mu.Unlock()
	if len(notifier.messages) != 2 {
		t.Fatalf("expected 2 telegram messages (crash alert + AI diagnosis), got %d: %#v", len(notifier.messages), notifier.messages)
	}
}

func TestManager_SSLChecks(t *testing.T) {
	notifier := &fakeNotifier{}
	m := NewManager(90, 85, time.Hour, []string{"good.example.com", "expiring.example.com"}, 14, nil, nil, notifier, nil)
	m.sslCheck = func(_ context.Context, domain string, warnDays int, now time.Time) SSLStatus {
		if domain == "good.example.com" {
			return SSLStatus{Domain: domain, DaysLeft: 60, OK: true, CheckedAt: now.UnixMilli()}
		}
		return SSLStatus{Domain: domain, DaysLeft: 5, OK: false, ExpiresAt: "2026-12-13T00:00:00Z", CheckedAt: now.UnixMilli()}
	}

	m.runSSLChecks(context.Background())

	if len(m.SSLStatuses()) != 2 {
		t.Fatalf("expected 2 ssl statuses, got %d", len(m.SSLStatuses()))
	}
	if len(m.List()) != 1 || m.List()[0].Key != "ssl:exp:expiring.example.com" {
		t.Fatalf("expected 1 expiring ssl alert, got %+v", m.List())
	}
}

func TestManager_HysteresisAndRecovery(t *testing.T) {
	notifier := &fakeNotifier{}
	currentTime := time.Unix(1700000000, 0)

	m := NewManager(90, 85, 15*time.Minute, nil, 14, nil, nil, notifier, nil)
	m.now = func() time.Time { return currentTime }
	ctx := context.Background()

	// Spike RAM >= 90 -> fires alert
	m.EvaluateSnapshot(ctx, metrics.Snapshot{MemTotal: 100, MemPercent: 92})
	if len(m.List()) != 1 || m.List()[0].Severity != SeverityCritical {
		t.Fatalf("expected critical RAM alert, got %+v", m.List())
	}

	// Drops slightly to 86% (still inside hysteresis band 82..90) -> NO recovery yet
	m.EvaluateSnapshot(ctx, metrics.Snapshot{MemTotal: 100, MemPercent: 86})
	if len(m.List()) != 1 {
		t.Fatalf("expected no recovery inside hysteresis band, got %d alerts", len(m.List()))
	}

	// Drops to 81% (<= 90 - 8) -> fires recovery alert with ✅
	m.EvaluateSnapshot(ctx, metrics.Snapshot{MemTotal: 100, MemPercent: 81})
	if len(m.List()) != 2 || m.List()[0].Severity != SeverityRecovery {
		t.Fatalf("expected recovery alert, got %+v", m.List())
	}

	// Staying low -> does NOT repeat recovery
	m.EvaluateSnapshot(ctx, metrics.Snapshot{MemTotal: 100, MemPercent: 70})
	if len(m.List()) != 2 {
		t.Fatalf("expected no duplicate recovery, got %d alerts", len(m.List()))
	}

	// New spike right after full recovery -> fires immediately (cooldown cleared on recovery)
	m.EvaluateSnapshot(ctx, metrics.Snapshot{MemTotal: 100, MemPercent: 93})
	if len(m.List()) != 3 || m.List()[0].Severity != SeverityCritical {
		t.Fatalf("expected immediate alert after recovery, got %+v", m.List())
	}
}
