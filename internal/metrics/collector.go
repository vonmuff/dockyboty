package metrics

import (
	"bufio"
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Snapshot represents a single point-in-time reading of host metrics.
type Snapshot struct {
	Timestamp int64  `json:"ts"`
	Hostname  string `json:"hostname"`

	CPUPercent float64 `json:"cpu_percent"`
	CPUCores   int     `json:"cpu_cores"`

	Load1  float64 `json:"load1"`
	Load5  float64 `json:"load5"`
	Load15 float64 `json:"load15"`

	MemTotal     uint64  `json:"mem_total"`
	MemUsed      uint64  `json:"mem_used"`
	MemAvailable uint64  `json:"mem_available"`
	MemPercent   float64 `json:"mem_percent"`
	SwapTotal    uint64  `json:"swap_total"`
	SwapUsed     uint64  `json:"swap_used"`

	DiskTotal   uint64  `json:"disk_total"`
	DiskUsed    uint64  `json:"disk_used"`
	DiskFree    uint64  `json:"disk_free"`
	DiskPercent float64 `json:"disk_percent"`

	NetRxBytesSec float64 `json:"net_rx_bytes_sec"`
	NetTxBytesSec float64 `json:"net_tx_bytes_sec"`
	NetRxTotal    uint64  `json:"net_rx_total"`
	NetTxTotal    uint64  `json:"net_tx_total"`

	UptimeSec uint64 `json:"uptime_sec"`
}

// Provider exposes read and subscription access to host metrics.
type Provider interface {
	Latest() (Snapshot, bool)
	History() []Snapshot
	HistoryRange(rangeKey string) []Snapshot
	Subscribe() (<-chan Snapshot, func())
}

type cpuSample struct {
	total uint64
	idle  uint64
	valid bool
}

type netSample struct {
	rx    uint64
	tx    uint64
	at    time.Time
	valid bool
}

const minuteHistoryCap = 24 * 60 // 1440 1-minute buckets = 24h in memory

type minuteBucket struct {
	minuteKey  int64
	count      int
	cpuSum     float64
	memPctSum  float64
	memUsedSum float64
	rxSum      float64
	txSum      float64
	last       Snapshot
}

func (b *minuteBucket) add(s Snapshot) {
	b.count++
	b.cpuSum += s.CPUPercent
	b.memPctSum += s.MemPercent
	b.memUsedSum += float64(s.MemUsed)
	b.rxSum += s.NetRxBytesSec
	b.txSum += s.NetTxBytesSec
	b.last = s
}

func (b *minuteBucket) toSnapshot() Snapshot {
	if b.count <= 0 {
		return b.last
	}
	n := float64(b.count)
	out := b.last
	out.CPUPercent = round1(b.cpuSum / n)
	out.MemPercent = round1(b.memPctSum / n)
	out.MemUsed = uint64(b.memUsedSum / n)
	out.NetRxBytesSec = round1(b.rxSum / n)
	out.NetTxBytesSec = round1(b.txSum / n)
	return out
}

// Collector periodically reads host /proc and Statfs metrics into an in-memory ring buffer.
type Collector struct {
	hostProc string
	hostRoot string
	interval time.Duration
	hostname string

	mu          sync.RWMutex
	ring        []Snapshot
	ringPos     int
	ringFull    bool
	minuteRing  []Snapshot
	minutePos   int
	minuteFull  bool
	curBucket   minuteBucket
	latest      Snapshot
	hasLatest   bool
	subscribers map[chan Snapshot]struct{}

	prevCPU cpuSample
	prevNet netSample
}

// NewCollector creates a host metrics collector with a fixed-capacity history ring buffer.
func NewCollector(hostProc, hostRoot string, interval time.Duration, historyCap int) *Collector {
	if hostProc == "" {
		hostProc = "/proc"
	}
	if hostRoot == "" {
		hostRoot = "/"
	}
	if interval <= 0 {
		interval = 2 * time.Second
	}
	if historyCap <= 0 {
		historyCap = 180
	}

	hostname := readHostname(hostRoot)
	return &Collector{
		hostProc:    hostProc,
		hostRoot:    hostRoot,
		interval:    interval,
		hostname:    hostname,
		ring:        make([]Snapshot, historyCap),
		minuteRing:  make([]Snapshot, minuteHistoryCap),
		subscribers: make(map[chan Snapshot]struct{}),
	}
}

// Run collects an initial sample immediately and then ticks until ctx is canceled.
func (c *Collector) Run(ctx context.Context) {
	c.sampleAndPublish()

	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.sampleAndPublish()
		}
	}
}

