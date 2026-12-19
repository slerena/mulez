//go:build linux

package hostmetrics

import (
	"os"
	"strings"
	"syscall"
	"time"
)

func readPlatform(root string) (rawSample, error) {
	sample := rawSample{Time: time.Now()}
	if f, err := os.Open("/proc/stat"); err == nil {
		sample.CPUTotal, sample.CPUIdle, sample.CPUOK = parseProcStat(f)
		_ = f.Close()
	}
	if data, err := os.ReadFile("/proc/loadavg"); err == nil {
		sample.Load1, sample.Load5, sample.Load15, _ = parseLoadAvg(string(data))
	}
	if f, err := os.Open("/proc/meminfo"); err == nil {
		sample.MemTotal, sample.MemAvail, sample.MemOK = parseMemInfo(f)
		_ = f.Close()
	}
	if f, err := os.Open("/proc/diskstats"); err == nil {
		sample.IOReadBytes, sample.IOWriteBytes, sample.IOOK = parseDiskStats(f)
		_ = f.Close()
	}
	if total, free, ok := diskUsage(root); ok {
		sample.DiskTotal, sample.DiskFree, sample.DiskOK = total, free, true
	}
	return sample, nil
}

func diskUsage(root string) (total, free uint64, ok bool) {
	paths := []string{root, "/"}
	for _, path := range paths {
		if strings.TrimSpace(path) == "" {
			continue
		}
		var st syscall.Statfs_t
		if err := syscall.Statfs(path, &st); err != nil {
			continue
		}
		bsize := uint64(st.Bsize)
		if bsize == 0 {
			bsize = 1
		}
		total = st.Blocks * bsize
		free = st.Bavail * bsize
		if total > 0 {
			return total, free, true
		}
	}
	return 0, 0, false
}
