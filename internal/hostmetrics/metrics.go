// Package hostmetrics samples host CPU, load, disk I/O, disk usage and RAM
// every few seconds and keeps a rolling window (one hour by default).
package hostmetrics

import (
	"context"
	"log/slog"
	"os"
	"runtime"
	"sync"
	"time"
)

const defaultInterval = 5 * time.Second

// Sample is one point in the server metrics history.
type Sample struct {
	Time           time.Time `json:"time"`
	CPU            float64   `json:"cpu"`
	Load1          float64   `json:"load1"`
	Load5          float64   `json:"load5"`
	Load15         float64   `json:"load15"`
	IOReadMBps     float64   `json:"io_read_mb_s"`
	IOWriteMBps    float64   `json:"io_write_mb_s"`
	DiskUsedPct    float64   `json:"disk_used_pct"`
	DiskFreeBytes  uint64    `json:"disk_free_bytes"`
	DiskTotalBytes uint64    `json:"disk_total_bytes"`
	RAMUsedPct     float64   `json:"ram_used_pct"`
	RAMUsedBytes   uint64    `json:"ram_used_bytes"`
	RAMTotalBytes  uint64    `json:"ram_total_bytes"`
}

// Snapshot is returned by the metrics API.
type Snapshot struct {
	Hostname      string    `json:"hostname"`
	CPUCount      int       `json:"cpu_count"`
	IntervalMS    int64     `json:"interval_ms"`
	WindowSeconds int       `json:"window_seconds"`
	UpdatedAt     time.Time `json:"updated_at"`
	Current       Sample    `json:"current"`
	History       []Sample  `json:"history"`
}

type rawSample struct {
	Time         time.Time
	CPUOK        bool
	CPUTotal     uint64
	CPUIdle      uint64
	Load1        float64
	Load5        float64
	Load15       float64
	MemOK        bool
	MemTotal     uint64
	MemAvail     uint64
	DiskOK       bool
	DiskTotal    uint64
	DiskFree     uint64
	IOOK         bool
	IOReadBytes  uint64
	IOWriteBytes uint64
}

// Service owns the sampler goroutine and the history ring.
type Service struct {
	root     string
	interval time.Duration
	window   time.Duration
	log      *slog.Logger
	read     func(root string) (rawSample, error)
	hostname string
	cpuCount int

	mu        sync.RWMutex
	history   []Sample
	current   Sample
	updatedAt time.Time

	startOnce sync.Once
	cancel    context.CancelFunc
	wg        sync.WaitGroup
}

// New creates a host metrics service. Start must be called to collect samples.
func New(root string, interval, window time.Duration, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	if interval <= 0 {
		interval = defaultInterval
	}
	if window <= 0 {
		window = time.Hour
	}
	host, _ := os.Hostname()
	return &Service{
		root: root, interval: interval, window: window, log: log,
		read: readPlatform, hostname: host, cpuCount: runtime.NumCPU(),
		history: make([]Sample, 0, int(window/interval)+8),
	}
}

// Start begins sampling. It is safe to call more than once.
func (s *Service) Start(ctx context.Context) {
	if s == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.startOnce.Do(func() {
		runCtx, cancel := context.WithCancel(ctx)
		s.cancel = cancel
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.run(runCtx)
		}()
	})
}

// Close stops the sampler.
func (s *Service) Close() {
	if s == nil {
		return
	}
	if s.cancel != nil {
		s.cancel()
	}
	s.wg.Wait()
}

// Snapshot returns a copy of the current sample and history.
func (s *Service) Snapshot() Snapshot {
	if s == nil {
		return Snapshot{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	history := make([]Sample, len(s.history))
	copy(history, s.history)
	return Snapshot{
		Hostname: s.hostname, CPUCount: s.cpuCount,
		IntervalMS: s.interval.Milliseconds(), WindowSeconds: int(s.window.Seconds()),
		UpdatedAt: s.updatedAt, Current: s.current, History: history,
	}
}

func (s *Service) run(ctx context.Context) {
	prev, prevOK := s.readSample()
	if prevOK {
		prev.Time = time.Now()
	}
	first := time.NewTimer(500 * time.Millisecond)
	ticker := time.NewTicker(s.interval)
	defer first.Stop()
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-first.C:
			cur, ok := s.readSample()
			if !ok {
				continue
			}
			if prevOK {
				s.appendSample(computeSample(prev, cur))
			} else {
				cur.Time = time.Now()
				s.appendSample(zeroRateSample(cur))
			}
			prev, prevOK = cur, true
		case <-ticker.C:
			cur, ok := s.readSample()
			if !ok {
				continue
			}
			if !prevOK {
				cur.Time = time.Now()
				s.appendSample(zeroRateSample(cur))
				prev, prevOK = cur, true
				continue
			}
			s.appendSample(computeSample(prev, cur))
			prev = cur
		}
	}
}

