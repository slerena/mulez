package engine

import (
	"sync"
	"time"
)

// rateLimiter is a shared pacing scheduler for all transfers in one
// direction. A zero rate means unlimited. Requests reserve time slots in a
// single timeline so concurrent connections cannot each consume the full
// configured rate.
type rateLimiter struct {
	mu   sync.Mutex
	rate float64
	next time.Time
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
	now := time.Now()
	r.mu.Lock()
	r.rate = float64(kbps) * 1024
	if r.next.Before(now) {
		r.next = now
	}
	r.mu.Unlock()
}

func (r *rateLimiter) wait(n int) {
	if r == nil || n <= 0 {
		return
	}
	r.mu.Lock()
	rate := r.rate
	if rate <= 0 {
		r.mu.Unlock()
		return
	}
	now := time.Now()
	if r.next.Before(now) {
		r.next = now
	}
	r.next = r.next.Add(time.Duration(float64(n) / rate * float64(time.Second)))
	sendAt := r.next
	r.mu.Unlock()
	if wait := time.Until(sendAt); wait > 0 {
		time.Sleep(wait)
	}
}
