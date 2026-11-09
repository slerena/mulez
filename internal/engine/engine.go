// Package engine owns the eD2k daemon state and the connection to a server.
package engine

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/hash"
)

// Config is the daemon configuration needed by the engine.
type Config struct {
	ClientName  string
	ListenAddr  string
	ListenPort  uint16
	UserHash    hash.Hash
	DownloadDir string
	Logger      *slog.Logger
}

// Status is the public snapshot of the server connection.
type Status struct {
	Connected   bool      `json:"connected"`
	ServerAddr  string    `json:"server_addr"`
	ServerName  string    `json:"server_name"`
	ClientID    uint32    `json:"client_id"`
	ClientIDHex string    `json:"client_id_hex"`
	LowID       bool      `json:"low_id"`
	Users       uint32    `json:"users"`
	Files       uint32    `json:"files"`
	Error       string    `json:"error,omitempty"`
	Updated     time.Time `json:"updated"`
}

// SearchResult is one file returned by a server search.
type SearchResult struct {
	Hash     string `json:"hash"`
	Name     string `json:"name"`
	Size     uint64 `json:"size"`
	Type     string `json:"type,omitempty"`
	ClientID uint32 `json:"client_id"`
	Port     uint16 `json:"port"`
}

// Event is sent to API/UI subscribers.
type Event struct {
	Type      string             `json:"type"`
	Status    *Status            `json:"status,omitempty"`
	Results   []SearchResult     `json:"results,omitempty"`
	Downloads []DownloadSnapshot `json:"downloads,omitempty"`
}

// Engine holds the daemon state. It is safe for concurrent use.
type Engine struct {
	cfg Config
	log *slog.Logger

	mu            sync.RWMutex
	status        Status
	results       []SearchResult
	server        *ServerConn
	downloads     map[hash.Hash]*Download
	downloadOrder []hash.Hash
	callbacks     map[uint32]hash.Hash
	listener      net.Listener

	subMu sync.Mutex
	subs  map[int]chan Event
	subID int
}

func New(cfg Config) *Engine {
	if cfg.ClientName == "" {
		cfg.ClientName = "MuleZ"
	}
	if cfg.ListenPort == 0 {
		cfg.ListenPort = 4662
	}
	if cfg.UserHash.IsZero() {
		cfg.UserHash = randomHash()
	}
	if cfg.DownloadDir == "" {
		cfg.DownloadDir = "./downloads"
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Engine{
		cfg:       cfg,
		log:       cfg.Logger,
		subs:      make(map[int]chan Event),
		downloads: make(map[hash.Hash]*Download),
		callbacks: make(map[uint32]hash.Hash),
		status: Status{
			Updated: time.Now(),
		},
	}
}

func randomHash() hash.Hash {
	var h hash.Hash
	if _, err := rand.Read(h[:]); err != nil {
		panic("engine: cannot generate user hash: " + err.Error())
	}
	return h
}

// Config returns the engine configuration.
func (e *Engine) Config() Config { return e.cfg }

// Status returns a copy of the current status.
func (e *Engine) Status() Status {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.status
}

// Results returns a copy of the current search results.
func (e *Engine) Results() []SearchResult {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]SearchResult, len(e.results))
	copy(out, e.results)
	return out
}

// Connect dials an eD2k server and sends the login request.
func (e *Engine) Connect(ctx context.Context, addr string) error {
	e.Disconnect()

	c, err := newServerConn(ctx, e, addr)
	if err != nil {
		e.setError(err)
		return err
	}
	e.mu.Lock()
	e.server = c
	e.status.Connected = true
	e.status.ServerAddr = addr
	e.status.Error = ""
	e.status.Updated = time.Now()
	e.mu.Unlock()
	e.emit(Event{Type: "status", Status: ptr(e.Status())})

	go c.readLoop()
	return nil
}