// CollectOnce takes a single snapshot, appends it to the ring buffer, and notifies subscribers.
func (c *Collector) CollectOnce() Snapshot {
	return c.sampleAndPublish()
}

// Latest returns the most recent snapshot, or false if none has been collected yet.
func (c *Collector) Latest() (Snapshot, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.latest, c.hasLatest
}

// History returns a chronological copy of buffered snapshots.
func (c *Collector) History() []Snapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if !c.ringFull {
		out := make([]Snapshot, c.ringPos)
		copy(out, c.ring[:c.ringPos])
		return out
	}

	n := len(c.ring)
	out := make([]Snapshot, n)
	firstLen := n - c.ringPos
	copy(out, c.ring[c.ringPos:])
	copy(out[firstLen:], c.ring[:c.ringPos])
	return out
}

// HistoryRange returns buffered snapshots for "live", "1h", "12h", or "24h".
func (c *Collector) HistoryRange(rangeKey string) []Snapshot {
	switch strings.ToLower(strings.TrimSpace(rangeKey)) {
	case "", "live":
		return c.History()
	case "1h":
		return c.minuteHistoryWindow(60, 1)
	case "12h":
		return c.minuteHistoryWindow(12*60, 5)
	case "24h":
		return c.minuteHistoryWindow(24*60, 10)
	default:
		return c.History()
	}
}

func (c *Collector) minuteHistoryWindow(maxMinutes, groupSize int) []Snapshot {
	c.mu.RLock()
	total := c.minutePos
	if c.minuteFull {
		total = len(c.minuteRing)
	}
	hasCur := c.curBucket.count > 0
	all := make([]Snapshot, 0, total+1)
	if !c.minuteFull {
		all = append(all, c.minuteRing[:c.minutePos]...)
	} else {
		all = append(all, c.minuteRing[c.minutePos:]...)
		all = append(all, c.minuteRing[:c.minutePos]...)
	}
	if hasCur {
		all = append(all, c.curBucket.toSnapshot())
	}
	c.mu.RUnlock()

	if len(all) > maxMinutes {
		all = all[len(all)-maxMinutes:]
	}
	if groupSize <= 1 || len(all) <= 144 {
		return all
	}
	return downsampleSnapshots(all, groupSize)
}

func downsampleSnapshots(src []Snapshot, groupSize int) []Snapshot {
	out := make([]Snapshot, 0, (len(src)+groupSize-1)/groupSize)
	for i := 0; i < len(src); i += groupSize {
		end := i + groupSize
		if end > len(src) {
			end = len(src)
		}
		var b minuteBucket
		var maxCPU, maxRx, maxTx float64
		for _, s := range src[i:end] {
			b.add(s)
			if s.CPUPercent > maxCPU {
				maxCPU = s.CPUPercent
			}
			if s.NetRxBytesSec > maxRx {
				maxRx = s.NetRxBytesSec
			}
			if s.NetTxBytesSec > maxTx {
				maxTx = s.NetTxBytesSec
			}
		}
		agg := b.toSnapshot()
		agg.CPUPercent = round1(maxCPU)
		agg.NetRxBytesSec = round1(maxRx)
		agg.NetTxBytesSec = round1(maxTx)
		out = append(out, agg)
	}
	return out
}

// RecordSnapshot appends a snapshot directly (used by CollectOnce and unit tests).
func (c *Collector) RecordSnapshot(snap Snapshot) {
	c.mu.Lock()
	c.recordSnapshotLocked(snap)
	c.mu.Unlock()
}

func (c *Collector) recordSnapshotLocked(snap Snapshot) {
	c.latest = snap
	c.hasLatest = true
	c.ring[c.ringPos] = snap
	c.ringPos++
	if c.ringPos >= len(c.ring) {
		c.ringPos = 0
		c.ringFull = true
	}

	mKey := snap.Timestamp / 60000
	if c.curBucket.count > 0 && c.curBucket.minuteKey != mKey {
		c.minuteRing[c.minutePos] = c.curBucket.toSnapshot()
		c.minutePos++
		if c.minutePos >= len(c.minuteRing) {
			c.minutePos = 0
			c.minuteFull = true
		}
		c.curBucket = minuteBucket{minuteKey: mKey}
	} else if c.curBucket.count == 0 {
		c.curBucket.minuteKey = mKey
	}
	c.curBucket.add(snap)

	for ch := range c.subscribers {
		select {
		case ch <- snap:
		default:
		}
	}
}

