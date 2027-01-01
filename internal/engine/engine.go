// Package engine owns the eD2k daemon state and the connection to a server.
package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/geo"
	"mulez/internal/hash"
	"mulez/internal/identity"
	"mulez/internal/safety"
	"mulez/internal/store"
	"mulez/internal/version"
)

// Config is the daemon configuration needed by the engine.
type Config struct {
	ClientName        string
	ListenAddr        string
	ListenPort        uint16
	UDPPort           uint16
	ReaskInterval     time.Duration
	MaxPeersPerFile   int
	MaxIncomingConns  int
	MaxIncomingPerIP  int
	MaxUploadSlots    int
	MaxUploadsPerIP   int
	DownloadLimitKBps int
	UploadLimitKBps   int
	DisableSharing    bool
	PowerShare        bool
	CreditsRequireSUI bool
	ForceClientID     uint32
	UserHash          hash.Hash
	DownloadDir       string
	TempDir           string
	ShareDirs         []string
	ShareCachePath    string
	StatePath         string
	KadNodesPath      string
	Logger            *slog.Logger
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
	PingMS      int       `json:"ping_ms"`
	Description string    `json:"description,omitempty"`
	Message     string    `json:"message,omitempty"`
	Version     string    `json:"version,omitempty"`
	CountryCode string    `json:"country_code,omitempty"`
	Kad         KadStatus `json:"kad"`
	AppVersion  string    `json:"app_version"`
	Updated     time.Time `json:"updated"`
}

// SearchResult is one file returned by a server search.
type SearchResult struct {
	Hash     string         `json:"hash"`
	Name     string         `json:"name"`
	Size     uint64         `json:"size"`
	Type     string         `json:"type,omitempty"`
	Network  string         `json:"network,omitempty"`
	Sources  int            `json:"sources"`
	ClientID uint32         `json:"client_id"`
	Port     uint16         `json:"port"`
	Safety   *safety.Report `json:"safety,omitempty"`
}

type searchSession struct {
	id      string
	query   string
	network string
	hidden  bool
	matcher *queryMatcher
	results []SearchResult
	started time.Time
	updated time.Time
}

// Event is sent to API/UI subscribers.
type Event struct {
	Type      string             `json:"type"`
	SearchID  string             `json:"search_id,omitempty"`
	Status    *Status            `json:"status,omitempty"`
	Results   []SearchResult     `json:"results,omitempty"`
	Downloads []DownloadSnapshot `json:"downloads,omitempty"`
	Log       *EventLogEntry     `json:"log,omitempty"`
}

// Engine holds the daemon state. It is safe for concurrent use.
type callbackEntry struct {
	hash        hash.Hash
	requestedAt time.Time
}

type pendingReask struct {
	hash   hash.Hash
	udpVer uint8
}