// Disconnect closes the server connection.
func (e *Engine) Disconnect() {
	e.mu.Lock()
	c := e.server
	e.server = nil
	if e.status.Connected {
		e.status.Connected = false
		e.status.Updated = time.Now()
	}
	e.mu.Unlock()
	if c != nil {
		c.Close()
	}
	e.emit(Event{Type: "status", Status: ptr(e.Status())})
}

// Search sends a keyword search to the connected server.
func (e *Engine) Search(query string) error {
	e.mu.RLock()
	c := e.server
	e.mu.RUnlock()
	if c == nil {
		return errors.New("not connected to a server")
	}
	payload, err := ed2k.BuildSearchRequest(query)
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.results = nil
	e.mu.Unlock()
	e.emit(Event{Type: "results", Results: []SearchResult{}})
	return c.Send(ed2k.OpSearchRequest, payload)
}

// GetSources asks the server for sources of a file.
func (e *Engine) GetSources(h hash.Hash, size uint64) error {
	e.mu.RLock()
	c := e.server
	e.mu.RUnlock()
	if c == nil {
		return errors.New("not connected to a server")
	}
	gs := ed2k.GetSources{Hash: h, Size: size, HasSize: size > 0}
	return c.Send(ed2k.OpGetSources, gs.Marshal())
}

// Subscribe returns a channel of events and a cancel function.
func (e *Engine) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 32)
	e.subMu.Lock()
	id := e.subID
	e.subID++
	e.subs[id] = ch
	e.subMu.Unlock()
	cancel := func() {
		e.subMu.Lock()
		if c, ok := e.subs[id]; ok {
			delete(e.subs, id)
			close(c)
		}
		e.subMu.Unlock()
	}
	return ch, cancel
}

func (e *Engine) emit(ev Event) {
	e.subMu.Lock()
	defer e.subMu.Unlock()
	for _, ch := range e.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (e *Engine) setError(err error) {
	e.mu.Lock()
	e.status.Error = err.Error()
	e.status.Updated = time.Now()
	e.mu.Unlock()
	e.emit(Event{Type: "status", Status: ptr(e.Status())})
}

func (e *Engine) onIDChange(id uint32) {
	e.mu.Lock()
	e.status.ClientID = id
	e.status.ClientIDHex = fmt.Sprintf("0x%08X", id)
	e.status.LowID = ed2k.IsLowID(id)
	e.status.Connected = true
	e.status.Error = ""
	e.status.Updated = time.Now()
	hex := e.status.ClientIDHex
	low := e.status.LowID
	e.mu.Unlock()
	e.log.Info("eD2k client ID assigned", "id", hex, "low_id", low)
	e.emit(Event{Type: "status", Status: ptr(e.Status())})
}

func (e *Engine) onServerIdent(name string) {
	e.mu.Lock()
	if name != "" {
		e.status.ServerName = name
	}
	e.status.Updated = time.Now()
	e.mu.Unlock()
	e.emit(Event{Type: "status", Status: ptr(e.Status())})
}

func (e *Engine) onServerStatus(users, files uint32) {
	e.mu.Lock()
	e.status.Users = users
	e.status.Files = files
	e.status.Updated = time.Now()
	e.mu.Unlock()
	e.emit(Event{Type: "status", Status: ptr(e.Status())})
}

func (e *Engine) onSearchResults(results []SearchResult) {
	e.mu.Lock()
	e.results = append(e.results, results...)
	all := make([]SearchResult, len(e.results))
	copy(all, e.results)
	e.mu.Unlock()
	e.emit(Event{Type: "results", Results: all})
}

func (e *Engine) onDisconnected(err error) {
	e.mu.Lock()
	e.status.Connected = false
	e.status.Updated = time.Now()
	if err != nil {
		e.status.Error = err.Error()
	}
	e.mu.Unlock()
	e.emit(Event{Type: "status", Status: ptr(e.Status())})
}

func ptr[T any](v T) *T { return &v }

// IPToHighID exposes the conversion for tests and tools.
func IPToHighID(ip net.IP) uint32 { return ed2k.HighIDFromIP(ip) }
