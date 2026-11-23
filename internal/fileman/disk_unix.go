//go:build !windows

package fileman

import "syscall"

// diskUsage returns the free and total space of the filesystem that holds root.
func diskUsage(root string) DiskUsage {
	var st syscall.Statfs_t
	if err := syscall.Statfs(root, &st); err != nil {
		return DiskUsage{}
	}
	total := uint64(st.Blocks) * uint64(st.Bsize)
	free := uint64(st.Bfree) * uint64(st.Bsize)
	available := uint64(st.Bavail) * uint64(st.Bsize)
	used := total - free
	percent := 0.0
	if total > 0 {
		percent = float64(used) / float64(total) * 100
	}
	return DiskUsage{
		Total: int64(total), Free: int64(free), Available: int64(available),
		Used: int64(used), UsedPercent: percent,
	}
}
