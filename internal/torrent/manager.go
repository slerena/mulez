// Package torrent integrates the anacrolix BitTorrent client behind a small
// MuleZ-specific manager. The manager owns torrent lifecycle, persistence and
// snapshots; the eD2k engine never sees BitTorrent internals.
package torrent

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	bt "github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/iplist"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
	"github.com/anacrolix/torrent/tracker"
	"golang.org/x/time/rate"

	"mulez/internal/safety"
)

const (
	stateVersion       = 1
	maxTorrentFileSize = 10 << 20
	maxTorrentFiles    = 10000
	maxPieceMap        = 4000
	maxFilePieceMap    = 1500
	maxSpeedHistory    = 180
)

// Config contains the settings needed by the torrent manager.
type Config struct {
	Enabled       bool
	DataDir       string
	DownloadDir   string
	StatePath     string
	ListenPort    int
	DHT           bool
	PEX           bool
	UTP           bool
	Seed          bool
	MaxPeers      int
	DownloadKBps  int
	UploadKBps    int
	IPFilterPath  string
	ClientVersion string
	Logger        *slog.Logger
}

// Manager owns the BitTorrent client and the high-level torrent records.
type Manager struct {
	cfg Config
	log *slog.Logger

	mu      sync.RWMutex
	client  *bt.Client
	records map[string]*record
	order   []string
	dirty   bool
	started bool
	closed  bool
	cancel  context.CancelFunc
	wg      sync.WaitGroup

	trackerMu       sync.Mutex
	trackerStatus   map[string]map[string]trackerState
	trackerInflight map[string]bool
	trackerWG       sync.WaitGroup

	peerMu    sync.Mutex
	peerCache map[string]time.Time

	inboundSeen atomic.Bool
	downLimiter *rate.Limiter
	upLimiter   *rate.Limiter

	safety *safety.Service
}

type trackerState struct {
	status   string
	err      string
	last     time.Time
	peers    int
	seeders  int
	leechers int
	failures int
	interval time.Duration
}

type record struct {
	id            string
	ih            metainfo.Hash
	magnet        string
	torrentFile   string
	dir           string
	addedAt       time.Time
	paused        bool
	seed          bool
	displayName   string
	err           string
	infoChecked   bool
	selected      map[string]bool
	extraTrackers []string

	t             *bt.Torrent
	storageImpl   storage.ClientImplCloser
	completion    storage.PieceCompletion
	lastDone      uint64
	lastUploaded  int64
	lastSample    time.Time
	speed         uint64
	uploadSpeed   uint64
	history       []SpeedPoint
	safetyChecked bool
	safetyPending bool
	safetyLocal   *safety.Report
	safetyRemote  *safety.Report
	safety        *safety.Report
}

type persistedState struct {
	Version  int              `json:"version"`
	Torrents []persistedEntry `json:"torrents"`
}

type persistedEntry struct {
	ID            string    `json:"id"`
	Magnet        string    `json:"magnet,omitempty"`
	TorrentFile   string    `json:"torrent_file,omitempty"`
	Dir           string    `json:"dir"`
	Paused        bool      `json:"paused,omitempty"`
	Seed          bool      `json:"seed,omitempty"`
	Selected      []string  `json:"selected,omitempty"`
	SelectionSet  bool      `json:"selection_set,omitempty"`
	ExtraTrackers []string  `json:"extra_trackers,omitempty"`
	AddedAt       time.Time `json:"added_at"`
}

// New creates a torrent manager. Start must be called before use.
func New(cfg Config) *Manager {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.DownloadDir == "" {
		cfg.DownloadDir = "./downloads/torrents"
	}
	if cfg.DataDir == "" {
		cfg.DataDir = "./data"
	}
	if cfg.ListenPort == 0 {
		cfg.ListenPort = 51413
	}
	if cfg.MaxPeers <= 0 {
		cfg.MaxPeers = 50
	}
	if cfg.StatePath == "" {
		cfg.StatePath = filepath.Join(cfg.DataDir, "torrents.json")
	}
	return &Manager{
		cfg:             cfg,
		log:             cfg.Logger,
		records:         make(map[string]*record),
		trackerStatus:   make(map[string]map[string]trackerState),
		trackerInflight: make(map[string]bool),
		peerCache:       make(map[string]time.Time),
	}
}

// hasGlobalIPv6 reports whether this host has a non-ULA global IPv6 address
// on an active interface, i.e. whether IPv6 trackers/DHT can actually work.
func hasGlobalIPv6() bool {
	ifaces, err := net.Interfaces()
	if err != nil {
		return false
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipnet.IP.To16()
			if ip == nil || ip.To4() != nil {
				continue
			}
			if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || !ip.IsGlobalUnicast() {
				continue
			}
			// Unique local addresses (fc00::/7) are not globally routable.
			if len(ip) >= 16 && ip[0]&0xfe == 0xfc {
				continue
			}
			return true
		}
	}
	return false
}

// SetRateLimits updates the shared download/upload limits while running.
// A zero or negative value means unlimited.
func (m *Manager) SetRateLimits(downKBps, upKBps int) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.cfg.DownloadKBps = downKBps
	m.cfg.UploadKBps = upKBps
	down, up := m.downLimiter, m.upLimiter
	m.mu.Unlock()
	updateRateLimiter(down, downKBps)
	updateRateLimiter(up, upKBps)
}

// Enabled reports whether torrent support was enabled by configuration.
func (m *Manager) Enabled() bool { return m != nil && m.cfg.Enabled }

// Start initializes the BitTorrent client and restores persisted torrents.
// SetSafety attaches the shared trust-check service used to enrich torrent
// metadata with public registry lookups.
func (m *Manager) SetSafety(svc *safety.Service) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.safety = svc
	m.mu.Unlock()
}

