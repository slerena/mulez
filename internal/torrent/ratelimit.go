package torrent

import (
	bt "github.com/anacrolix/torrent"
	"golang.org/x/time/rate"
)

func limiterBurst(kbps int) int {
	burst := kbps * 1024
	if burst < 256<<10 {
		burst = 256 << 10
	}
	return burst
}

func newRateLimiter(kbps int) *rate.Limiter {
	if kbps <= 0 {
		return rate.NewLimiter(rate.Inf, 256<<10)
	}
	return rate.NewLimiter(rate.Limit(kbps*1024), limiterBurst(kbps))
}

func updateRateLimiter(l *rate.Limiter, kbps int) {
	if l == nil {
		return
	}
	if kbps <= 0 {
		l.SetLimit(rate.Inf)
		return
	}
	l.SetLimit(rate.Limit(kbps * 1024))
	l.SetBurst(limiterBurst(kbps))
}

func applyRateLimits(cfg *bt.ClientConfig, downKBps, upKBps int) (*rate.Limiter, *rate.Limiter) {
	down := newRateLimiter(downKBps)
	up := newRateLimiter(upKBps)
	cfg.DownloadRateLimiter = down
	cfg.UploadRateLimiter = up
	return down, up
}
