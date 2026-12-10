package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"
	"time"
)

type cacheEntry struct {
	diag      Diagnosis
	createdAt time.Time
}

// CachedAnalyzer deduplicates identical log triage requests in memory by SHA-256 hash.
type CachedAnalyzer struct {
	inner      Analyzer
	ttl        time.Duration
	maxEntries int
	now        func() time.Time

	mu      sync.Mutex
	entries map[string]cacheEntry
}

// NewCachedAnalyzer wraps an Analyzer with a bounded TTL cache.
func NewCachedAnalyzer(inner Analyzer, ttl time.Duration, maxEntries int) *CachedAnalyzer {
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	if maxEntries <= 0 {
		maxEntries = 32
	}
	return &CachedAnalyzer{
		inner:      inner,
		ttl:        ttl,
		maxEntries: maxEntries,
		now:        time.Now,
		entries:    make(map[string]cacheEntry, maxEntries),
	}
}

func (c *CachedAnalyzer) AnalyzeLogs(ctx context.Context, req LogRequest) (Diagnosis, error) {
	if c.inner == nil {
		return Diagnosis{}, nil
	}

	key := computeCacheKey(req)
	now := c.now()

	c.mu.Lock()
	if entry, ok := c.entries[key]; ok {
		if now.Sub(entry.createdAt) < c.ttl {
			diag := cloneDiagnosis(entry.diag)
			diag.Cached = true
			c.mu.Unlock()
			return diag, nil
		}
		delete(c.entries, key)
	}
	c.mu.Unlock()

	diag, err := c.inner.AnalyzeLogs(ctx, req)
	if err != nil {
		return Diagnosis{}, err
	}
	diag.Cached = false

	c.mu.Lock()
	if len(c.entries) >= c.maxEntries {
		c.evictOldestLocked(now)
	}
	c.entries[key] = cacheEntry{
		diag:      cloneDiagnosis(diag),
		createdAt: c.now(),
	}
	c.mu.Unlock()

	return diag, nil
}

func (c *CachedAnalyzer) evictOldestLocked(now time.Time) {
	// First drop any expired entries.
	for k, e := range c.entries {
		if now.Sub(e.createdAt) >= c.ttl {
			delete(c.entries, k)
		}
	}
	if len(c.entries) < c.maxEntries {
		return
	}
	var oldestKey string
	var oldestTime time.Time
	first := true
	for k, e := range c.entries {
		if first || e.createdAt.Before(oldestTime) {
			oldestKey = k
			oldestTime = e.createdAt
			first = false
		}
	}
	if oldestKey != "" {
		delete(c.entries, oldestKey)
	}
}

func computeCacheKey(req LogRequest) string {
	cleaned := SanitizeLines(req.Lines, DefaultMaxLines, DefaultMaxBytes)
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%d\x00%t\x00%d\x00%d\x00",
		req.ContainerName,
		req.Image,
		req.State,
		req.Health,
		req.ExitCode,
		req.OOMKilled,
		req.RestartCount,
		req.MemoryLimit,
	)
	for _, line := range cleaned {
		h.Write([]byte(line))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func cloneDiagnosis(d Diagnosis) Diagnosis {
	if len(d.Actions) > 0 {
		cp := make([]string, len(d.Actions))
		copy(cp, d.Actions)
		d.Actions = cp
	}
	return d
}
