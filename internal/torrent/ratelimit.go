package torrent

import (
	bt "github.com/anacrolix/torrent"
	"golang.org/x/time/rate"
)

func applyRateLimits(cfg *bt.ClientConfig, downKBps, upKBps int) *bt.ClientConfig {
	if downKBps > 0 {
		burst := downKBps * 1024
		if burst < 256<<10 {
			burst = 256 << 10
		}
		cfg.DownloadRateLimiter = rate.NewLimiter(rate.Limit(downKBps*1024), burst)
	}
	if upKBps > 0 {
		burst := upKBps * 1024
		if burst < 256<<10 {
			burst = 256 << 10
		}
		cfg.UploadRateLimiter = rate.NewLimiter(rate.Limit(upKBps*1024), burst)
	}
	return cfg
}
