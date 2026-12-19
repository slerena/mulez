//go:build !linux

package hostmetrics

import "time"

// readPlatform returns a minimal sample on platforms without /proc. The
// production target is Linux; other platforms simply show no server history
// instead of failing.
func readPlatform(root string) (rawSample, error) {
	return rawSample{Time: time.Now()}, nil
}