type Engine struct {
	cfg Config
	log *slog.Logger

	mu                    sync.RWMutex
	status                Status
	results               []SearchResult
	searchID              string
	searchSeq             uint64
	searchSessions        map[string]*searchSession
	lastED2KSearchID      string
	server                *ServerConn
	connectMu             sync.Mutex
	connectGen            uint64
	lastServer            string
	reconnectTimer        *time.Timer
	reconnectAttempts     int
	reconnectBase         time.Duration
	reconnectMax          time.Duration
	manualDisconnect      bool
	activeConns           int
	activeByIP            map[string]int
	identityKey           *identity.Key
	credits               *identity.Ledger
	suiMu                 sync.Mutex
	suiSessions           map[net.Conn]*suiSession
	uploadSeq             uint64
	uploadQueueMu         sync.Mutex
	uploadQueue           []*uploadTicket
	uploadActive          int
	uploadByIP            map[string]int
	peerHashes            map[string]hash.Hash
	downLimiter           *rateLimiter
	upLimiter             *rateLimiter
	downloads             map[hash.Hash]*Download
	downloadOrder         []hash.Hash
	callbacks             map[uint32]callbackEntry
	pendingReasks         map[string]pendingReask
	sourceScore           map[string]int
	sourceDown            map[string]time.Time
	lastSourceRequest     map[hash.Hash]time.Time
	debugEvents           atomic.Bool
	powerShareEnabled     atomic.Bool
	uploadMu              sync.Mutex
	uploads               map[net.Conn]*uploadSession
	shareMu               sync.Mutex
	externalShares        map[hash.Hash]*Download
	shareUploaded         map[hash.Hash]uint64
	shareByPath           map[string]*Download
	shareCache            map[string]shareCacheEntry
	shareScan             ShareScanStatus
	shareExcluder         func() []string
	shareCancel           context.CancelFunc
	shareWG               sync.WaitGroup
	serverListMu          sync.Mutex
	serverListWait        chan serverListResult
	serverListUnsupported map[string]time.Time
	serverProbeMu         sync.Mutex
	serverProbeActive     bool
	serverProbeAt         map[string]time.Time
	serverListRefreshStop context.CancelFunc
	serverListRefreshWG   sync.WaitGroup
	listener              net.Listener
	udpConn               *net.UDPConn
	stateStore            *store.Store
	knownServers          []store.ServerState
	kadID                 hash.Hash
	kadUDPSecret          uint32
	kadSeed               []store.KadContactState
	kad                   *kadNode
	pingInflight          map[string]bool
	geo                   *geo.Resolver
	saveCancel            context.CancelFunc

	eventMu     sync.Mutex
	events      []EventLogEntry
	eventSeq    uint64
	eventPath   string
	eventFileMu sync.Mutex
	eventFile   *os.File
	eventBytes  int64
	eventClosed bool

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
	if cfg.MaxIncomingConns < 8 {
		cfg.MaxIncomingConns = 128
	}
	if cfg.MaxIncomingPerIP < 1 {
		cfg.MaxIncomingPerIP = 8
	}
	if cfg.MaxUploadSlots < 1 {
		cfg.MaxUploadSlots = 8
	}
	if cfg.MaxUploadsPerIP < 1 {
		cfg.MaxUploadsPerIP = 2
	}
	if cfg.DownloadDir == "" {
		cfg.DownloadDir = "./downloads"
	}
	if cfg.TempDir == "" {
		cfg.TempDir = filepath.Join(filepath.Dir(cfg.DownloadDir), "temporal")
	}
	statePathExplicit := cfg.StatePath != ""
	if cfg.StatePath == "" {
		cfg.StatePath = filepath.Join(filepath.Dir(cfg.DownloadDir), "state.json")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	e := &Engine{
		cfg:                   cfg,
		geo:                   geo.New(),
		activeByIP:            make(map[string]int),
		uploadByIP:            make(map[string]int),
		peerHashes:            make(map[string]hash.Hash),
		downLimiter:           newRateLimiter(cfg.DownloadLimitKBps),
		upLimiter:             newRateLimiter(cfg.UploadLimitKBps),
		reconnectBase:         30 * time.Second,
		reconnectMax:          5 * time.Minute,
		log:                   cfg.Logger,
		subs:                  make(map[int]chan Event),
		downloads:             make(map[hash.Hash]*Download),
		shareUploaded:         make(map[hash.Hash]uint64),
		credits:               identity.NewLedger(nil),
		suiSessions:           make(map[net.Conn]*suiSession),
		searchSessions:        make(map[string]*searchSession),
		callbacks:             make(map[uint32]callbackEntry),
		pendingReasks:         make(map[string]pendingReask),
		pingInflight:          make(map[string]bool),
		sourceScore:           make(map[string]int),
		sourceDown:            make(map[string]time.Time),
		lastSourceRequest:     make(map[hash.Hash]time.Time),
		serverListUnsupported: make(map[string]time.Time),
		serverProbeAt:         make(map[string]time.Time),
		status: Status{
			Updated: time.Now(),
			UDPPort: cfg.UDPPort,
		},
	}
	e.log = slog.New(&eventHandler{next: cfg.Logger.Handler(), e: e})
	if statePathExplicit {
		e.eventPath = filepath.Join(filepath.Dir(cfg.StatePath), "events.jsonl")
		e.loadEvents()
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
	e.migrateOrphanPartials()
	if cfg.UserHash.IsZero() {
		cfg.UserHash = randomHash()
	}
	e.cfg = cfg
	e.powerShareEnabled.Store(cfg.PowerShare)
	if e.credits != nil {
		e.credits.SetRequireSUI(cfg.CreditsRequireSUI)
	}
	if statePathExplicit {
		keyPath := filepath.Join(filepath.Dir(cfg.StatePath), "secureident.key")
		if key, err := identity.LoadOrCreateKey(keyPath); err == nil {
			e.identityKey = key
		} else {
			e.log.Warn("cannot load secure identification key", "path", keyPath, "err", err)
		}
	}
	e.loadShareCache()
	e.pruneMissingDownloads()
	return e
}

func (e *Engine) migrateOrphanPartials() {
	tmp := e.cfg.TempDir
	downloads := e.cfg.DownloadDir
	if tmp == "" || downloads == "" || filepath.Clean(tmp) == filepath.Clean(downloads) {
		return
	}
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		e.log.Warn("cannot create temp download directory", "dir", tmp, "err", err)
		return
	}
	entries, err := os.ReadDir(downloads)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".part") {
			continue
		}
		src := filepath.Join(downloads, entry.Name())
		dst := filepath.Join(tmp, entry.Name())
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		if err := os.Rename(src, dst); err == nil {
			e.log.Info("moved partial download to temp directory", "from", src, "to", dst)
		}
	}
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
	kad := e.kad
	kadID := e.kadID
	e.mu.RUnlock()

	st := store.State{Version: store.CurrentVersion, UserHash: e.cfg.UserHash.String(), Servers: servers}
	if !kadID.IsZero() {
		st.KadID = kadID.String()
	}
	st.KadUDPSecret = e.kadUDPSecret
	if kad != nil {
		st.KadContacts = kad.snapshotContacts()
	}
	for _, d := range ds {
		d.mu.RLock()
		ds := store.DownloadState{
			Hash:        d.Hash.String(),
			Network:     d.Network,
			Name:        d.Name,
			Size:        d.Size,
			Dir:         d.Dir,
			TempDir:     d.TempDir,
			State:       d.State,
			Done:        d.Done,
			Parts:       append([]bool(nil), d.Parts...),
			Path:        d.Path,
			Sources:     append([]string(nil), d.Sources...),
			SharePaused: d.SharePaused,
			Uploaded:    d.Uploaded,
			Priority:    normalizePriority(d.Priority),
			AddedAt:     d.AddedAt,
			UpdatedAt:   time.Now(),
		}
		for _, h := range d.PartHashes {
			ds.PartHashes = append(ds.PartHashes, h.String())
		}
		d.mu.RUnlock()
		st.Downloads = append(st.Downloads, ds)
	}
	if e.credits != nil {
		for _, c := range e.credits.Snapshot() {
			st.Credits = append(st.Credits, store.CreditState{
				User: c.User.String(), Uploaded: c.Uploaded, Downloaded: c.Downloaded,
				PublicKey: hex.EncodeToString(c.PublicKey), LastSeen: c.LastSeen, Friend: c.Friend,
			})
		}
	}
	e.shareMu.Lock()
	e.shareUploaded = make(map[hash.Hash]uint64)
	st.ShareUploaded = make(map[string]uint64)
	for h, d := range e.externalShares {
		d.mu.RLock()
		u := d.Uploaded
		d.mu.RUnlock()
		if u > 0 {
			e.shareUploaded[h] = u
			st.ShareUploaded[h.String()] = u
		}
	}
	e.shareMu.Unlock()
	e.stateStore.Set(st)
}

