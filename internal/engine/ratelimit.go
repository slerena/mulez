package engine

import (
	"sync"
	"time"
)

// rateLimiter is a small token bucket shared by all transfers in one
// direction. A zero rate means unlimited.
type rateLimiter struct {
	mu     sync.Mutex
	rate   float64
	tokens float64
	last   time.Time
}

func newRateLimiter(kbps int) *rateLimiter {
	r := &rateLimiter{}
	r.setKBps(kbps)
	return r
}

func (r *rateLimiter) setKBps(kbps int) {
	if kbps < 0 {
		kbps = 0
	}
	rate := float64(kbps) * 1024
	r.mu.Lock()
	r.rate = rate
	r.last = time.Now()
	if rate <= 0 {
		r.tokens = 0
	} else {
		// Allow a one-second burst after a change, but never accumulate a
		// much larger burst while running.
		r.tokens = rate
	}
	r.mu.Unlock()
}

func (r *rateLimiter) wait(n int) {
	if r == nil || n <= 0 {
		return
	}
	for {
		r.mu.Lock()
		rate := r.rate
		if rate <= 0 {
			r.mu.Unlock()
			return
		}
		now := time.Now()
		if elapsed := now.Sub(r.last).Seconds(); elapsed > 0 {
			r.tokens += elapsed * rate
			if r.tokens > rate {
				r.tokens = rate
			}
			r.last = now
		}
		if r.tokens >= float64(n) {
			r.tokens -= float64(n)
			r.mu.Unlock()
			return
		}
		need := float64(n) - r.tokens
		sleep := time.Duration(need / rate * float64(time.Second))
		if sleep < 5*time.Millisecond {
			sleep = 5 * time.Millisecond
		}
		if sleep > 100*time.Millisecond {
			sleep = 100 * time.Millisecond
		}
		r.mu.Unlock()
		time.Sleep(sleep)
	}
}
