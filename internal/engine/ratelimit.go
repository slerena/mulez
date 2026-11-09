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

// uploadGate limits the number of upload requests served concurrently.
// It is deliberately independent of the number of accepted connections:
// peers may stay connected while waiting for an upload slot.
type uploadGate struct {
	mu     sync.Mutex
	cond   *sync.Cond
	active int
	limit  int
}

func newUploadGate(limit int) *uploadGate {
	if limit < 1 {
		limit = 1
	}
	g := &uploadGate{limit: limit}
	g.cond = sync.NewCond(&g.mu)
	return g
}

func (g *uploadGate) setLimit(limit int) {
	if limit < 1 {
		limit = 1
	}
	g.mu.Lock()
	g.limit = limit
	g.cond.Broadcast()
	g.mu.Unlock()
}

func (g *uploadGate) acquire() {
	g.mu.Lock()
	for g.active >= g.limit {
		g.cond.Wait()
	}
	g.active++
	g.mu.Unlock()
}

func (g *uploadGate) release() {
	g.mu.Lock()
	if g.active > 0 {
		g.active--
	}
	g.cond.Broadcast()
	g.mu.Unlock()
}