func (m *Manager) Start(ctx context.Context) error {
	if m == nil || !m.cfg.Enabled {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return nil
	}
	if m.closed {
		m.mu.Unlock()
		return errors.New("torrent manager is closed")
	}
	for _, dir := range []string{m.cfg.DataDir, m.cfg.DownloadDir, m.metaDir(), m.completionDir()} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			m.mu.Unlock()
			return fmt.Errorf("torrent: create %s: %w", dir, err)
		}
	}
	cfg := bt.NewDefaultClientConfig()
	cfg.DataDir = filepath.Join(m.cfg.DataDir, "client")
	cfg.ListenPort = m.cfg.ListenPort
	if !hasGlobalIPv6() {
		// Avoid announcing to udp6:// trackers and IPv6 DHT bootstrap nodes
		// on hosts without an IPv6 default route (they only log "network is
		// unreachable" and delay peer discovery).
		cfg.DisableIPv6 = true
	}
	cfg.NoDHT = !m.cfg.DHT
	cfg.DisablePEX = !m.cfg.PEX
	cfg.DisableUTP = !m.cfg.UTP
	// Seeding is decided per torrent through DisallowDataUpload/AllowDataUpload.
	// Keep the client able to upload so the per-torrent toggle works even when
	// the global default is off.
	cfg.Seed = true
	cfg.NoUpload = false
	cfg.ExtendedHandshakeClientVersion = m.cfg.ClientVersion
	cfg.EstablishedConnsPerTorrent = m.cfg.MaxPeers
	cfg.Slogger = m.log
	cfg.Callbacks.StatusUpdated = append(cfg.Callbacks.StatusUpdated, m.onStatusUpdated)
	cfg.NoDefaultPortForwarding = true
	if m.cfg.IPFilterPath != "" {
		if list, err := loadIPBlocklist(m.cfg.IPFilterPath); err != nil {
			m.log.Warn("cannot load torrent IP blocklist", "path", m.cfg.IPFilterPath, "err", err)
		} else {
			cfg.IPBlocklist = list
		}
	}
	downLimiter, upLimiter := applyRateLimits(cfg, m.cfg.DownloadKBps, m.cfg.UploadKBps)
	cl, err := bt.NewClient(cfg)
	if err != nil {
		m.mu.Unlock()
		return fmt.Errorf("torrent: start client: %w", err)
	}
	m.client = cl
	m.downLimiter = downLimiter
	m.upLimiter = upLimiter
	m.started = true
	m.loadStateLocked()
	runCtx, cancel := context.WithCancel(ctx)
	m.cancel = cancel
	m.mu.Unlock()

	m.wg.Add(1)
	go m.loop(runCtx)
	m.log.Info("torrent client started", "port", cl.LocalPort(), "dir", m.cfg.DownloadDir)
	return nil
}

// Close stops the client and writes final state.
func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	cancel := m.cancel
	m.cancel = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.wg.Wait()
	m.trackerWG.Wait()

	m.mu.Lock()
	m.saveLocked()
	cl := m.client
	m.client = nil
	for _, rec := range m.records {
		if rec.t != nil {
			rec.t.Drop()
			rec.t = nil
		}
		rec.closeStorage()
	}
	m.mu.Unlock()
	if cl != nil {
		_ = cl.Close()
	}
	return nil
}

// AddMagnet adds a magnet link and returns immediately while metadata is
// fetched in the background.
func (m *Manager) AddMagnet(ctx context.Context, uri, dir string) (Snapshot, error) {
	if err := m.available(); err != nil {
		return Snapshot{}, err
	}
	mag, err := metainfo.ParseMagnetUri(strings.TrimSpace(uri))
	if err != nil {
		return Snapshot{}, fmt.Errorf("magnet inválido: %w", err)
	}
	if mag.InfoHash.IsZero() {
		return Snapshot{}, errors.New("magnet sin infohash v1")
	}
	dir, err = m.validDir(dir)
	if err != nil {
		return Snapshot{}, err
	}
	id := idFor(mag.InfoHash)
	m.mu.Lock()
	defer m.mu.Unlock()
	if rec := m.records[id]; rec != nil {
		if rec.t != nil && infoReady(rec.t) == nil {
			_ = m.loadMetaIntoLocked(rec)
		}
		return m.snapshotLocked(rec), nil
	}
	spec, err := bt.TorrentSpecFromMagnetUri(strings.TrimSpace(uri))
	if err != nil {
		return Snapshot{}, fmt.Errorf("magnet inválido: %w", err)
	}
	impl, completion, closeFn, err := m.newStorageLocked(dir, mag.InfoHash)
	if err != nil {
		return Snapshot{}, err
	}
	spec.Storage = impl
	spec.DisallowDataDownload = false
	spec.DisallowDataUpload = !m.cfg.Seed
	t, isNew, err := m.client.AddTorrentSpec(spec)
	if err != nil || !isNew {
		closeFn()
		if err == nil && t != nil {
			return m.snapshotLocked(&record{id: id, ih: mag.InfoHash, t: t, dir: dir, addedAt: time.Now()}), nil
		}
		return Snapshot{}, fmt.Errorf("torrent: add magnet: %w", err)
	}
	rec := &record{
		id: id, ih: mag.InfoHash, magnet: strings.TrimSpace(uri), dir: dir,
		addedAt: time.Now(), seed: m.cfg.Seed, displayName: mag.DisplayName,
		t: t, storageImpl: impl, completion: completion,
	}
	t.SetMaxEstablishedConns(m.cfg.MaxPeers)
	applySelectionLocked(rec)
	applySeed(rec.t, rec.seed)
	m.records[id] = rec
	m.order = append(m.order, id)
	m.dirty = true
	_ = m.loadMetaIntoLocked(rec)
	m.saveLocked()
	return m.snapshotLocked(rec), nil
}

