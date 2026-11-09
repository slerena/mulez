package auth

import (
	"sync"
	"time"
)

// Limiter throttles failed logins per key (IP + username).
type Limiter struct {
	mu       sync.Mutex
	attempts map[string]*attempt
	max      int
	window   time.Duration
	lockFor  time.Duration
}

type attempt struct {
	count       int
	windowStart time.Time
	lockedUntil time.Time
}

func NewLimiter(max int, window, lockFor time.Duration) *Limiter {
	if max <= 0 {
		max = 5
	}
	if window <= 0 {
		window = 10 * time.Minute
	}
	if lockFor <= 0 {
		lockFor = 5 * time.Minute
	}
	return &Limiter{
		attempts: make(map[string]*attempt),
		max:      max,
		window:   window,
		lockFor:  lockFor,
	}
}

// Allow reports whether a login attempt may proceed. If false, wait is the
// remaining lock time.
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.attempts[key]
	if a == nil {
		return true, 0
	}
	if a.lockedUntil.After(now) {
		return false, a.lockedUntil.Sub(now)
	}
	if now.Sub(a.windowStart) > l.window {
		delete(l.attempts, key)
		return true, 0
	}
	return true, 0
}

// Fail records a failed attempt and locks the key after max failures.
func (l *Limiter) Fail(key string) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.attempts[key]
	if a == nil || now.Sub(a.windowStart) > l.window {
		a = &attempt{windowStart: now}
		l.attempts[key] = a
	}
	a.count++
	if a.count >= l.max {
		a.lockedUntil = now.Add(l.lockFor)
	}
}

// Success clears the failure counter.
func (l *Limiter) Success(key string) {
	l.mu.Lock()
	delete(l.attempts, key)
	l.mu.Unlock()
}

// Cleanup removes stale entries.
func (l *Limiter) Cleanup() {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, a := range l.attempts {
		if a.lockedUntil.IsZero() && now.Sub(a.windowStart) > l.window {
			delete(l.attempts, key)
		}
		if !a.lockedUntil.IsZero() && a.lockedUntil.Before(now) && now.Sub(a.windowStart) > l.window {
			delete(l.attempts, key)
		}
	}
}