// Subscribe registers a listener channel for live snapshots.
// Slow subscribers have missed ticks dropped so collection never blocks.
func (c *Collector) Subscribe() (<-chan Snapshot, func()) {
	ch := make(chan Snapshot, 4)
	c.mu.Lock()
	c.subscribers[ch] = struct{}{}
	c.mu.Unlock()

	unsub := func() {
		c.mu.Lock()
		if _, ok := c.subscribers[ch]; ok {
			delete(c.subscribers, ch)
			close(ch)
		}
		c.mu.Unlock()
	}
	return ch, unsub
}

func (c *Collector) sampleAndPublish() Snapshot {
	now := time.Now()
	snap := Snapshot{
		Timestamp: now.UnixMilli(),
		Hostname:  c.hostname,
		CPUCores:  runtime.NumCPU(),
	}

	if cpu, cores, err := c.readCPU(); err == nil {
		if cores > 0 {
			snap.CPUCores = cores
		}
		if c.prevCPU.valid && cpu.total > c.prevCPU.total {
			totalDelta := float64(cpu.total - c.prevCPU.total)
			idleDelta := float64(cpu.idle - c.prevCPU.idle)
			used := (1.0 - idleDelta/totalDelta) * 100.0
			snap.CPUPercent = round1(clampPercent(used))
		}
		c.prevCPU = cpu
	}

	if l1, l5, l15, err := c.readLoadAvg(); err == nil {
		snap.Load1 = l1
		snap.Load5 = l5
		snap.Load15 = l15
	}

	if mem, err := c.readMemInfo(); err == nil {
		snap.MemTotal = mem.total
		snap.MemAvailable = mem.available
		if mem.total >= mem.available {
			snap.MemUsed = mem.total - mem.available
		}
		if mem.total > 0 {
			snap.MemPercent = round1(float64(snap.MemUsed) / float64(mem.total) * 100.0)
		}
		snap.SwapTotal = mem.swapTotal
		if mem.swapTotal >= mem.swapFree {
			snap.SwapUsed = mem.swapTotal - mem.swapFree
		}
	}

	if disk, err := c.readDisk(); err == nil {
		snap.DiskTotal = disk.total
		snap.DiskUsed = disk.used
		snap.DiskFree = disk.free
		if disk.total > 0 {
			snap.DiskPercent = round1(float64(disk.used) / float64(disk.total) * 100.0)
		}
	}

	if rx, tx, err := c.readNetDev(); err == nil {
		snap.NetRxTotal = rx
		snap.NetTxTotal = tx
		if c.prevNet.valid {
			dt := now.Sub(c.prevNet.at).Seconds()
			if dt > 0 {
				if rx >= c.prevNet.rx {
					snap.NetRxBytesSec = round1(float64(rx-c.prevNet.rx) / dt)
				}
				if tx >= c.prevNet.tx {
					snap.NetTxBytesSec = round1(float64(tx-c.prevNet.tx) / dt)
				}
			}
		}
		c.prevNet = netSample{rx: rx, tx: tx, at: now, valid: true}
	}

	if uptime, err := c.readUptime(); err == nil {
		snap.UptimeSec = uptime
	}

	c.mu.Lock()
	c.recordSnapshotLocked(snap)
	c.mu.Unlock()

	return snap
}

func (c *Collector) readCPU() (cpuSample, int, error) {
	f, err := os.Open(filepath.Join(c.hostProc, "stat"))
	if err != nil {
		return cpuSample{}, 0, err
	}
	defer f.Close()

	var sample cpuSample
	cores := 0
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "cpu ") {
			fields := strings.Fields(line)
			if len(fields) < 5 {
				return cpuSample{}, 0, fmt.Errorf("unexpected /proc/stat cpu line")
			}
			var total, idle uint64
			for i := 1; i < len(fields); i++ {
				v, err := strconv.ParseUint(fields[i], 10, 64)
				if err != nil {
					continue
				}
				total += v
				// field 4 is idle, field 5 is iowait
				if i == 4 || i == 5 {
					idle += v
				}
			}
			sample = cpuSample{total: total, idle: idle, valid: true}
		} else if strings.HasPrefix(line, "cpu") && len(line) > 3 && line[3] >= '0' && line[3] <= '9' {
			cores++
		}
	}
	if !sample.valid {
		return cpuSample{}, 0, fmt.Errorf("missing aggregate cpu line in /proc/stat")
	}
	return sample, cores, scanner.Err()
}