func (e *Engine) restoreState(st store.State) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.knownServers = append([]store.ServerState(nil), st.Servers...)
	if st.KadID != "" {
		if id, err := hash.Parse(st.KadID); err == nil {
			e.kadID = id
		}
	}
	e.kadUDPSecret = st.KadUDPSecret
	e.kadSeed = append([]store.KadContactState(nil), st.KadContacts...)
	for _, ds := range st.Downloads {
		h, err := hash.Parse(ds.Hash)
		if err != nil {
			e.log.Warn("ignoring state download with bad hash", "hash", ds.Hash)
			continue
		}
		d := &Download{
			Hash:        h,
			Network:     normalizeNetwork(ds.Network),
			Name:        ds.Name,
			Size:        ds.Size,
			Dir:         ds.Dir,
			TempDir:     ds.TempDir,
			State:       ds.State,
			Done:        ds.Done,
			Parts:       append([]bool(nil), ds.Parts...),
			claims:      make([]bool, len(ds.Parts)),
			Path:        ds.Path,
			Sources:     append([]string(nil), ds.Sources...),
			SharePaused: ds.SharePaused,
			Uploaded:    ds.Uploaded,
			Priority:    normalizePriority(ds.Priority),
			AddedAt:     ds.AddedAt,
		}
		for _, s := range ds.PartHashes {
			if ph, err := hash.Parse(s); err == nil {
				d.PartHashes = append(d.PartHashes, ph)
			}
		}
		if d.TempDir == "" {
			d.TempDir = e.cfg.TempDir
		}
		if d.TempDir == "" {
			d.TempDir = d.Dir
		}
		if d.TempDir != "" {
			_ = os.MkdirAll(d.TempDir, 0o755)
		}
		legacyPart := filepath.Join(d.Dir, h.String()+".part")
		partPath := filepath.Join(d.TempDir, h.String()+".part")
		if _, err := os.Stat(partPath); err != nil {
			if _, legacyErr := os.Stat(legacyPart); legacyErr == nil {
				_ = os.Rename(legacyPart, partPath)
			}
		}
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
		if len(d.Parts) > 0 && d.Parts[0] {
			e.inspectPartHeader(d)
		}
	}
	if len(st.Credits) > 0 {
		credits := make([]identity.Credit, 0, len(st.Credits))
		for _, cs := range st.Credits {
			u, err := hash.Parse(cs.User)
			if err != nil {
				continue
			}
			key, _ := hex.DecodeString(cs.PublicKey)
			credits = append(credits, identity.Credit{
				User: u, Uploaded: cs.Uploaded, Downloaded: cs.Downloaded,
				PublicKey: key, LastSeen: cs.LastSeen, Friend: cs.Friend,
			})
		}
		e.credits = identity.NewLedger(credits)
	}
	for hs, u := range st.ShareUploaded {
		if h, err := hash.Parse(hs); err == nil && u > 0 {
			e.shareUploaded[h] = u
		}
	}
}

