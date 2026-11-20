package auth

import (
	"crypto/rand"
	"encoding/base64"
	"sync"
	"time"
)

// Session is a logged-in browser session.
type Session struct {
	Username  string
	Role      string
	Remote    string
	ExpiresAt time.Time
}

// Manager keeps sessions in memory. A daemon restart invalidates every
// session, which is the safe default for a public endpoint.
type Manager struct {
	mu       sync.Mutex
	ttl      time.Duration
	sessions map[string]Session
}

func NewManager(ttl time.Duration) *Manager {
	if ttl <= 0 {
		ttl = 12 * time.Hour
	}
	return &Manager{ttl: ttl, sessions: make(map[string]Session)}
}

func (m *Manager) TTL() time.Duration { return m.ttl }

// Create issues a new random session token.
func (m *Manager) Create(username, role, remote string) (token string, expires time.Time) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("auth: cannot generate session token: " + err.Error())
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	expires = time.Now().Add(m.ttl)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cleanupLocked(time.Now())
	m.sessions[token] = Session{Username: username, Role: role, Remote: remote, ExpiresAt: expires}
	return token, expires
}

// Get returns a valid session, deleting it if expired.
func (m *Manager) Get(token string) (Session, bool) {
	if token == "" {
		return Session{}, false
	}
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[token]
	if !ok {
		return Session{}, false
	}
	if !s.ExpiresAt.After(now) {
		delete(m.sessions, token)
		return Session{}, false
	}
	return s, true
}

func (m *Manager) Delete(token string) {
	m.mu.Lock()
	delete(m.sessions, token)
	m.mu.Unlock()
}

func (m *Manager) DeleteAll() {
	m.mu.Lock()
	m.sessions = make(map[string]Session)
	m.mu.Unlock()
}

// DeleteByUsername invalidates every session belonging to one account.
func (m *Manager) DeleteByUsername(username string) {
	m.mu.Lock()
	for token, s := range m.sessions {
		if s.Username == username {
			delete(m.sessions, token)
		}
	}
	m.mu.Unlock()
}

func (m *Manager) cleanupLocked(now time.Time) {
	for token, s := range m.sessions {
		if !s.ExpiresAt.After(now) {
			delete(m.sessions, token)
		}
	}
}
