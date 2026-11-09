// Package engine owns the eD2k daemon state and the connection to a server.
package engine

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/hash"
	"mulez/internal/store"
)

// Config is the daemon configuration needed by the engine.
type Config struct {
	ClientName      string
	ListenAddr      string
	ListenPort      uint16
	UDPPort         uint16
	ReaskInterval   time.Duration
	MaxPeersPerFile int
	DisableSharing  bool
	ForceClientID   uint32
	UserHash        hash.Hash
	DownloadDir     string
	StatePath       string
	Logger          *slog.Logger
}

// Status is the public snapshot of the server connection.
type Status struct {
	Connected   bool      `json:"connected"`
	ServerAddr  string    `json:"server_addr"`
	ServerName  string    `json:"server_name"`
	ClientID    uint32    `json:"client_id"`
	ClientIDHex string    `json:"client_id_hex"`
	LowID       bool      `json:"low_id"`
	UDPPort     uint16    `json:"udp_port"`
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
	Sources  int    `json:"sources"`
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
	pendingReasks map[string]hash.Hash
	sourceScore   map[string]int
	listener      net.Listener
	udpConn       *net.UDPConn
	stateStore    *store.Store
	knownServers  []store.ServerState
	saveCancel    context.CancelFunc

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
	if cfg.UDPPort == 0 {
		if cfg.ListenPort < 0xFFFF-3 {
			cfg.UDPPort = cfg.ListenPort + 3
		} else {
			cfg.UDPPort = cfg.ListenPort
		}
	}
	if cfg.ReaskInterval <= 0 {
		cfg.ReaskInterval = 60 * time.Second
	}
	if cfg.MaxPeersPerFile <= 0 {
		cfg.MaxPeersPerFile = 4
	}
	if cfg.DownloadDir == "" {
		cfg.DownloadDir = "./downloads"
	}
	if cfg.StatePath == "" {
		cfg.StatePath = filepath.Join(filepath.Dir(cfg.DownloadDir), "state.json")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	e := &Engine{
		cfg:           cfg,
		log:           cfg.Logger,
		subs:          make(map[int]chan Event),
		downloads:     make(map[hash.Hash]*Download),
		callbacks:     make(map[uint32]hash.Hash),
		pendingReasks: make(map[string]hash.Hash),
		sourceScore:   make(map[string]int),
		status: Status{
			Updated: time.Now(),
			UDPPort: cfg.UDPPort,
		},
	}
	if st, err := store.Open(cfg.StatePath); err != nil {
		cfg.Logger.Warn("cannot load state", "path", cfg.StatePath, "err", err)
	} else {
		e.stateStore = st
		if cfg.UserHash.IsZero() {
			if h, err := hash.Parse(st.Get().UserHash); err == nil {
				cfg.UserHash = h
			}
		}
		e.restoreState(st.Get())
	}
	if cfg.UserHash.IsZero() {
		cfg.UserHash = randomHash()
	}
	e.cfg = cfg
	return e
}

// StartPersistence begins the periodic state writer.
func (e *Engine) StartPersistence() {
	if e.stateStore == nil || e.saveCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.saveCancel = cancel
	go e.stateStore.Run(ctx, 5*time.Second)
}

func (e *Engine) persist() {
	if e.stateStore == nil {
		return
	}
	e.mu.RLock()
	order := append([]hash.Hash(nil), e.downloadOrder...)
	ds := make([]*Download, 0, len(order))
	for _, h := range order {
		if d := e.downloads[h]; d != nil {
			ds = append(ds, d)
		}
	}
	servers := append([]store.ServerState(nil), e.knownServers...)
	e.mu.RUnlock()

	st := store.State{Version: store.CurrentVersion, UserHash: e.cfg.UserHash.String(), Servers: servers}
	for _, d := range ds {
		d.mu.RLock()
		ds := store.DownloadState{
			Hash:      d.Hash.String(),
			Name:      d.Name,
			Size:      d.Size,
			Dir:       d.Dir,
			State:     d.State,
			Done:      d.Done,
			Parts:     append([]bool(nil), d.Parts...),
			Path:      d.Path,
			Sources:   append([]string(nil), d.Sources...),
			AddedAt:   d.AddedAt,
			UpdatedAt: time.Now(),
		}
		for _, h := range d.PartHashes {
			ds.PartHashes = append(ds.PartHashes, h.String())
		}
		d.mu.RUnlock()
		st.Downloads = append(st.Downloads, ds)
	}
	e.stateStore.Set(st)
}

func (e *Engine) restoreState(st store.State) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.knownServers = append([]store.ServerState(nil), st.Servers...)
	for _, ds := range st.Downloads {
		h, err := hash.Parse(ds.Hash)
		if err != nil {
			e.log.Warn("ignoring state download with bad hash", "hash", ds.Hash)
			continue
		}
		d := &Download{
			Hash:    h,
			Name:    ds.Name,
			Size:    ds.Size,
			Dir:     ds.Dir,
			State:   ds.State,
			Done:    ds.Done,
			Parts:   append([]bool(nil), ds.Parts...),
			claims:  make([]bool, len(ds.Parts)),
			Path:    ds.Path,
			Sources: append([]string(nil), ds.Sources...),
			AddedAt: ds.AddedAt,
		}
		for _, s := range ds.PartHashes {
			if ph, err := hash.Parse(s); err == nil {
				d.PartHashes = append(d.PartHashes, ph)
			}
		}
		partPath := filepath.Join(d.Dir, h.String()+".part")
		if d.Path != "" {
			if fi, err := os.Stat(d.Path); err == nil && uint64(fi.Size()) == d.Size {
				d.State = DownloadComplete
				d.Done = d.Size
				for i := range d.Parts {
					d.Parts[i] = true
				}
			}
		}
		if _, err := os.Stat(partPath); err != nil && d.State != DownloadComplete {
			d.State = DownloadQueued
			d.Done = 0
			for i := range d.Parts {
				d.Parts[i] = false
			}
		}
		if d.AddedAt.IsZero() {
			d.AddedAt = time.Now()
		}
		e.downloads[h] = d
		e.downloadOrder = append(e.downloadOrder, h)
	}
}