func (e *Engine) rememberServer(addr, name string) {
	e.rememberServerState(store.ServerState{Addr: addr, Name: name, LastSeen: time.Now()})
}

func (e *Engine) rememberServerState(st store.ServerState) {
	if st.Addr == "" {
		return
	}
	if st.LastSeen.IsZero() {
		st.LastSeen = time.Now()
	}
	e.mu.Lock()
	found := false
	for i := range e.knownServers {
		if e.knownServers[i].Addr != st.Addr {
			continue
		}
		s := &e.knownServers[i]
		if st.Name != "" {
			s.Name = st.Name
		}
		if st.Description != "" {
			s.Description = st.Description
		}
		if st.Message != "" {
			s.Message = st.Message
		}
		if st.Version != "" {
			s.Version = st.Version
		}
		if st.Users != 0 {
			s.Users = st.Users
		}
		if st.Files != 0 {
			s.Files = st.Files
		}
		if st.PingMS != 0 {
			s.PingMS = st.PingMS
		}
		s.LastSeen = st.LastSeen
		found = true
		break
	}
	if !found {
		e.knownServers = append(e.knownServers, st)
	}
	e.mu.Unlock()
	e.persist()
}

// RememberServers records server.met entries for the UI and for UDP requests.
func (e *Engine) RememberServers(entries []ed2k.ServerMetEntry) {
	for _, s := range entries {
		addr := net.JoinHostPort(s.IP.String(), fmt.Sprintf("%d", s.Port))
		users := uint32(tagUint(s.Tags, ed2k.TagServerUsers))
		if users == 0 {
			users = uint32(tagUintNamed(s.Tags, "users"))
		}
		e.rememberServerState(store.ServerState{
			Addr:        addr,
			Name:        s.Name,
			Description: tagString(s.Tags, ed2k.TagServerDesc),
			Version:     tagString(s.Tags, ed2k.TagServerVer),
			Users:       users,
			Files:       uint32(tagUintNamed(s.Tags, "files")),
			PingMS:      int(tagUint(s.Tags, ed2k.TagServerPing)),
			LastSeen:    time.Now(),
		})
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
	st := e.status
	e.mu.RUnlock()
	st.CountryCode = e.countryCode(st.ServerAddr)
	st.Kad = e.KadStatus()
	st.Kad.TCPFirewalled = st.LowID
	st.Kad.UDPFirewalled = st.Kad.Enabled && !st.Kad.UDPVerified
	st.AppVersion = version.Version
	return st
}

func (e *Engine) pingServer(addr string) {
	if addr == "" {
		return
	}
	e.mu.Lock()
	if e.pingInflight == nil {
		e.pingInflight = make(map[string]bool)
	}
	if e.pingInflight[addr] {
		e.mu.Unlock()
		return
	}
	e.pingInflight[addr] = true
	e.mu.Unlock()
	go func() {
		started := time.Now()
		conn, err := net.DialTimeout("tcp", addr, 1500*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			e.rememberServerState(store.ServerState{Addr: addr, PingMS: int(time.Since(started).Milliseconds()), LastSeen: time.Now()})
		}
		e.mu.Lock()
		delete(e.pingInflight, addr)
		e.mu.Unlock()
	}()
}

func (e *Engine) countryCode(addr string) string {
	if addr == "" || e.geo == nil {
		return ""
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	return e.geo.Country(host)
}

// Results returns a copy of the current search results.
func (e *Engine) Results() []SearchResult {
	return e.ResultsFor(e.currentSearchID())
}

// Connect dials an eD2k server and sends the login request.
func (e *Engine) Connect(ctx context.Context, addr string) error {
	return e.connect(ctx, addr)
}

func (e *Engine) connect(ctx context.Context, addr string) error {
	e.connectMu.Lock()
	defer e.connectMu.Unlock()

	e.stopReconnect()
	e.mu.Lock()
	e.manualDisconnect = false
	e.connectGen++
	gen := e.connectGen
	e.mu.Unlock()
	e.disconnectInternal(false)
	e.mu.Lock()
	e.lastServer = addr
	e.mu.Unlock()

	started := time.Now()
	c, err := newServerConn(ctx, e, addr)
	if err != nil {
		e.mu.Lock()
		stale := e.connectGen != gen
		e.mu.Unlock()
		if stale {
			return err
		}
		e.setError(err)
		e.scheduleReconnect()
		return err
	}
	ping := int(time.Since(started).Milliseconds())
	e.mu.Lock()
	if e.manualDisconnect || e.connectGen != gen {
		e.mu.Unlock()
		c.Close()
		return errors.New("connection cancelled")
	}
	e.server = c
	e.status.Connected = true
	e.status.ServerAddr = addr
	e.status.Error = ""
	e.status.PingMS = ping
	e.status.ServerName = ""
	e.status.Description = ""
	e.status.Message = ""
	e.status.Version = ""
	e.status.Users = 0
	e.status.Files = 0
	e.manualDisconnect = false
	e.reconnectAttempts = 0
	for _, known := range e.knownServers {
		if known.Addr == addr {
			e.status.ServerName = known.Name
			e.status.Description = known.Description
			e.status.Message = known.Message
			e.status.Version = known.Version
			break
		}
	}
	e.status.Updated = time.Now()
	e.mu.Unlock()
	e.emit(Event{Type: "status", Status: ptr(e.Status())})
	e.rememberServerState(store.ServerState{Addr: addr, PingMS: ping, LastSeen: time.Now()})
	e.RecordEvent("connection", "ok", "Conectado al servidor eD2k", fmt.Sprintf("Servidor: %s\nPing: %d ms", addr, ping))

	go c.readLoop()
	go c.keepaliveLoop()
	return nil
}

// Disconnect closes the server connection intentionally.
func (e *Engine) Disconnect() {
	e.disconnectInternal(true)
}

func (e *Engine) disconnectInternal(manual bool) {
	e.stopReconnect()
	e.mu.Lock()
	c := e.server
	e.server = nil
	if manual {
		e.manualDisconnect = true
		e.connectGen++
	}
	e.clearServerStatusLocked(manual)
	e.mu.Unlock()
	if c != nil {
		c.Close()
	}
	e.emit(Event{Type: "status", Status: ptr(e.Status())})
	e.persist()
}

func (e *Engine) clearServerStatusLocked(clearError bool) {
	e.status.Connected = false
	e.status.ServerAddr = ""
	e.status.ServerName = ""
	e.status.ClientID = 0
	e.status.ClientIDHex = ""
	e.status.LowID = false
	e.status.Users = 0
	e.status.Files = 0
	e.status.PingMS = 0
	e.status.Description = ""
	e.status.Message = ""
	e.status.Version = ""
	if clearError {
		e.status.Error = ""
	}
	e.status.Updated = time.Now()
}

func (e *Engine) stopReconnect() {
	e.mu.Lock()
	if e.reconnectTimer != nil {
		e.reconnectTimer.Stop()
		e.reconnectTimer = nil
	}
	e.mu.Unlock()
}

func (e *Engine) scheduleReconnect() {
	e.mu.Lock()
	if e.manualDisconnect || e.lastServer == "" || e.reconnectTimer != nil {
		e.mu.Unlock()
		return
	}
	e.reconnectAttempts++
	delay := e.reconnectBase
	for i := 1; i < e.reconnectAttempts && delay < e.reconnectMax; i++ {
		delay *= 2
	}
	if delay > e.reconnectMax {
		delay = e.reconnectMax
	}
	addr := e.lastServer
	e.reconnectTimer = time.AfterFunc(delay, func() {
		e.mu.Lock()
		e.reconnectTimer = nil
		manual := e.manualDisconnect
		e.mu.Unlock()
		if manual {
			return
		}
		e.RecordEvent("connection", "info", "Reconectando al servidor eD2k", addr)
		_ = e.connect(context.Background(), addr)
	})
	e.mu.Unlock()
}

func (e *Engine) Search(query string) error {
	return e.SearchNetwork(query, "all")
}

// SearchNetwork searches eD2k, Kad, or both and keeps the legacy single
// result view for callers that do not need search sessions.
func (e *Engine) SearchNetwork(query, network string) error {
	_, err := e.SearchNetworkSession(query, network)
	return err
}

// SearchNetworkSession starts a search and returns its stable session ID. All
// eD2k and Kad results for that search are emitted with this ID, so the UI can
// keep one tab per query.
func (e *Engine) SearchNetworkSession(query, network string) (string, error) {
	return e.searchNetworkSession(query, network, false)
}

// searchNetworkSession runs a normal or hidden search. Hidden searches are
// used for internal lookups (alternative copies) and do not create UI tabs.
func (e *Engine) searchNetworkSession(query, network string, hidden bool) (string, error) {
	if hidden {
		network = "kad"
	}
	e.mu.RLock()
	c := e.server
	kad := e.kad
	e.mu.RUnlock()
	useED2K := network == "all" || network == "ed2k"
	useKad := network == "all" || network == "kad"
	if useED2K && c == nil && !useKad {
		return "", errors.New("not connected to a server")
	}
	if useKad && kad == nil && !useED2K {
		return "", errors.New("Kad is not running")
	}
	id := fmt.Sprintf("search-%d", atomic.AddUint64(&e.searchSeq, 1))
	e.mu.Lock()
	now := time.Now()
	e.searchSessions[id] = &searchSession{
		id: id, query: query, network: network, hidden: hidden, matcher: newQueryMatcher(query),
		started: now, updated: now,
	}
	if !hidden {
		e.searchID = id
		e.results = nil
		if useED2K {
			e.lastED2KSearchID = id
		} else {
			e.lastED2KSearchID = ""
		}
	}
	e.mu.Unlock()
	if !hidden {
		e.emit(Event{Type: "results", SearchID: id, Results: []SearchResult{}})
	}

	if useED2K && c != nil {
		payload, err := ed2k.BuildSearchRequest(query)
		if err != nil {
			return id, err
		}
		if err := c.Send(ed2k.OpSearchRequest, payload); err != nil {
			return id, err
		}
		e.sendGlobalSearch(query)
	}
	if useKad {
		e.SearchKeywordFor(query, id)
	}
	if !hidden {
		e.RecordEvent("search", "info", "Búsqueda iniciada", fmt.Sprintf("Consulta: %s\nRed: %s", query, network))
	}
	return id, nil
}

func (e *Engine) dropSearchSession(id string) {
	e.mu.Lock()
	delete(e.searchSessions, id)
	e.mu.Unlock()
}

func (e *Engine) currentSearchID() string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.searchID
}

func (e *Engine) currentED2KSearchID() string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.lastED2KSearchID
}

