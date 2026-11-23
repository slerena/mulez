//go:build windows

package fileman

// diskUsage is not implemented on Windows; the UI simply hides the values.
func diskUsage(string) DiskUsage {
	return DiskUsage{}
}
