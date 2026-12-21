// Package store persists the daemon state as an atomically replaced JSON file.
package store

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const CurrentVersion = 1

// State is everything MuleZ keeps across restarts.
type State struct {
	Version       int               `json:"version"`
	UserHash      string            `json:"user_hash"`
	Updated       time.Time         `json:"updated"`
	Downloads     []DownloadState   `json:"downloads"`
	Servers       []ServerState     `json:"servers"`
	KadID         string            `json:"kad_id,omitempty"`
	KadUDPSecret  uint32            `json:"kad_udp_secret,omitempty"`
	KadContacts   []KadContactState `json:"kad_contacts,omitempty"`
	Credits       []CreditState     `json:"credits,omitempty"`
	ShareUploaded map[string]uint64 `json:"share_uploaded,omitempty"`
}

// CreditState is one persisted peer credit record (Secure User Identification).
type CreditState struct {
	User       string    `json:"user"`
	Uploaded   uint64    `json:"uploaded,omitempty"`
	Downloaded uint64    `json:"downloaded,omitempty"`
	PublicKey  string    `json:"public_key,omitempty"`
	LastSeen   time.Time `json:"last_seen,omitempty"`
	Friend     bool      `json:"friend,omitempty"`
}

// KadContactState is a persisted Kad routing contact.
type KadContactState struct {
	ID       string    `json:"id"`
	IP       string    `json:"ip"`
	UDPPort  uint16    `json:"udp_port"`
	TCPPort  uint16    `json:"tcp_port"`
	Version  uint8     `json:"version"`
	LastSeen time.Time `json:"last_seen,omitempty"`
}

// DownloadState is the durable part of a download.
type DownloadState struct {
	Hash        string    `json:"hash"`
	Network     string    `json:"network,omitempty"`
	Name        string    `json:"name"`
	Size        uint64    `json:"size"`
	Dir         string    `json:"dir"`
	TempDir     string    `json:"temp_dir,omitempty"`
	State       string    `json:"state"`
	Done        uint64    `json:"done"`
	Parts       []bool    `json:"parts"`
	PartHashes  []string  `json:"part_hashes,omitempty"`
	Path        string    `json:"path,omitempty"`
	Sources     []string  `json:"sources,omitempty"`
	SharePaused bool      `json:"share_paused,omitempty"`
	Uploaded    uint64    `json:"uploaded,omitempty"`
	Priority    string    `json:"priority,omitempty"`
	AddedAt     time.Time `json:"added_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// ServerState is a known eD2k server.
type ServerState struct {
	Addr        string    `json:"addr"`
	Name        string    `json:"name,omitempty"`
	Description string    `json:"description,omitempty"`
	Message     string    `json:"message,omitempty"`
	Version     string    `json:"version,omitempty"`
	Users       uint32    `json:"users,omitempty"`
	Files       uint32    `json:"files,omitempty"`
	PingMS      int       `json:"ping_ms,omitempty"`
	CountryCode string    `json:"country_code,omitempty"`
	LastSeen    time.Time `json:"last_seen,omitempty"`
}

// Store serializes State changes and writes them atomically.
type Store struct {
	path  string
	mu    sync.Mutex
	state State
	dirty bool
}

// Open loads path, or returns an empty store if the file does not exist.
func Open(path string) (*Store, error) {
	s := &Store{path: path, state: State{Version: CurrentVersion}}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, err
	}
	if len(data) == 0 {
		return s, nil
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("state file %s: %w", path, err)
	}
	if st.Version == 0 {
		st.Version = CurrentVersion
	}
	s.state = st
	return s, nil
}

// Get returns a copy of the current state.
func (s *Store) Get() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return clone(s.state)
}

// Set replaces the state and marks it dirty.
func (s *Store) Set(st State) {
	if st.Version == 0 {
		st.Version = CurrentVersion
	}
	st.Updated = time.Now()
	s.mu.Lock()
	s.state = clone(st)
	s.dirty = true
	s.mu.Unlock()
}

// MarkDirty schedules a save without changing the state.
func (s *Store) MarkDirty() {
	s.mu.Lock()
	s.dirty = true
	s.mu.Unlock()
}

// Save writes the state atomically. It is a no-op when nothing changed.
func (s *Store) Save() error {
	s.mu.Lock()
	if !s.dirty {
		s.mu.Unlock()
		return nil
	}
	st := clone(s.state)
	s.dirty = false
	s.mu.Unlock()

	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".state-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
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
	return os.Rename(tmpName, s.path)
}

// Run saves periodically until ctx is cancelled. Call Save once more on exit.
func (s *Store) Run(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_ = s.Save()
		}
	}
}

func clone(st State) State {
	out := st
	out.Downloads = append([]DownloadState(nil), st.Downloads...)
	for i := range out.Downloads {
		out.Downloads[i].Parts = append([]bool(nil), st.Downloads[i].Parts...)
		out.Downloads[i].PartHashes = append([]string(nil), st.Downloads[i].PartHashes...)
		out.Downloads[i].Sources = append([]string(nil), st.Downloads[i].Sources...)
	}
	out.Servers = append([]ServerState(nil), st.Servers...)
	return out
}