// AddTorrentFile adds a .torrent file from disk. The file is copied into the
// manager's metadata directory so the original upload can be temporary.
func (m *Manager) AddTorrentFile(ctx context.Context, path, dir string) (Snapshot, error) {
	if err := m.available(); err != nil {
		return Snapshot{}, err
	}
	mi, err := loadMetaFile(path)
	if err != nil {
		return Snapshot{}, err
	}
	info, err := mi.UnmarshalInfo()
	if err != nil {
		return Snapshot{}, fmt.Errorf("torrent corrupto: %w", err)
	}
	if err := validateInfo(&info); err != nil {
		return Snapshot{}, err
	}
	h := mi.HashInfoBytes()
	if h.IsZero() {
		return Snapshot{}, errors.New("torrent sin infohash")
	}
	dir, err = m.validDir(dir)
	if err != nil {
		return Snapshot{}, err
	}
	id := idFor(h)
	m.mu.Lock()
	defer m.mu.Unlock()
	if rec := m.records[id]; rec != nil {
		if rec.t != nil && infoReady(rec.t) == nil {
			if err := rec.t.SetInfoBytes(mi.InfoBytes); err == nil {
				applySelectionLocked(rec)
			}
		}
		rec.torrentFile = m.saveMetaLocked(id, mi)
		m.dirty = true
		return m.snapshotLocked(rec), nil
	}
	impl, completion, closeFn, err := m.newStorageLocked(dir, h)
	if err != nil {
		return Snapshot{}, err
	}
	spec := bt.TorrentSpecFromMetaInfo(mi)
	spec.Storage = impl
	spec.DisplayName = info.BestName()
	spec.DisallowDataUpload = !m.cfg.Seed
	t, isNew, err := m.client.AddTorrentSpec(spec)
	if err != nil || !isNew {
		closeFn()
		if err != nil {
			return Snapshot{}, fmt.Errorf("torrent: add file: %w", err)
		}
		return Snapshot{}, errors.New("torrent ya existe")
	}
	t.SetMaxEstablishedConns(m.cfg.MaxPeers)
	rec := &record{
		id: id, ih: h, dir: dir, addedAt: time.Now(), seed: m.cfg.Seed,
		displayName: spec.DisplayName, t: t, storageImpl: impl, completion: completion,
		infoChecked: true,
	}
	applySelectionLocked(rec)
	applySeed(rec.t, rec.seed)
	rec.torrentFile = m.saveMetaLocked(id, mi)
	m.records[id] = rec
	m.order = append(m.order, id)
	m.dirty = true
	m.saveLocked()
	return m.snapshotLocked(rec), nil
}

// Pause stops data transfer for one torrent.
func (m *Manager) Pause(id string) error {
	if err := m.available(); err != nil {
		return err
	}
	rec, err := m.find(id)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	rec.paused = true
	if rec.t != nil {
		rec.t.DisallowDataDownload()
		rec.t.DisallowDataUpload()
	}
	rec.speed = 0
	m.dirty = true
	return nil
}

// Resume restarts data transfer for one torrent.
func (m *Manager) Resume(id string) error {
	if err := m.available(); err != nil {
		return err
	}
	rec, err := m.find(id)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	rec.paused = false
	if rec.t != nil {
		rec.t.AllowDataDownload()
		applySelectionLocked(rec)
		applySeed(rec.t, rec.seed)
	}
	m.dirty = true
	return nil
}