// ResultsFor returns the results of one search session. An empty ID returns
// the current session.
func (e *Engine) ResultsFor(id string) []SearchResult {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if id == "" {
		id = e.searchID
	}
	if ss := e.searchSessions[id]; ss != nil {
		out := make([]SearchResult, len(ss.results))
		copy(out, ss.results)
		return out
	}
	out := make([]SearchResult, len(e.results))
	copy(out, e.results)
	return out
}

// GetSources asks the server for sources of a file.
func (e *Engine) GetSources(h hash.Hash, size uint64) error {
	return e.getSources(h, size, false)
}

const minSourceRequestInterval = 2 * time.Minute

func (e *Engine) getSources(h hash.Hash, size uint64, force bool) error {
	e.mu.Lock()
	if !force {
		if last := e.lastSourceRequest[h]; !last.IsZero() && time.Since(last) < minSourceRequestInterval {
			e.mu.Unlock()
			return nil
		}
	}
	e.lastSourceRequest[h] = time.Now()
	c := e.server
	e.mu.Unlock()

	e.SearchSources(h, size)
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
	e.RecordEvent("connection", "ok", "Client ID asignado", fmt.Sprintf("Client ID: %s\nTipo: %s", hex, map[bool]string{true: "LowID", false: "HighID"}[low]))
	e.emit(Event{Type: "status", Status: ptr(e.Status())})
	e.persist()
	e.resumeDownloads()
	go e.offerFiles()
	// Ask the server for its own server list; many servers answer with a
	// handful of live servers.
	go e.RequestServerList()
}

