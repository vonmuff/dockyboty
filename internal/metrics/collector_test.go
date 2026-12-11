package metrics

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestCollector_ReadsProcAndCalculatesDeltas(t *testing.T) {
	procDir := t.TempDir()
	writeFixture(t, filepath.Join(procDir, "stat"), "cpu  100 0 50 850 0 0 0 0 0 0\ncpu0 50 0 25 425 0 0 0 0 0 0\ncpu1 50 0 25 425 0 0 0 0 0 0\n")
	writeFixture(t, filepath.Join(procDir, "meminfo"), "MemTotal:        1000000 kB\nMemAvailable:     250000 kB\nSwapTotal:        500000 kB\nSwapFree:         400000 kB\n")
	writeFixture(t, filepath.Join(procDir, "loadavg"), "0.42 0.35 0.28 1/120 4321\n")
	writeFixture(t, filepath.Join(procDir, "uptime"), "12345.67 24000.00\n")
	writeFixture(t, filepath.Join(procDir, "1", "net", "dev"), ""+
		"Inter-|   Receive                                                |  Transmit\n"+
		" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n"+
		"    lo: 999999 10 0 0 0 0 0 0 999999 10 0 0 0 0 0 0\n"+
		"docker0: 55555 10 0 0 0 0 0 0 55555 10 0 0 0 0 0 0\n"+
		"veth123: 44444 10 0 0 0 0 0 0 44444 10 0 0 0 0 0 0\n"+
		"  eth0: 1000 10 0 0 0 0 0 0 2000 10 0 0 0 0 0 0\n")

	rootDir := t.TempDir()
	writeFixture(t, filepath.Join(rootDir, "etc", "hostname"), "spotyboty-vm\n")

	c := NewCollector(procDir, rootDir, time.Second, 3)

	s1 := c.CollectOnce()
	if s1.Hostname != "spotyboty-vm" {
		t.Fatalf("expected hostname spotyboty-vm from hostRoot, got %q", s1.Hostname)
	}
	if s1.CPUCores != 2 {
		t.Fatalf("expected 2 cores, got %d", s1.CPUCores)
	}
	if s1.MemPercent != 75.0 {
		t.Fatalf("expected MemPercent 75.0, got %.1f", s1.MemPercent)
	}
	if s1.Load1 != 0.42 || s1.UptimeSec != 12345 {
		t.Fatalf("unexpected load/uptime: %+v", s1)
	}
	if s1.NetRxTotal != 1000 || s1.NetTxTotal != 2000 {
		t.Fatalf("expected lo ignored and eth0 read, got rx=%d tx=%d", s1.NetRxTotal, s1.NetTxTotal)
	}

	// Second tick: total CPU +1000, idle +700 => 30% usage
	writeFixture(t, filepath.Join(procDir, "stat"), "cpu  350 0 100 1550 0 0 0 0 0 0\ncpu0 175 0 50 775 0 0 0 0 0 0\ncpu1 175 0 50 775 0 0 0 0 0 0\n")
	s2 := c.CollectOnce()
	if s2.CPUPercent != 30.0 {
		t.Fatalf("expected CPUPercent 30.0, got %.1f", s2.CPUPercent)
	}
}

func TestCollector_RingBufferAndSubscribers(t *testing.T) {
	procDir := t.TempDir()
	writeFixture(t, filepath.Join(procDir, "stat"), "cpu  100 0 50 850 0 0 0 0 0 0\ncpu0 100 0 50 850 0 0 0 0 0 0\n")
	writeFixture(t, filepath.Join(procDir, "meminfo"), "MemTotal: 1000 kB\nMemAvailable: 500 kB\n")
	writeFixture(t, filepath.Join(procDir, "loadavg"), "0.10 0.20 0.30 1/1 1\n")
	writeFixture(t, filepath.Join(procDir, "uptime"), "100.0 100.0\n")

	c := NewCollector(procDir, t.TempDir(), time.Second, 3)
	ch, unsub := c.Subscribe()
	defer unsub()

	for i := 0; i < 5; i++ {
		c.CollectOnce()
		select {
		case <-ch:
		case <-time.After(time.Second):
			t.Fatalf("expected snapshot on subscriber channel at iteration %d", i)
		}
	}

	hist := c.History()
	if len(hist) != 3 {
		t.Fatalf("expected ring buffer capped at 3, got %d", len(hist))
	}
	if hist[0].Timestamp > hist[1].Timestamp || hist[1].Timestamp > hist[2].Timestamp {
		t.Fatalf("history is not in chronological order: %+v", hist)
	}
}

func TestCollector_HistoryRanges1h12h24h(t *testing.T) {
	c := NewCollector("/proc", "/", 2*time.Second, 10)
	base := time.Unix(1700000000, 0).Truncate(time.Minute)

	// Feed 1500 minutes (25h) of synthetic snapshots so 24h ring wraps cleanly.
	for m := 0; m < 1500; m++ {
		ts := base.Add(time.Duration(m) * time.Minute).UnixMilli()
		c.RecordSnapshot(Snapshot{
			Timestamp:  ts,
			CPUPercent: float64(m % 100),
			MemPercent: 50,
		})
	}

	h1 := c.HistoryRange("1h")
	if len(h1) != 60 {
		t.Fatalf("expected 60 points for 1h, got %d", len(h1))
	}
	if h1[0].Timestamp >= h1[len(h1)-1].Timestamp {
		t.Fatalf("1h history not chronological")
	}

	h12 := c.HistoryRange("12h")
	if len(h12) != 144 {
		t.Fatalf("expected 144 downsampled points for 12h, got %d", len(h12))
	}

	h24 := c.HistoryRange("24h")
	if len(h24) != 144 {
		t.Fatalf("expected 144 downsampled points for 24h, got %d", len(h24))
	}
	if h24[0].Timestamp >= h24[len(h24)-1].Timestamp {
		t.Fatalf("24h history not chronological")
	}
}
