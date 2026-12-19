package hostmetrics

import (
	"bufio"
	"io"
	"strconv"
	"strings"
)

func parseProcStat(r io.Reader) (total, idle uint64, ok bool) {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			return 0, 0, false
		}
		values := make([]uint64, 0, len(fields)-1)
		for _, field := range fields[1:] {
			v, err := strconv.ParseUint(field, 10, 64)
			if err != nil {
				return 0, 0, false
			}
			values = append(values, v)
		}
		// Fields 8 and 9 (guest/guest_nice) are already included in user/nice.
		limit := len(values)
		if limit > 8 {
			limit = 8
		}
		for _, v := range values[:limit] {
			total += v
		}
		idle = values[3]
		if limit > 4 {
			idle += values[4]
		}
		return total, idle, total > 0
	}
	return 0, 0, false
}

func parseLoadAvg(value string) (l1, l5, l15 float64, ok bool) {
	fields := strings.Fields(strings.TrimSpace(value))
	if len(fields) < 3 {
		return 0, 0, 0, false
	}
	a, err1 := strconv.ParseFloat(fields[0], 64)
	b, err2 := strconv.ParseFloat(fields[1], 64)
	c, err3 := strconv.ParseFloat(fields[2], 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return 0, 0, 0, false
	}
	return a, b, c, true
}

func parseMemInfo(r io.Reader) (total, available uint64, ok bool) {
	var free, buffers, cached uint64
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		key := strings.TrimSuffix(fields[0], ":")
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch key {
		case "MemTotal":
			total = value * 1024
		case "MemAvailable":
			available = value * 1024
		case "MemFree":
			free = value * 1024
		case "Buffers":
			buffers = value * 1024
		case "Cached":
			cached = value * 1024
		}
	}
	if total == 0 {
		return 0, 0, false
	}
	if available == 0 {
		available = free + buffers + cached
	}
	if available > total {
		available = total
	}
	return total, available, true
}

func isWholeDisk(name string) bool {
	if name == "" {
		return false
	}
	if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") || strings.HasPrefix(name, "zram") ||
		strings.HasPrefix(name, "dm-") || strings.HasPrefix(name, "md") || strings.HasPrefix(name, "sr") {
		return false
	}
	for _, prefix := range []string{"sd", "vd", "xvd", "hd"} {
		if strings.HasPrefix(name, prefix) {
			rest := name[len(prefix):]
			if rest == "" {
				return false
			}
			for _, r := range rest {
				if r < 'a' || r > 'z' {
					return false
				}
			}
			return true
		}
	}
	if strings.HasPrefix(name, "nvme") || strings.HasPrefix(name, "mmcblk") {
		return !strings.Contains(name, "p")
	}
	return false
}

func parseDiskStats(r io.Reader) (readBytes, writeBytes uint64, ok bool) {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 10 {
			continue
		}
		name := fields[2]
		if !isWholeDisk(name) {
			continue
		}
		// /proc/diskstats: fields 5 and 9 are sectors read/written (512 B).
		sectorsRead, err1 := strconv.ParseUint(fields[5], 10, 64)
		sectorsWritten, err2 := strconv.ParseUint(fields[9], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		readBytes += sectorsRead * 512
		writeBytes += sectorsWritten * 512
		ok = true
	}
	return readBytes, writeBytes, ok
}
