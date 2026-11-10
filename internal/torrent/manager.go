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
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	bt "github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/iplist"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

const (
	stateVersion       = 1
	maxTorrentFileSize = 10 << 20
	maxTorrentFiles    = 10000
	maxPieceMap        = 4000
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
}

type record struct {
	id          string
	ih          metainfo.Hash
	magnet      string
	torrentFile string
	dir         string
	addedAt     time.Time
	paused      bool
	seed        bool
	displayName string
	err         string
	infoChecked bool

	t            *bt.Torrent
	storageImpl  storage.ClientImplCloser
	completion   storage.PieceCompletion
	lastDone     int64
	lastUploaded int64
	lastSample   time.Time
	speed        uint64
	uploadSpeed  uint64
}

type persistedState struct {
	Version  int              `json:"version"`
	Torrents []persistedEntry `json:"torrents"`
}

type persistedEntry struct {
	ID          string    `json:"id"`
	Magnet      string    `json:"magnet,omitempty"`
	TorrentFile string    `json:"torrent_file,omitempty"`
	Dir         string    `json:"dir"`
	Paused      bool      `json:"paused,omitempty"`
	Seed        bool      `json:"seed,omitempty"`
	AddedAt     time.Time `json:"added_at"`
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
		cfg:     cfg,
		log:     cfg.Logger,
		records: make(map[string]*record),
	}
}

// Enabled reports whether torrent support was enabled by configuration.
func (m *Manager) Enabled() bool { return m != nil && m.cfg.Enabled }

// Start initializes the BitTorrent client and restores persisted torrents.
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
	cfg.NoDHT = !m.cfg.DHT
	cfg.DisablePEX = !m.cfg.PEX
	cfg.DisableUTP = !m.cfg.UTP
	cfg.Seed = m.cfg.Seed
	cfg.NoUpload = !m.cfg.Seed
	cfg.ExtendedHandshakeClientVersion = m.cfg.ClientVersion
	cfg.EstablishedConnsPerTorrent = m.cfg.MaxPeers
	cfg.Slogger = m.log
	cfg.NoDefaultPortForwarding = true
	if m.cfg.IPFilterPath != "" {
		if list, err := loadIPBlocklist(m.cfg.IPFilterPath); err != nil {
			m.log.Warn("cannot load torrent IP blocklist", "path", m.cfg.IPFilterPath, "err", err)
		} else {
			cfg.IPBlocklist = list
		}
	}
	if m.cfg.DownloadKBps > 0 || m.cfg.UploadKBps > 0 {
		cfg = applyRateLimits(cfg, m.cfg.DownloadKBps, m.cfg.UploadKBps)
	}
	cl, err := bt.NewClient(cfg)
	if err != nil {
		m.mu.Unlock()
		return fmt.Errorf("torrent: start client: %w", err)
	}
	m.client = cl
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
	selectAll(t)
	t.DisallowDataUpload()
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
				rec.t.DownloadAll()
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
	selectAll(t)
	t.DisallowDataUpload()
	rec := &record{
		id: id, ih: h, dir: dir, addedAt: time.Now(), seed: m.cfg.Seed,
		displayName: spec.DisplayName, t: t, storageImpl: impl, completion: completion,
		infoChecked: true,
	}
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
		selectAll(rec.t)
		if rec.seed || m.cfg.Seed {
			rec.t.AllowDataUpload()
		} else {
			rec.t.DisallowDataUpload()
		}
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
		out = append(out, FileSnapshot{
			Name: f.DisplayPath(), Path: f.DisplayPath(), Size: uint64(max64(f.Length(), 0)),
			Done: uint64(max64(f.BytesCompleted(), 0)), Selected: f.Priority() != bt.PiecePriorityNone,
			Priority: fmt.Sprint(f.Priority()),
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
	out := make([]TrackerSnapshot, 0)
	for tier, urls := range lists {
		for _, u := range urls {
			out = append(out, TrackerSnapshot{URL: u, Tier: tier, Status: "unknown"})
		}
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
	impl := storage.NewFileWithCompletion(dir, completion)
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
	selectAll(rec.t)
	return nil
}

func (m *Manager) snapshotLocked(rec *record) Snapshot {
	s := Snapshot{
		ID: rec.id, Hash: rec.ih.HexString(), Network: Network, Name: rec.displayName,
		State: StateQueued, Dir: rec.dir, AddedAt: rec.addedAt, Paused: rec.paused,
		Seeding: rec.seed, Error: rec.err, Speed: rec.speed, UploadSpeed: rec.uploadSpeed, Ratio: 0,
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
	s.Size = uint64(max64(rec.t.Length(), 0))
	s.Done = uint64(max64(rec.t.BytesCompleted(), 0))
	if info != nil {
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
	for {
		select {
		case <-ctx.Done():
			return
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
			selectAll(rec.t)
			rec.displayName = rec.t.Name()
			if rec.torrentFile == "" {
				mi := rec.t.Metainfo()
				rec.torrentFile = m.saveMetaLocked(rec.id, &mi)
				m.dirty = true
			}
		}
		done := rec.t.BytesCompleted()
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
	selectAll(t)
	rec := &record{
		id: id, ih: h, magnet: e.Magnet, torrentFile: e.TorrentFile, dir: dir,
		addedAt: e.AddedAt, seed: e.Seed, displayName: mag.DisplayName, t: t,
		storageImpl: impl, completion: completion,
	}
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
	selectAll(t)
	rec := &record{
		id: id, ih: h, torrentFile: e.TorrentFile, dir: dir, addedAt: e.AddedAt,
		seed: e.Seed, displayName: spec.DisplayName, t: t, infoChecked: true,
		storageImpl: impl, completion: completion,
	}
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
		st.Torrents = append(st.Torrents, persistedEntry{
			ID: rec.id, Magnet: rec.magnet, TorrentFile: rec.torrentFile, Dir: rec.dir,
			Paused: rec.paused, Seed: rec.seed, AddedAt: rec.addedAt,
		})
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