func (e *Engine) onServerIdent(name, description, version string) {
	e.mu.Lock()
	if name != "" {
		e.status.ServerName = name
	}
	if description != "" {
		e.status.Description = description
	}
	if version != "" {
		e.status.Version = version
	}
	e.status.Updated = time.Now()
	addr := e.status.ServerAddr
	e.mu.Unlock()
	e.emit(Event{Type: "status", Status: ptr(e.Status())})
	e.rememberServerState(store.ServerState{Addr: addr, Name: name, Description: description, Version: version, LastSeen: time.Now()})
}

func (e *Engine) onServerStatus(users, files uint32) {
	e.mu.Lock()
	e.status.Users = users
	e.status.Files = files
	e.status.Updated = time.Now()
	addr := e.status.ServerAddr
	e.mu.Unlock()
	e.emit(Event{Type: "status", Status: ptr(e.Status())})
	e.rememberServerState(store.ServerState{Addr: addr, Users: users, Files: files, LastSeen: time.Now()})
}

func (e *Engine) onServerMessage(text string) {
	e.mu.Lock()
	e.status.Message = text
	e.status.Updated = time.Now()
	addr := e.status.ServerAddr
	e.mu.Unlock()
	e.emit(Event{Type: "status", Status: ptr(e.Status())})
	e.rememberServerState(store.ServerState{Addr: addr, Message: text, LastSeen: time.Now()})
}