func (s *Service) readSample() (rawSample, bool) {
	if s.read == nil {
		return rawSample{}, false
	}
	raw, err := s.read(s.root)
	if err != nil {
		s.log.Debug("host metrics read failed", "err", err)
		return rawSample{}, false
	}
	if raw.Time.IsZero() {
		raw.Time = time.Now()
	}
	return raw, true
}

func (s *Service) appendSample(sample Sample) {
	s.mu.Lock()
	now := sample.Time
	cutoff := now.Add(-s.window)
	keep := 0
	for keep < len(s.history) && s.history[keep].Time.Before(cutoff) {
		keep++
	}
	if keep > 0 {
		copy(s.history, s.history[keep:])
		s.history = s.history[:len(s.history)-keep]
	}
	s.history = append(s.history, sample)
	maxLen := int(s.window/s.interval) + 8
	if maxLen < 12 {
		maxLen = 12
	}
	if len(s.history) > maxLen {
		s.history = append([]Sample(nil), s.history[len(s.history)-maxLen:]...)
	}
	s.current = sample
	s.updatedAt = now
	s.mu.Unlock()
}

func zeroRateSample(cur rawSample) Sample {
	now := cur.Time
	if now.IsZero() {
		now = time.Now()
	}
	sample := Sample{
		Time: now, Load1: cur.Load1, Load5: cur.Load5, Load15: cur.Load15,
	}
	if cur.MemOK && cur.MemTotal > 0 {
		used := uint64(0)
		if cur.MemAvail < cur.MemTotal {
			used = cur.MemTotal - cur.MemAvail
		}
		sample.RAMTotalBytes = cur.MemTotal
		sample.RAMUsedBytes = used
		sample.RAMUsedPct = float64(used) / float64(cur.MemTotal) * 100
	}
	if cur.DiskOK && cur.DiskTotal > 0 {
		used := uint64(0)
		if cur.DiskFree < cur.DiskTotal {
			used = cur.DiskTotal - cur.DiskFree
		}
		sample.DiskTotalBytes = cur.DiskTotal
		sample.DiskFreeBytes = cur.DiskFree
		sample.DiskUsedPct = float64(used) / float64(cur.DiskTotal) * 100
	}
	return sample
}

func computeSample(prev, cur rawSample) Sample {
	now := cur.Time
	if now.IsZero() {
		now = time.Now()
	}
	sample := zeroRateSample(cur)
	sample.Time = now
	elapsed := cur.Time.Sub(prev.Time).Seconds()
	if elapsed <= 0 {
		elapsed = 1
	}
	if cur.CPUOK && prev.CPUOK && cur.CPUTotal > prev.CPUTotal {
		dt := cur.CPUTotal - prev.CPUTotal
		di := uint64(0)
		if cur.CPUIdle > prev.CPUIdle {
			di = cur.CPUIdle - prev.CPUIdle
		}
		busy := float64(dt)
		if di < dt {
			busy = float64(dt - di)
		} else {
			busy = 0
		}
		sample.CPU = clamp(0, 100, busy/float64(dt)*100)
	}
	if cur.IOOK && prev.IOOK {
		if cur.IOReadBytes >= prev.IOReadBytes {
			sample.IOReadMBps = float64(cur.IOReadBytes-prev.IOReadBytes) / 1048576 / elapsed
		}
		if cur.IOWriteBytes >= prev.IOWriteBytes {
			sample.IOWriteMBps = float64(cur.IOWriteBytes-prev.IOWriteBytes) / 1048576 / elapsed
		}
	}
	return sample
}

func clamp(min, max, value float64) float64 {
	if value < min {
		return min
	}
	if value > max {
		return max
	}
	return value
}