// Remove drops a torrent and optionally deletes its downloaded data.
func (m *Manager) Remove(id string, deleteFiles bool) error {
	if err := m.available(); err != nil {
		return err
	}
	rec, err := m.find(id)
	if err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.records, rec.id)
	for i, x := range m.order {
		if x == rec.id {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
	name := ""
	if rec.t != nil {
		name = rec.t.Name()
		rec.t.Drop()
		rec.t = nil
	}
	rec.closeStorage()
	torrentFile := rec.torrentFile
	dir := rec.dir
	m.dirty = true
	m.saveLocked()
	m.mu.Unlock()
	m.trackerMu.Lock()
	delete(m.trackerStatus, rec.ih.HexString())
	m.trackerMu.Unlock()

	if torrentFile != "" {
		_ = os.Remove(torrentFile)
	}
	if deleteFiles {
		if name == "" {
			name = rec.ih.HexString()
		}
		for _, candidate := range []string{name, name + ".part", rec.ih.HexString(), rec.ih.HexString() + ".part"} {
			if target, ok := safeJoin(dir, candidate); ok {
				_ = os.RemoveAll(target)
			}
		}
		_ = os.RemoveAll(filepath.Join(m.completionDir(), rec.ih.HexString()))
	}
	return nil
}

// SetFiles updates the selected file set. A nil slice means all files; an
// empty non-nil slice means none.
func (m *Manager) SetFiles(id string, selected []string) (Snapshot, error) {
	if err := m.available(); err != nil {
		return Snapshot{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	rec := m.records[normalizeID(id)]
	if rec == nil || rec.t == nil || infoReady(rec.t) == nil {
		return Snapshot{}, errors.New("torrent metadata not ready")
	}
	valid := make(map[string]bool)
	for _, f := range rec.t.Files() {
		valid[f.DisplayPath()] = true
	}
	if selected == nil {
		rec.selected = nil
	} else {
		chosen := make(map[string]bool, len(selected))
		for _, path := range selected {
			if !valid[path] {
				return Snapshot{}, fmt.Errorf("archivo no encontrado en el torrent: %s", path)
			}
			chosen[path] = true
		}
		rec.selected = chosen
	}
	applySelectionLocked(rec)
	m.dirty = true
	m.saveLocked()
	return m.snapshotLocked(rec), nil
}

// SetSeed enables or disables uploading for one torrent.
func (m *Manager) SetSeed(id string, seed bool) (Snapshot, error) {
	if err := m.available(); err != nil {
		return Snapshot{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	rec := m.records[normalizeID(id)]
	if rec == nil {
		return Snapshot{}, errors.New("torrent not found")
	}
	rec.seed = seed
	applySeed(rec.t, seed)
	m.dirty = true
	m.saveLocked()
	return m.snapshotLocked(rec), nil
}

// List returns all torrents in insertion order.
func (m *Manager) List() []Snapshot {
	if m == nil || !m.cfg.Enabled {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Snapshot, 0, len(m.order))
	for _, id := range m.order {
		if rec := m.records[id]; rec != nil {
			out = append(out, m.snapshotLocked(rec))
		}
	}
	return out
}

// Get returns one torrent snapshot.
func (m *Manager) Get(id string) (Snapshot, error) {
	if err := m.available(); err != nil {
		return Snapshot{}, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	rec := m.records[normalizeID(id)]
	if rec == nil {
		return Snapshot{}, errors.New("torrent not found")
	}
	return m.snapshotLocked(rec), nil
}

// Files returns the files inside one torrent.
func (m *Manager) Files(id string) ([]FileSnapshot, error) {
	rec, err := m.find(id)
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if rec.t == nil || infoReady(rec.t) == nil {
		return []FileSnapshot{}, nil
	}
	files := rec.t.Files()
	out := make([]FileSnapshot, 0, len(files))
	for _, f := range files {
		path := f.DisplayPath()
		selected := rec.selected == nil || rec.selected[path]
		states := f.State()
		doneParts := 0
		var partMap []int
		if len(states) <= maxFilePieceMap {
			partMap = make([]int, len(states))
		}
		for i, st := range states {
			if st.Ok && st.Complete {
				doneParts++
			}
			if partMap != nil {
				switch {
				case st.Ok && st.Complete:
					partMap[i] = 1
				case st.Partial || st.Hashing || st.QueuedForHash:
					partMap[i] = 2
				}
			}
		}
		out = append(out, FileSnapshot{
			Name: path, Path: path, Size: uint64(max64(f.Length(), 0)),
			Done: uint64(max64(f.BytesCompleted(), 0)), Selected: selected,
			Priority: fmt.Sprint(f.Priority()), Parts: len(states), PartsDone: doneParts,
			PartsMap: partMap,
		})
	}
	return out, nil
}

// Peers returns the connected peers of one torrent.
func (m *Manager) Peers(id string) ([]PeerSnapshot, error) {
	rec, err := m.find(id)
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if rec.t == nil {
		return []PeerSnapshot{}, nil
	}
	conns := rec.t.PeerConns()
	out := make([]PeerSnapshot, 0, len(conns))
	for _, pc := range conns {
		client := ""
		if v := pc.PeerClientName.Load(); v != nil {
			client, _ = v.(string)
		}
		pieces := 0
		if bm := pc.PeerPieces(); bm != nil {
			pieces = int(bm.GetCardinality())
		}
		progress := 0.0
		if n := rec.t.NumPieces(); n > 0 {
			progress = float64(pieces) / float64(n)
		}
		out = append(out, PeerSnapshot{
			Addr: pc.RemoteAddr.String(), Client: client, Progress: progress,
			Pieces: pieces, DownloadRate: uint64(max64(int64(pc.DownloadRate()), 0)),
			UploadRate: uint64(max64(int64(pc.Stats().LastWriteUploadRate), 0)),
			Encrypted:  false,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Addr < out[j].Addr })
	return out, nil
}

// Trackers returns the tracker URLs declared by a torrent.
func (m *Manager) Trackers(id string) ([]TrackerSnapshot, error) {
	rec, err := m.find(id)
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if rec.t == nil {
		return []TrackerSnapshot{}, nil
	}
	mi := rec.t.Metainfo()
	lists := mi.UpvertedAnnounceList()
	ih := rec.ih.HexString()
	out := make([]TrackerSnapshot, 0)
	seen := map[string]bool{}
	add := func(tier int, u string) {
		if u == "" || seen[u] {
			return
		}
		seen[u] = true
		state := m.trackerSnapshot(ih, u)
		out = append(out, TrackerSnapshot{
			URL: u, Tier: tier, Status: state.status, Error: state.err,
			Peers: state.peers, Seeders: state.seeders, Leechers: state.leechers,
			LastResponse: state.last,
		})
	}
	for tier, urls := range lists {
		for _, u := range urls {
			add(tier, u)
		}
	}
	for _, u := range rec.extraTrackers {
		add(len(lists), u)
	}
	return out, nil
}

func (m *Manager) available() error {
	if m == nil {
		return errors.New("torrent no disponible")
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.cfg.Enabled {
		return errors.New("torrent está desactivado; actívalo en Ajustes y reinicia el daemon")
	}
	if m.client == nil || m.closed {
		return errors.New("torrent no iniciado")
	}
	return nil
}

func (m *Manager) find(id string) (*record, error) {
	if m == nil {
		return nil, errors.New("torrent no disponible")
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	rec := m.records[normalizeID(id)]
	if rec == nil {
		return nil, errors.New("torrent not found")
	}
	return rec, nil
}

func normalizeID(id string) string {
	id = strings.TrimSpace(id)
	id = strings.TrimPrefix(id, "torrent:")
	return "torrent:" + strings.ToLower(id)
}

func idFor(h metainfo.Hash) string { return "torrent:" + h.HexString() }

func (m *Manager) validDir(dir string) (string, error) {
	base, err := filepath.Abs(m.cfg.DownloadDir)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(dir) == "" {
		dir = base
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(base, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", errors.New("la carpeta de destino debe estar dentro de la carpeta de torrents")
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return "", fmt.Errorf("torrent: create download dir: %w", err)
	}
	return abs, nil
}

func (m *Manager) metaDir() string       { return filepath.Join(m.cfg.DataDir, "torrents") }
func (m *Manager) completionDir() string { return filepath.Join(m.cfg.DataDir, "torrent-completion") }

func (m *Manager) newStorageLocked(dir string, h metainfo.Hash) (storage.ClientImplCloser, storage.PieceCompletion, func(), error) {
	completion, err := storage.NewBoltPieceCompletion(filepath.Join(m.completionDir(), h.HexString()))
	if err != nil {
		completion = storage.NewMapPieceCompletion()
	}
	// Use the classic pread/pwrite storage instead of mmap. The mmap backend
	// maps every torrent file into the process address space, so seeding a few
	// large files (multi-GB MKVs) makes RSS/htop show several GB of file-backed
	// pages even though they are only reclaimable page cache.
	impl := storage.NewFileOpts(storage.NewFileClientOpts{
		ClientBaseDir:   dir,
		PieceCompletion: completion,
		DisableMmap:     true,
	})
	closeFn := func() {
		_ = impl.Close()
		_ = completion.Close()
	}
	return impl, completion, closeFn, nil
}

func (m *Manager) saveMetaLocked(id string, mi *metainfo.MetaInfo) string {
	path := filepath.Join(m.metaDir(), strings.TrimPrefix(id, "torrent:")+".torrent")
	tmp, err := os.CreateTemp(m.metaDir(), ".torrent-*.tmp")
	if err != nil {
		m.log.Warn("cannot create torrent metadata", "err", err)
		return ""
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return ""
	}
	if err := mi.Write(tmp); err != nil {
		tmp.Close()
		return ""
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return ""
	}
	if err := tmp.Close(); err != nil {
		return ""
	}
	if err := os.Rename(name, path); err != nil {
		m.log.Warn("cannot save torrent metadata", "err", err)
		return ""
	}
	return path
}

func (m *Manager) loadMetaIntoLocked(rec *record) error {
	if rec.t == nil {
		return nil
	}
	path := rec.torrentFile
	if path == "" {
		path = filepath.Join(m.metaDir(), rec.ih.HexString()+".torrent")
	}
	mi, err := metainfo.LoadFromFile(path)
	if err != nil {
		return err
	}
	if err := rec.t.SetInfoBytes(mi.InfoBytes); err != nil {
		return err
	}
	rec.torrentFile = path
	return nil
}

func (m *Manager) snapshotLocked(rec *record) Snapshot {
	s := Snapshot{
		ID: rec.id, Hash: rec.ih.HexString(), Network: Network, Name: rec.displayName,
		State: StateQueued, Dir: rec.dir, AddedAt: rec.addedAt, Paused: rec.paused,
		Seeding: rec.seed, Error: rec.err, Speed: rec.speed, UploadSpeed: rec.uploadSpeed, Ratio: 0,
		SpeedHistory: append([]SpeedPoint(nil), rec.history...), Safety: rec.safety,
	}
	if s.Name == "" {
		s.Name = rec.ih.HexString()
	}
	if rec.t == nil {
		if rec.paused {
			s.State = StatePaused
		}
		if s.Error != "" {
			s.State = StateError
		}
		return s
	}
	info := infoReady(rec.t)
	if rec.err != "" {
		s.State = StateError
	} else if rec.paused {
		s.State = StatePaused
	} else if info == nil {
		s.State = StateFetchingMetadata
	}
	if info != nil {
		s.Size, s.Done = selectedProgress(rec)
		s.Name = rec.t.Name()
		s.Path = filepath.Join(rec.dir, rec.t.Name())
		s.Parts = rec.t.NumPieces()
		s.PartsDone, s.PartsMap = pieceStateMap(rec.t)
		s.Files = len(rec.t.Files())
		if s.Done >= s.Size && s.Size > 0 {
			s.State = StateComplete
		} else if s.State == StateQueued || s.State == StateFetchingMetadata {
			if s.Done > 0 || len(rec.t.PeerConns()) > 0 {
				s.State = StateDownloading
			}
		}
	}
	if s.State == StateQueued && s.Done > 0 {
		s.State = StateDownloading
	}
	stats := rec.t.Stats()
	written := stats.BytesWrittenData
	s.Uploaded = uint64(max64(written.Int64(), 0))
	if s.Done > 0 {
		s.Ratio = float64(s.Uploaded) / float64(s.Done)
	}
	conns := rec.t.PeerConns()
	s.Peers = len(conns)
	s.Sources = len(rec.t.KnownSwarm())
	if s.Sources < s.Peers {
		s.Sources = s.Peers
	}
	if info != nil {
		want := rec.t.NumPieces()
		for _, pc := range conns {
			if bm := pc.PeerPieces(); bm != nil && int(bm.GetCardinality()) >= want {
				s.Seeds++
			}
		}
	}
	return s
}

func pieceStateMap(t *bt.Torrent) (int, []int) {
	total := t.NumPieces()
	if total <= 0 {
		return 0, nil
	}
	runs := t.PieceStateRuns()
	done := 0
	for _, run := range runs {
		if run.Ok && run.Complete {
			done += run.Length
		}
	}
	if total > maxPieceMap {
		return done, nil
	}
	out := make([]int, total)
	idx := 0
	for _, run := range runs {
		for i := 0; i < run.Length && idx < total; i++ {
			switch {
			case run.Ok && run.Complete:
				out[idx] = 1
			case run.Partial || run.Hashing || run.QueuedForHash:
				out[idx] = 2
			}
			idx++
		}
	}
	return done, out
}

func (m *Manager) loop(ctx context.Context) {
	defer m.wg.Done()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	trackerTick := time.NewTicker(15 * time.Second)
	defer trackerTick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-trackerTick.C:
			m.pollTrackers(ctx)
		case <-t.C:
			m.mu.Lock()
			if m.closed || m.client == nil {
				m.mu.Unlock()
				return
			}
			m.refreshLocked()
			if m.dirty {
				m.saveLocked()
				m.dirty = false
			}
			m.mu.Unlock()
		}
	}
}

func (m *Manager) requestSafetyLocked(rec *record) {
	if m.safety == nil || rec.safetyPending || rec.ih.IsZero() {
		return
	}
	rec.safetyPending = true
	id, hash := rec.id, rec.ih.HexString()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		rep := m.safety.LookupTorrent(ctx, hash)
		m.mu.Lock()
		defer m.mu.Unlock()
		if cur := m.records[id]; cur != nil {
			cur.safetyPending = false
			cur.safetyRemote = rep
			cur.safety = safety.Merge(cur.safetyLocal, rep)
		}
	}()
}

func (m *Manager) refreshLocked() {
	now := time.Now()
	for _, rec := range m.records {
		if rec.t == nil {
			continue
		}
		if info := infoReady(rec.t); info != nil && !rec.infoChecked {
			if err := validateInfo(info); err != nil {
				rec.err = err.Error()
				m.log.Warn("invalid torrent metadata", "id", rec.id, "err", err)
				rec.t.Drop()
				rec.t = nil
				rec.closeStorage()
				m.dirty = true
				continue
			}
			rec.infoChecked = true
			applySelectionLocked(rec)
			applySeed(rec.t, rec.seed)
			rec.displayName = rec.t.Name()
			if rec.torrentFile == "" {
				mi := rec.t.Metainfo()
				rec.torrentFile = m.saveMetaLocked(rec.id, &mi)
				m.dirty = true
			}
		}
		if infoReady(rec.t) != nil && !rec.safetyChecked {
			rec.safetyChecked = true
			files := rec.t.Files()
			list := make([]safety.TorrentFile, 0, len(files))
			for _, f := range files {
				list = append(list, safety.TorrentFile{Path: f.DisplayPath(), Size: f.Length()})
			}
			rec.safetyLocal = safety.AnalyzeTorrent(rec.t.Name(), list)
			rec.safety = safety.Merge(rec.safetyLocal, rec.safetyRemote)
		}
		if infoReady(rec.t) != nil && rec.safetyRemote == nil && !rec.safetyPending && m.safety != nil {
			m.requestSafetyLocked(rec)
		}
		_, done := selectedProgress(rec)
		written := rec.t.Stats().BytesWrittenData
		up := written.Int64()
		if !rec.lastSample.IsZero() {
			dt := now.Sub(rec.lastSample).Seconds()
			if dt > 0 {
				if done >= rec.lastDone {
					rec.speed = uint64(float64(done-rec.lastDone) / dt)
				}
				if up >= rec.lastUploaded {
					rec.uploadSpeed = uint64(float64(up-rec.lastUploaded) / dt)
				}
			}
		}
		rec.lastDone, rec.lastUploaded, rec.lastSample = done, up, now
		rec.history = append(rec.history, SpeedPoint{At: now, Download: rec.speed, Upload: rec.uploadSpeed})
		if len(rec.history) > maxSpeedHistory {
			rec.history = append([]SpeedPoint(nil), rec.history[len(rec.history)-maxSpeedHistory:]...)
		}
	}
}

func (m *Manager) loadStateLocked() {
	data, err := os.ReadFile(m.cfg.StatePath)
	if err != nil {
		if !os.IsNotExist(err) {
			m.log.Warn("cannot read torrent state", "err", err)
		}
		return
	}
	var st persistedState
	if err := json.Unmarshal(data, &st); err != nil {
		m.log.Warn("cannot decode torrent state", "err", err)
		return
	}
	for _, e := range st.Torrents {
		var (
			snap Snapshot
			err  error
		)
		if e.TorrentFile != "" {
			snap, err = m.addRestoredFileLocked(e)
			if err != nil && e.Magnet != "" {
				snap, err = m.addRestoredMagnetLocked(e)
			}
		} else if e.Magnet != "" {
			snap, err = m.addRestoredMagnetLocked(e)
		}
		if err != nil {
			m.log.Warn("cannot restore torrent", "id", e.ID, "err", err)
			continue
		}
		if e.Paused {
			rec := m.records[snap.ID]
			if rec != nil {
				rec.paused = true
				if rec.t != nil {
					rec.t.DisallowDataDownload()
					rec.t.DisallowDataUpload()
				}
			}
		}
	}
}

func (m *Manager) addRestoredMagnetLocked(e persistedEntry) (Snapshot, error) {
	mag, err := metainfo.ParseMagnetUri(e.Magnet)
	if err != nil || mag.InfoHash.IsZero() {
		return Snapshot{}, errors.New("invalid persisted magnet")
	}
	h := mag.InfoHash
	dir, err := m.validDir(e.Dir)
	if err != nil {
		return Snapshot{}, err
	}
	id := idFor(h)
	if rec := m.records[id]; rec != nil {
		return m.snapshotLocked(rec), nil
	}
	spec, err := bt.TorrentSpecFromMagnetUri(e.Magnet)
	if err != nil {
		return Snapshot{}, err
	}
	impl, completion, closeFn, err := m.newStorageLocked(dir, h)
	if err != nil {
		return Snapshot{}, err
	}
	spec.Storage = impl
	spec.DisallowDataDownload = e.Paused
	spec.DisallowDataUpload = !e.Seed
	t, isNew, err := m.client.AddTorrentSpec(spec)
	if err != nil || !isNew {
		closeFn()
		return Snapshot{}, err
	}
	t.SetMaxEstablishedConns(m.cfg.MaxPeers)
	rec := &record{
		id: id, ih: h, magnet: e.Magnet, torrentFile: e.TorrentFile, dir: dir,
		addedAt: e.AddedAt, seed: e.Seed, displayName: mag.DisplayName, t: t,
		storageImpl: impl, completion: completion,
	}
	rec.extraTrackers = append([]string(nil), e.ExtraTrackers...)
	if len(rec.extraTrackers) > 0 {
		t.AddTrackers([][]string{rec.extraTrackers})
	}
	rec.applyStoredSelection(e)
	applySelectionLocked(rec)
	applySeed(rec.t, rec.seed)
	m.records[id] = rec
	m.order = append(m.order, id)
	return m.snapshotLocked(rec), nil
}

func (m *Manager) addRestoredFileLocked(e persistedEntry) (Snapshot, error) {
	mi, err := loadMetaFile(e.TorrentFile)
	if err != nil {
		return Snapshot{}, err
	}
	info, err := mi.UnmarshalInfo()
	if err != nil {
		return Snapshot{}, err
	}
	if err := validateInfo(&info); err != nil {
		return Snapshot{}, err
	}
	h := mi.HashInfoBytes()
	dir, err := m.validDir(e.Dir)
	if err != nil {
		return Snapshot{}, err
	}
	id := idFor(h)
	if rec := m.records[id]; rec != nil {
		return m.snapshotLocked(rec), nil
	}
	impl, completion, closeFn, err := m.newStorageLocked(dir, h)
	if err != nil {
		return Snapshot{}, err
	}
	spec := bt.TorrentSpecFromMetaInfo(mi)
	spec.Storage = impl
	spec.DisplayName = info.BestName()
	spec.DisallowDataDownload = e.Paused
	spec.DisallowDataUpload = !e.Seed
	t, isNew, err := m.client.AddTorrentSpec(spec)
	if err != nil || !isNew {
		closeFn()
		return Snapshot{}, err
	}
	t.SetMaxEstablishedConns(m.cfg.MaxPeers)
	rec := &record{
		id: id, ih: h, torrentFile: e.TorrentFile, dir: dir, addedAt: e.AddedAt,
		seed: e.Seed, displayName: spec.DisplayName, t: t, infoChecked: true,
		storageImpl: impl, completion: completion,
	}
	rec.extraTrackers = append([]string(nil), e.ExtraTrackers...)
	if len(rec.extraTrackers) > 0 {
		t.AddTrackers([][]string{rec.extraTrackers})
	}
	rec.applyStoredSelection(e)
	applySelectionLocked(rec)
	applySeed(rec.t, rec.seed)
	m.records[id] = rec
	m.order = append(m.order, id)
	return m.snapshotLocked(rec), nil
}

func (m *Manager) saveLocked() {
	st := persistedState{Version: stateVersion}
	for _, id := range m.order {
		rec := m.records[id]
		if rec == nil {
			continue
		}
		entry := persistedEntry{
			ID: rec.id, Magnet: rec.magnet, TorrentFile: rec.torrentFile, Dir: rec.dir,
			Paused: rec.paused, Seed: rec.seed, AddedAt: rec.addedAt,
			SelectionSet: rec.selected != nil, ExtraTrackers: append([]string(nil), rec.extraTrackers...),
		}
		if rec.selected != nil {
			for path, on := range rec.selected {
				if on {
					entry.Selected = append(entry.Selected, path)
				}
			}
			sort.Strings(entry.Selected)
		}
		st.Torrents = append(st.Torrents, entry)
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(m.cfg.StatePath), 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(m.cfg.StatePath), ".torrents-*.tmp")
	if err != nil {
		return
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return
	}
	if err := tmp.Close(); err != nil {
		return
	}
	_ = os.Rename(name, m.cfg.StatePath)
}

func (rec *record) closeStorage() {
	if rec.storageImpl != nil {
		_ = rec.storageImpl.Close()
		rec.storageImpl = nil
	}
	if rec.completion != nil {
		_ = rec.completion.Close()
		rec.completion = nil
	}
}

func loadMetaFile(path string) (*metainfo.MetaInfo, error) {
	if fi, err := os.Lstat(path); err != nil {
		return nil, err
	} else if fi.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("no se aceptan enlaces simbólicos como .torrent")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxTorrentFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxTorrentFileSize {
		return nil, errors.New("el .torrent supera 10 MB")
	}
	mi, err := metainfo.Load(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("torrent corrupto: %w", err)
	}
	return mi, nil
}

func validateInfo(info *metainfo.Info) error {
	if info == nil {
		return errors.New("torrent sin metadatos")
	}
	if info.PieceLength <= 0 {
		return errors.New("torrent con tamaño de pieza inválido")
	}
	if err := validatePathPart(info.Name); err != nil {
		return err
	}
	if info.TotalLength() < 0 {
		return errors.New("torrent con tamaño inválido")
	}
	if info.NumPieces() > 1_000_000 {
		return errors.New("torrent con demasiadas piezas")
	}
	if !info.IsDir() {
		return nil
	}
	files := info.UpvertedFiles()
	if len(files) == 0 || len(files) > maxTorrentFiles {
		return fmt.Errorf("torrent con número de archivos inválido (%d)", len(files))
	}
	for _, f := range files {
		path := f.BestPath()
		if len(path) == 0 {
			return errors.New("torrent con archivo sin nombre")
		}
		for _, part := range path {
			if err := validatePathPart(part); err != nil {
				return err
			}
		}
	}
	return nil
}

func validatePathPart(part string) error {
	if part == "" || part == "." || part == ".." {
		return errors.New("torrent contiene una ruta no válida")
	}
	if strings.ContainsAny(part, `/\`) {
		return errors.New("torrent contiene separadores en un nombre de archivo")
	}
	for _, r := range part {
		if r < 0x20 || r == 0x7f {
			return errors.New("torrent contiene caracteres de control")
		}
	}
	return nil
}

func safeJoin(base, name string) (string, bool) {
	if strings.TrimSpace(name) == "" || filepath.IsAbs(name) {
		return "", false
	}
	baseAbs, err := filepath.Abs(base)
	if err != nil {
		return "", false
	}
	joined, err := filepath.Abs(filepath.Join(baseAbs, name))
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(baseAbs, joined)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return joined, true
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func loadIPBlocklist(path string) (iplist.Ranger, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var r io.Reader = f
	if strings.HasSuffix(strings.ToLower(path), ".gz") {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return nil, err
		}
		defer gz.Close()
		r = gz
	}
	return iplist.NewFromReader(r)
}

func selectedProgress(rec *record) (uint64, uint64) {
	if infoReady(rec.t) == nil {
		return 0, 0
	}
	var size, done uint64
	for _, f := range rec.t.Files() {
		path := f.DisplayPath()
		if rec.selected != nil && !rec.selected[path] {
			continue
		}
		length := uint64(max64(f.Length(), 0))
		complete := uint64(max64(f.BytesCompleted(), 0))
		if complete > length {
			complete = length
		}
		size += length
		done += complete
	}
	return size, done
}

func applySelectionLocked(rec *record) {
	if infoReady(rec.t) == nil {
		return
	}
	if rec.selected == nil {
		selectAll(rec.t)
		return
	}
	for _, f := range rec.t.Files() {
		if rec.selected[f.DisplayPath()] {
			f.Download()
		} else {
			f.SetPriority(bt.PiecePriorityNone)
		}
	}
}

func applySeed(t *bt.Torrent, seed bool) {
	if t == nil {
		return
	}
	if seed {
		t.AllowDataUpload()
	} else {
		t.DisallowDataUpload()
	}
}

func (rec *record) applyStoredSelection(e persistedEntry) {
	if !e.SelectionSet {
		return
	}
	rec.selected = make(map[string]bool, len(e.Selected))
	for _, path := range e.Selected {
		rec.selected[path] = true
	}
}

func (m *Manager) onStatusUpdated(ev bt.StatusUpdatedEvent) {
	url := strings.TrimSpace(ev.Url)
	ih := strings.ToLower(strings.TrimSpace(ev.InfoHash))
	if url == "" || ih == "" {
		return
	}
	m.trackerMu.Lock()
	defer m.trackerMu.Unlock()
	byURL := m.trackerStatus[ih]
	if byURL == nil {
		byURL = make(map[string]trackerState)
		m.trackerStatus[ih] = byURL
	}
	st := byURL[url]
	switch ev.Event {
	case bt.TrackerAnnounceSuccessful:
		st.status = "ok"
		st.err = ""
		st.last = time.Now()
	case bt.TrackerAnnounceError:
		st.status = "error"
		if ev.Error != nil {
			st.err = ev.Error.Error()
		}
		st.last = time.Now()
	case bt.TrackerConnected:
		if st.status == "" {
			st.status = "announcing"
		}
	case bt.TrackerDisconnected:
		if st.status != "ok" && st.status != "error" {
			st.status = "disconnected"
		}
	}
	byURL[url] = st
}

type trackerJob struct {
	ih         metainfo.Hash
	url        string
	peerID     bt.PeerID
	port       int
	downloaded int64
	uploaded   int64
	left       int64
}

func (m *Manager) pollTrackers(ctx context.Context) {
	m.mu.RLock()
	if m.client == nil {
		m.mu.RUnlock()
		return
	}
	peerID := m.client.PeerID()
	port := m.client.LocalPort()
	var jobs []trackerJob
	for _, rec := range m.records {
		if infoReady(rec.t) == nil {
			continue
		}
		stats := rec.t.Stats()
		written := stats.BytesWrittenData
		downloaded := rec.t.BytesCompleted()
		left := rec.t.Length() - downloaded
		if left < 0 {
			left = 0
		}
		ih := rec.ih
		mi := rec.t.Metainfo()
		for _, urls := range mi.UpvertedAnnounceList() {
			for _, u := range urls {
				if !m.shouldAnnounce(ih.HexString(), u) {
					continue
				}
				jobs = append(jobs, trackerJob{
					ih: ih, url: u, peerID: peerID, port: port,
					downloaded: downloaded, uploaded: written.Int64(), left: left,
				})
			}
		}
	}
	m.mu.RUnlock()
	for _, job := range jobs {
		job := job
		m.trackerWG.Add(1)
		go func() {
			defer m.trackerWG.Done()
			m.announceTracker(ctx, job)
		}()
	}
}

func (m *Manager) shouldAnnounce(infoHash, url string) bool {
	m.trackerMu.Lock()
	defer m.trackerMu.Unlock()
	key := strings.ToLower(infoHash) + "|" + url
	if m.trackerInflight[key] {
		return false
	}
	st := m.trackerStatus[strings.ToLower(infoHash)][url]
	if !st.last.IsZero() {
		switch st.status {
		case "ok":
			wait := st.interval
			if wait < 10*time.Minute {
				wait = 10 * time.Minute
			}
			if time.Since(st.last) < wait {
				return false
			}
		case "announcing":
			if time.Since(st.last) < 30*time.Second {
				return false
			}
		case "error":
			// Back off failed trackers exponentially instead of hammering
			// them every 15 seconds (which can get the client rate-limited).
			n := st.failures
			if n < 1 {
				n = 1
			}
			wait := 15 * time.Second
			for i := 1; i < n && wait < 30*time.Minute; i++ {
				wait *= 2
			}
			if wait > 30*time.Minute {
				wait = 30 * time.Minute
			}
			if time.Since(st.last) < wait {
				return false
			}
		}
	}
	m.trackerInflight[key] = true
	byURL := m.trackerStatus[strings.ToLower(infoHash)]
	if byURL == nil {
		byURL = make(map[string]trackerState)
		m.trackerStatus[strings.ToLower(infoHash)] = byURL
	}
	st.status = "announcing"
	st.last = time.Now()
	byURL[url] = st
	return true
}

func (m *Manager) announceTracker(ctx context.Context, job trackerJob) {
	key := strings.ToLower(job.ih.HexString()) + "|" + job.url
	defer func() {
		m.trackerMu.Lock()
		delete(m.trackerInflight, key)
		m.trackerMu.Unlock()
	}()
	client, err := tracker.NewClient(job.url, tracker.NewClientOpts{Slogger: m.log})
	if err != nil {
		m.setTrackerError(job.ih.HexString(), job.url, err)
		return
	}
	defer client.Close()
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := client.Announce(runCtx, tracker.AnnounceRequest{
		InfoHash: job.ih, PeerId: job.peerID, Port: uint16(job.port),
		Downloaded: job.downloaded, Uploaded: job.uploaded, Left: job.left,
		Event: tracker.None, NumWant: 50,
	}, tracker.AnnounceOpt{})
	if err != nil {
		m.setTrackerError(job.ih.HexString(), job.url, err)
		return
	}
	m.trackerMu.Lock()
	defer m.trackerMu.Unlock()
	byURL := m.trackerStatus[strings.ToLower(job.ih.HexString())]
	if byURL == nil {
		byURL = make(map[string]trackerState)
		m.trackerStatus[strings.ToLower(job.ih.HexString())] = byURL
	}
	interval := time.Duration(res.Interval) * time.Second
	if interval <= 0 {
		interval = 30 * time.Minute
	}
	byURL[job.url] = trackerState{
		status: "ok", last: time.Now(), peers: len(res.Peers),
		seeders: int(res.Seeders), leechers: int(res.Leechers),
		interval: interval,
	}
}

func (m *Manager) setTrackerError(infoHash, url string, err error) {
	m.trackerMu.Lock()
	defer m.trackerMu.Unlock()
	byURL := m.trackerStatus[strings.ToLower(infoHash)]
	if byURL == nil {
		byURL = make(map[string]trackerState)
		m.trackerStatus[strings.ToLower(infoHash)] = byURL
	}
	st := byURL[url]
	st.status = "error"
	st.err = err.Error()
	st.last = time.Now()
	st.failures++
	byURL[url] = st
}

func (m *Manager) trackerSnapshot(infoHash, url string) trackerState {
	m.trackerMu.Lock()
	defer m.trackerMu.Unlock()
	if byURL := m.trackerStatus[strings.ToLower(infoHash)]; byURL != nil {
		if st, ok := byURL[url]; ok {
			if st.status == "" {
				st.status = "unknown"
			}
			return st
		}
	}
	return trackerState{status: "unknown"}
}

func selectAll(t *bt.Torrent) {
	if infoReady(t) == nil {
		return
	}
	t.DownloadAll()
	for _, f := range t.Files() {
		f.Download()
	}
}

// infoReady reports whether the torrent metadata is fully installed. Reading
// Length/Pieces/Files before GotInfo closes races with anacrolix's metadata
// writer, so every read path goes through this helper.
func infoReady(t *bt.Torrent) *metainfo.Info {
	if t == nil {
		return nil
	}
	select {
	case <-t.GotInfo():
		return t.Info()
	default:
		return nil
	}
}