func (e *Engine) onSearchResults(results []SearchResult) {
	e.onSearchResultsFor("", results)
}

func (e *Engine) onSearchResultsFor(id string, results []SearchResult) {
	e.mu.Lock()
	if id == "" {
		id = e.searchID
	}
	ss := e.searchSessions[id]
	matcher := (*queryMatcher)(nil)
	if ss != nil {
		matcher = ss.matcher
	} else if current := e.searchSessions[e.searchID]; current != nil {
		matcher = current.matcher
	}
	results = matcher.filterResults(results)
	if ss == nil {
		if id != "" {
			// Results for a closed or hidden session must not leak into the
			// user's current result list.
			e.mu.Unlock()
			return
		}
		// Legacy callers that do not know about sessions still get the
		// previous single-result behaviour.
		seen := make(map[string]bool, len(e.results))
		for _, r := range e.results {
			seen[r.Hash] = true
		}
		for _, r := range results {
			if r.Hash == "" || seen[r.Hash] {
				continue
			}
			seen[r.Hash] = true
			e.results = append(e.results, r)
		}
		all := make([]SearchResult, len(e.results))
		copy(all, e.results)
		e.mu.Unlock()
		e.emit(Event{Type: "results", Results: all})
		return
	}
	seen := make(map[string]bool, len(ss.results))
	for _, r := range ss.results {
		seen[r.Hash] = true
	}
	for _, r := range results {
		if r.Hash == "" || seen[r.Hash] {
			continue
		}
		seen[r.Hash] = true
		ss.results = append(ss.results, r)
	}
	ss.updated = time.Now()
	all := make([]SearchResult, len(ss.results))
	copy(all, ss.results)
	if ss.hidden {
		e.mu.Unlock()
		return
	}
	if id == e.searchID {
		e.results = all
	}
	e.mu.Unlock()
	e.emit(Event{Type: "results", SearchID: id, Results: all})
	if len(results) > 0 {
		e.RecordEvent("search", "ok", "Resultados de búsqueda recibidos", fmt.Sprintf("Nuevos resultados: %d\nTotal acumulado: %d", len(results), len(all)))
	}
}