type memStats struct {
	total     uint64
	available uint64
	swapTotal uint64
	swapFree  uint64
}

func (c *Collector) readMemInfo() (memStats, error) {
	f, err := os.Open(filepath.Join(c.hostProc, "meminfo"))
	if err != nil {
		return memStats{}, err
	}
	defer f.Close()

	var stats memStats
	var memFree, buffers, cached uint64
	hasAvailable := false

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		valKB, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		valBytes := valKB * 1024
		switch fields[0] {
		case "MemTotal:":
			stats.total = valBytes
		case "MemAvailable:":
			stats.available = valBytes
			hasAvailable = true
		case "MemFree:":
			memFree = valBytes
		case "Buffers:":
			buffers = valBytes
		case "Cached:":
			cached = valBytes
		case "SwapTotal:":
			stats.swapTotal = valBytes
		case "SwapFree:":
			stats.swapFree = valBytes
		}
	}
	if !hasAvailable {
		stats.available = memFree + buffers + cached
	}
	return stats, scanner.Err()
}

func (c *Collector) readLoadAvg() (float64, float64, float64, error) {
	data, err := os.ReadFile(filepath.Join(c.hostProc, "loadavg"))
	if err != nil {
		return 0, 0, 0, err
	}
	fields := strings.Fields(string(data))
	if len(fields) < 3 {
		return 0, 0, 0, fmt.Errorf("unexpected /proc/loadavg format")
	}
	l1, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0, 0, 0, err
	}
	l5, err := strconv.ParseFloat(fields[1], 64)
	if err != nil {
		return 0, 0, 0, err
	}
	l15, err := strconv.ParseFloat(fields[2], 64)
	if err != nil {
		return 0, 0, 0, err
	}
	return l1, l5, l15, nil
}

func (c *Collector) readUptime() (uint64, error) {
	data, err := os.ReadFile(filepath.Join(c.hostProc, "uptime"))
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(string(data))
	if len(fields) < 1 {
		return 0, fmt.Errorf("unexpected /proc/uptime format")
	}
	sec, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0, err
	}
	if sec < 0 {
		return 0, nil
	}
	return uint64(sec), nil
}

type diskStats struct {
	total uint64
	used  uint64
	free  uint64
}

func (c *Collector) readDisk() (diskStats, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(c.hostRoot, &st); err != nil {
		return diskStats{}, err
	}
	bsize := uint64(st.Bsize)
	total := st.Blocks * bsize
	free := st.Bavail * bsize
	used := uint64(0)
	if total >= st.Bfree*bsize {
		used = total - st.Bfree*bsize
	}
	return diskStats{total: total, used: used, free: free}, nil
}

func (c *Collector) readNetDev() (uint64, uint64, error) {
	// Prefer PID 1's net/dev so a containerized collector with HOST_PROC=/host/proc
	// reads the host network namespace rather than its own container namespace.
	path := filepath.Join(c.hostProc, "1", "net", "dev")
	f, err := os.Open(path)
	if err != nil {
		f, err = os.Open(filepath.Join(c.hostProc, "net", "dev"))
		if err != nil {
			return 0, 0, err
		}
	}
	defer f.Close()

	var physRx, physTx uint64
	var allRx, allTx uint64
	hasPhys := false

	scanner := bufio.NewScanner(f)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		if lineNo <= 2 {
			continue // header lines
		}
		line := strings.TrimSpace(scanner.Text())
		iface, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		iface = strings.TrimSpace(iface)
		if iface == "lo" || iface == "" {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) < 9 {
			continue
		}
		rx, err1 := strconv.ParseUint(fields[0], 10, 64)
		tx, err2 := strconv.ParseUint(fields[8], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		allRx += rx
		allTx += tx
		if !isVirtualDockerIface(iface) {
			hasPhys = true
			physRx += rx
			physTx += tx
		}
	}
	if hasPhys {
		return physRx, physTx, scanner.Err()
	}
	return allRx, allTx, scanner.Err()
}

func isVirtualDockerIface(name string) bool {
	return strings.HasPrefix(name, "veth") ||
		strings.HasPrefix(name, "br-") ||
		strings.HasPrefix(name, "docker")
}

func readHostname(hostRoot string) string {
	if hostRoot != "" {
		if raw, err := os.ReadFile(filepath.Join(hostRoot, "etc", "hostname")); err == nil {
			if name := strings.TrimSpace(string(raw)); name != "" {
				return name
			}
		}
	}
	hostname, _ := os.Hostname()
	return hostname
}

func clampPercent(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}
