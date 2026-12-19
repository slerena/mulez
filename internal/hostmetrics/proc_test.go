package hostmetrics

import (
	"strings"
	"testing"
)

func TestParseProcStat(t *testing.T) {
	total, idle, ok := parseProcStat(strings.NewReader("cpu  100 20 30 400 50 0 0 0 0 0\ncpu0 1 2 3 4 5 6 7 8 9 10\n"))
	if !ok {
		t.Fatal("expected cpu line to parse")
	}
	if total != 600 {
		t.Fatalf("total = %d, want 600", total)
	}
	if idle != 450 {
		t.Fatalf("idle = %d, want 450", idle)
	}
}

func TestParseMemInfo(t *testing.T) {
	total, avail, ok := parseMemInfo(strings.NewReader("MemTotal: 1000 kB\nMemAvailable: 400 kB\n"))
	if !ok || total != 1000*1024 || avail != 400*1024 {
		t.Fatalf("got total=%d avail=%d ok=%v", total, avail, ok)
	}
	// Fallback to free+buffers+cached when MemAvailable is absent.
	total, avail, ok = parseMemInfo(strings.NewReader("MemTotal: 1000 kB\nMemFree: 100 kB\nBuffers: 50 kB\nCached: 250 kB\n"))
	if !ok || total != 1000*1024 || avail != 400*1024 {
		t.Fatalf("fallback got total=%d avail=%d ok=%v", total, avail, ok)
	}
}

func TestParseDiskStatsWholeDisksOnly(t *testing.T) {
	input := strings.Join([]string{
		"259 0 nvme0n1 1 0 100 0 2 0 200 0 0 0 0 0 0 0 0 0 0",
		"259 1 nvme0n1p1 1 0 10 0 2 0 20 0 0 0 0 0 0 0 0 0 0",
		"8 0 sda 1 0 5 0 2 0 6 0 0 0 0 0 0 0 0 0 0",
		"8 1 sda1 1 0 500 0 2 0 600 0 0 0 0 0 0 0 0 0 0",
	}, "\n")
	read, write, ok := parseDiskStats(strings.NewReader(input))
	if !ok {
		t.Fatal("expected disk stats")
	}
	// nvme0n1: 100 sectors read + 200 written; sda: 5 read + 6 written.
	if read != (100+5)*512 {
		t.Fatalf("read = %d, want %d", read, (100+5)*512)
	}
	if write != (200+6)*512 {
		t.Fatalf("write = %d, want %d", write, (200+6)*512)
	}
}
