package auth

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Session is a logged-in browser session.
type Session struct {
	Username  string    `json:"username"`
	Role      string    `json:"role"`
	Remote    string    `json:"remote,omitempty"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Manager keeps sessions in memory, optionally persisted to a 0600 JSON file
// so browser cookies survive daemon restarts.
type Manager struct {
	mu       sync.Mutex
	ttl      time.Duration
	sessions map[string]Session
	path     string
}

type persistedSessions struct {
	Version  int                `json:"version"`
	Sessions map[string]Session `json:"sessions"`
}

func NewManager(ttl time.Duration) *Manager {
	if ttl <= 0 {
		ttl = 12 * time.Hour
	}
	return &Manager{ttl: ttl, sessions: make(map[string]Session)}
}

// NewManagerWithStore creates a manager that loads existing sessions from
// path and persists every change atomically with 0600 permissions.
func NewManagerWithStore(ttl time.Duration, path string) (*Manager, error) {
	m := NewManager(ttl)
	m.path = path
	if err := m.loadLocked(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) loadLocked() error {
	data, err := os.ReadFile(m.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var st persistedSessions
	if err := json.Unmarshal(data, &st); err != nil {
		return fmt.Errorf("auth: sessions file %s: %w", m.path, err)
	}
	now := time.Now()
	for token, sess := range st.Sessions {
		if token == "" || !sess.ExpiresAt.After(now) {
			continue
		}
		m.sessions[token] = sess
	}
	return nil
}

func (m *Manager) saveLocked() error {
	if m.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(persistedSessions{Version: 1, Sessions: m.sessions}, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(m.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".sessions-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, m.path)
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
	_ = m.saveLocked()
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
		_ = m.saveLocked()
		return Session{}, false
	}
	return s, true
}

func (m *Manager) Delete(token string) {
	m.mu.Lock()
	if _, ok := m.sessions[token]; ok {
		delete(m.sessions, token)
		_ = m.saveLocked()
	}
	m.mu.Unlock()
}

func (m *Manager) DeleteAll() {
	m.mu.Lock()
	m.sessions = make(map[string]Session)
	_ = m.saveLocked()
	m.mu.Unlock()
}

// DeleteByUsername invalidates every session belonging to one account.
func (m *Manager) DeleteByUsername(username string) {
	m.mu.Lock()
	changed := false
	for token, s := range m.sessions {
		if s.Username == username {
			delete(m.sessions, token)
			changed = true
		}
	}
	if changed {
		_ = m.saveLocked()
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
