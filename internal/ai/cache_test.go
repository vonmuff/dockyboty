package ai

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

type countingAnalyzer struct {
	calls atomic.Int32
}

func (c *countingAnalyzer) AnalyzeLogs(_ context.Context, req LogRequest) (Diagnosis, error) {
	c.calls.Add(1)
	return Diagnosis{
		Severity:  "warning",
		Summary:   "test summary for " + req.ContainerName,
		RootCause: "sample cause",
		Actions:   []string{"step 1"},
		Model:     "test-model",
		LinesUsed: len(req.Lines),
	}, nil
}

func TestCachedAnalyzer_HitMissAndTTL(t *testing.T) {
	inner := &countingAnalyzer{}
	now := time.Unix(1700000000, 0)

	cached := NewCachedAnalyzer(inner, 10*time.Minute, 2)
	cached.now = func() time.Time { return now }

	req := LogRequest{
		ContainerName: "api",
		State:         "exited",
		ExitCode:      1,
		Lines:         []string{"error: db connection refused"},
	}

	// 1st call -> cache miss
	d1, err := cached.AnalyzeLogs(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if d1.Cached || inner.calls.Load() != 1 {
		t.Fatalf("expected miss on 1st call: cached=%v calls=%d", d1.Cached, inner.calls.Load())
	}

	// 2nd identical call -> cache hit
	d2, err := cached.AnalyzeLogs(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !d2.Cached || inner.calls.Load() != 1 {
		t.Fatalf("expected hit on 2nd call: cached=%v calls=%d", d2.Cached, inner.calls.Load())
	}

	// Changed log line -> cache miss
	reqChanged := req
	reqChanged.Lines = []string{"error: db connection refused", "retrying..."}
	d3, err := cached.AnalyzeLogs(context.Background(), reqChanged)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if d3.Cached || inner.calls.Load() != 2 {
		t.Fatalf("expected miss on changed logs: cached=%v calls=%d", d3.Cached, inner.calls.Load())
	}

	// After TTL expires -> cache miss again
	now = now.Add(11 * time.Minute)
	d4, err := cached.AnalyzeLogs(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if d4.Cached || inner.calls.Load() != 3 {
		t.Fatalf("expected miss after TTL: cached=%v calls=%d", d4.Cached, inner.calls.Load())
	}
}
