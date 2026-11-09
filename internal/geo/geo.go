// Package geo resolves the country of an eD2k server IP.
//
// Lookups run in the background and are cached, so the UI never waits for the
// external service. Private and loopback addresses are never looked up.
package geo

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type entry struct {
	code    string
	expires time.Time
}

// Resolver is a small, non-blocking country-code cache.
type Resolver struct {
	mu       sync.Mutex
	cache    map[string]entry
	inflight map[string]bool
	client   *http.Client
	baseURL  string
	now      func() time.Time
}

func New() *Resolver {
	return &Resolver{
		cache:    make(map[string]entry),
		inflight: make(map[string]bool),
		client:   &http.Client{Timeout: 4 * time.Second},
		baseURL:  "https://api.country.is/",
		now:      time.Now,
	}
}

// Country returns a two-letter country code from the cache. On a miss it
// starts a background lookup and returns "". Callers can simply refresh later.
func (r *Resolver) Country(ip string) string {
	ip = strings.Trim(strings.TrimSpace(ip), "[]")
	if parsed := net.ParseIP(ip); parsed == nil || parsed.IsLoopback() || parsed.IsPrivate() || parsed.IsUnspecified() {
		return ""
	}
	now := r.now()
	r.mu.Lock()
	if e, ok := r.cache[ip]; ok && now.Before(e.expires) {
		code := e.code
		r.mu.Unlock()
		return code
	}
	if !r.inflight[ip] {
		r.inflight[ip] = true
		go r.fetch(ip)
	}
	r.mu.Unlock()
	return ""
}

func (r *Resolver) fetch(ip string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	code := ""
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.baseURL+url.PathEscape(ip), nil)
	if err == nil {
		req.Header.Set("User-Agent", "MuleZ/1.0")
		if resp, err := r.client.Do(req); err == nil {
			var body struct {
				Country string `json:"country"`
			}
			if resp.Body != nil {
				_ = json.NewDecoder(resp.Body).Decode(&body)
				_ = resp.Body.Close()
			}
			if len(body.Country) == 2 {
				code = strings.ToUpper(body.Country)
			}
		}
	}
	r.mu.Lock()
	r.inflight[ip] = false
	r.cache[ip] = entry{code: code, expires: r.now().Add(24 * time.Hour)}
	r.mu.Unlock()
}
