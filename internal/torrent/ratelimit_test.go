package torrent

import (
	"testing"

	"golang.org/x/time/rate"
)

func TestSetRateLimitsUpdatesLimiters(t *testing.T) {
	m := &Manager{
		downLimiter: rate.NewLimiter(rate.Inf, 256<<10),
		upLimiter:   rate.NewLimiter(rate.Inf, 256<<10),
	}
	m.SetRateLimits(1000, 200)
	if got := m.downLimiter.Limit(); got != rate.Limit(1000*1024) {
		t.Fatalf("down limit = %v", got)
	}
	if got := m.upLimiter.Limit(); got != rate.Limit(200*1024) {
		t.Fatalf("up limit = %v", got)
	}
	m.SetRateLimits(0, 0)
	if m.downLimiter.Limit() != rate.Inf || m.upLimiter.Limit() != rate.Inf {
		t.Fatalf("limits not cleared: %v %v", m.downLimiter.Limit(), m.upLimiter.Limit())
	}
}