func (e *Engine) onDisconnected(sc *ServerConn, err error) {
	e.mu.Lock()
	if e.server != sc {
		e.mu.Unlock()
		return
	}
	e.server = nil
	e.clearServerStatusLocked(false)
	if err != nil {
		e.status.Error = err.Error()
	}
	manual := e.manualDisconnect
	e.mu.Unlock()
	if err != nil {
		e.RecordEvent("connection", "error", "Desconectado del servidor eD2k", err.Error())
	} else {
		e.RecordEvent("connection", "warn", "Desconectado del servidor eD2k", "Conexión cerrada")
	}
	e.emit(Event{Type: "status", Status: ptr(e.Status())})
	if !manual {
		e.scheduleReconnect()
	}
}

func (e *Engine) SetDebugEvents(enabled bool) {
	e.debugEvents.Store(enabled)
}

func (e *Engine) DebugEvents() bool {
	return e.debugEvents.Load()
}

func ptr[T any](v T) *T { return &v }

// IPToHighID exposes the conversion for tests and tools.
func IPToHighID(ip net.IP) uint32 { return ed2k.HighIDFromIP(ip) }

func (e *Engine) rememberPeerHash(addr string, h hash.Hash) {
	if addr == "" || h.IsZero() {
		return
	}
	e.mu.Lock()
	if len(e.peerHashes) > 4096 {
		e.peerHashes = make(map[string]hash.Hash)
	}
	e.peerHashes[addr] = h
	e.mu.Unlock()
}

func (e *Engine) peerHash(addr string) hash.Hash {
	e.mu.RLock()
	h := e.peerHashes[addr]
	e.mu.RUnlock()
	return h
}