func (e *Engine) rememberServer(addr, name string) {
	if addr == "" {
		return
	}
	e.mu.Lock()
	found := false
	for i := range e.knownServers {
		if e.knownServers[i].Addr == addr {
			if name != "" {
				e.knownServers[i].Name = name
			}
			e.knownServers[i].LastSeen = time.Now()
			found = true
			break
		}
	}
	if !found {
		e.knownServers = append(e.knownServers, store.ServerState{Addr: addr, Name: name, LastSeen: time.Now()})
	}
	e.mu.Unlock()
	e.persist()
}

// RememberServers records server.met entries for the UI and for UDP requests.
func (e *Engine) RememberServers(entries []ed2k.ServerMetEntry) {
	for _, s := range entries {
		addr := net.JoinHostPort(s.IP.String(), fmt.Sprintf("%d", s.Port))
		e.rememberServer(addr, s.Name)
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
	e.rememberServer(addr, "")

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
	e.persist()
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
	err = c.Send(ed2k.OpSearchRequest, payload)
	e.sendGlobalSearch(query)
	return err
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
	err := c.Send(ed2k.OpGetSources, gs.Marshal())
	e.sendGlobalSources(h, size)
	return err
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
	e.persist()
	e.resumeDownloads()
}

func (e *Engine) onServerIdent(name string) {
	e.mu.Lock()
	if name != "" {
		e.status.ServerName = name
	}
	e.status.Updated = time.Now()
	addr := e.status.ServerAddr
	e.mu.Unlock()
	e.emit(Event{Type: "status", Status: ptr(e.Status())})
	e.rememberServer(addr, name)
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
