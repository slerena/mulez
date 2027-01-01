package engine

import (
	"errors"
	"net"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"mulez/internal/hash"
)

// UploadSnapshot is one active upload slot.
type UploadSnapshot struct {
	Peer      string    `json:"peer"`
	Hash      string    `json:"hash"`
	Name      string    `json:"name"`
	Network   string    `json:"network,omitempty"`
	Bytes     uint64    `json:"bytes"`
	Speed     uint64    `json:"speed"`
	StartedAt time.Time `json:"started_at"`
}

// SharedFile is one completed file exposed to peers.
type SharedFile struct {
	Hash        string   `json:"hash"`
	Name        string   `json:"name"`
	Source      string   `json:"source,omitempty"`
	Network     string   `json:"network,omitempty"`
	Size        uint64   `json:"size"`
	Path        string   `json:"path,omitempty"`
	Paused      bool     `json:"paused"`
	Uploaded    uint64   `json:"uploaded"`
	UploadSpeed uint64   `json:"upload_speed"`
	UploadPeers int      `json:"upload_peers"`
	Peers       []string `json:"peers,omitempty"`
}

// SharingSnapshot is the public state of our upload side.
type SharingSnapshot struct {
	Enabled     bool             `json:"enabled"`
	Files       []SharedFile     `json:"files"`
	Scan        ShareScanStatus  `json:"scan"`
	Uploads     []UploadSnapshot `json:"uploads"`
	Uploaded    uint64           `json:"uploaded"`
	UploadSpeed uint64           `json:"upload_speed"`
}

type uploadSession struct {
	conn      net.Conn
	peer      string
	user      hash.Hash
	hash      hash.Hash
	name      string
	started   time.Time
	bytes     uint64
	lastBytes uint64
	lastAt    time.Time
	speed     uint64
}

func (e *Engine) ensureUpload(c net.Conn) *uploadSession {
	e.uploadMu.Lock()
	defer e.uploadMu.Unlock()
	if e.uploads == nil {
		e.uploads = make(map[net.Conn]*uploadSession)
	}
	u := e.uploads[c]
	if u == nil {
		u = &uploadSession{conn: c, peer: c.RemoteAddr().String(), started: time.Now(), lastAt: time.Now()}
		e.uploads[c] = u
	}
	return u
}

func (e *Engine) setUploadFile(c net.Conn, h hash.Hash, name string) {
	e.uploadMu.Lock()
	defer e.uploadMu.Unlock()
	if u := e.uploads[c]; u != nil {
		u.hash = h
		u.name = name
	}
}

func (e *Engine) addUploadBytes(c net.Conn, n int) {
	e.uploadMu.Lock()
	defer e.uploadMu.Unlock()
	u := e.uploads[c]
	if u == nil {
		return
	}
	now := time.Now()
	u.bytes += uint64(n)
	if u.lastAt.IsZero() {
		u.lastAt = now
	}
	if elapsed := now.Sub(u.lastAt); elapsed >= 100*time.Millisecond {
		u.speed = uint64(float64(u.bytes-u.lastBytes) / elapsed.Seconds())
		u.lastBytes = u.bytes
		u.lastAt = now
	}
}

func (e *Engine) removeUpload(c net.Conn) uint64 {
	e.uploadMu.Lock()
	var bytes uint64
	if u := e.uploads[c]; u != nil {
		bytes = u.bytes
	}
	delete(e.uploads, c)
	e.uploadMu.Unlock()
	return bytes
}

func (e *Engine) setUploadUser(c net.Conn, user hash.Hash) {
	e.uploadMu.Lock()
	if u := e.uploads[c]; u != nil {
		u.user = user
	}
	e.uploadMu.Unlock()
}

// SetSharing enables or disables new uploads and drops active ones when paused.
func (e *Engine) SetSharing(enabled bool) {
	e.mu.Lock()
	e.cfg.DisableSharing = !enabled
	e.mu.Unlock()
	e.RecordEvent("share", map[bool]string{true: "ok", false: "warn"}[enabled], map[bool]string{true: "Compartición reanudada", false: "Compartición pausada"}[enabled], "")
	if enabled {
		go e.offerFiles()
		return
	}
	e.uploadMu.Lock()
	conns := make([]net.Conn, 0, len(e.uploads))
	for c := range e.uploads {
		conns = append(conns, c)
	}
	e.uploadMu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
	e.cancelUploadWaiters(nil)
}

// SetFileSharing pauses or resumes sharing one completed file.
func (e *Engine) SetFileSharing(h hash.Hash, enabled bool) error {
	d := e.findSharedFile(h)
	if d == nil {
		return errNotDownload
	}
	d.mu.Lock()
	d.SharePaused = !enabled
	d.mu.Unlock()
	if !enabled {
		e.uploadMu.Lock()
		conns := make([]net.Conn, 0)
		for c, u := range e.uploads {
			if u.hash == h {
				conns = append(conns, c)
			}
		}
		e.uploadMu.Unlock()
		for _, c := range conns {
			_ = c.Close()
		}
		e.cancelUploadWaiters(func(uh hash.Hash) bool { return uh == h })
	}
	if enabled {
		go e.offerFiles()
	}
	return nil
}

var errNotDownload = errors.New("download not found")

// Sharing returns the current shared files and active upload slots.
func (e *Engine) Sharing() SharingSnapshot {
	e.mu.RLock()
	disabled := e.cfg.DisableSharing
	torrentDir := e.cfg.TorrentDir
	order := append([]hash.Hash(nil), e.downloadOrder...)
	ds := make([]*Download, 0, len(order))
	for _, h := range order {
		if d := e.downloads[h]; d != nil {
			ds = append(ds, d)
		}
	}
	e.mu.RUnlock()

	e.uploadMu.Lock()
	uploads := make([]UploadSnapshot, 0, len(e.uploads))
	speeds := make(map[hash.Hash]uint64)
	peers := make(map[hash.Hash]int)
	peerAddrs := make(map[hash.Hash][]string)
	for _, u := range e.uploads {
		if u.hash.IsZero() {
			continue
		}
		uploads = append(uploads, UploadSnapshot{
			Peer: u.peer, Hash: u.hash.String(), Name: u.name,
			Bytes: u.bytes, Speed: u.speed, StartedAt: u.started,
		})
		speeds[u.hash] += u.speed
		peers[u.hash]++
		peerAddrs[u.hash] = append(peerAddrs[u.hash], u.peer)
	}
	e.uploadMu.Unlock()
	sort.Slice(uploads, func(i, j int) bool { return uploads[i].StartedAt.Before(uploads[j].StartedAt) })

	e.shareMu.Lock()
	external := make([]*Download, 0, len(e.externalShares))
	for _, d := range e.externalShares {
		external = append(external, d)
	}
	scan := e.shareScan
	e.shareMu.Unlock()
	sort.Slice(external, func(i, j int) bool { return external[i].Name < external[j].Name })

	out := SharingSnapshot{Enabled: !disabled, Files: make([]SharedFile, 0), Uploads: uploads, Scan: scan}
	seen := make(map[hash.Hash]bool, len(ds)+len(external))
	add := func(d *Download, source string) {
		d.mu.RLock()
		if d.State != DownloadComplete || d.Path == "" {
			d.mu.RUnlock()
			return
		}
		network := normalizeNetwork(d.Network)
		if source != "ed2k" {
			network = sharedDiskNetwork(d.Path, torrentDir)
		}
		sf := SharedFile{
			Hash: d.Hash.String(), Name: d.Name, Source: source, Network: network, Size: d.Size, Path: d.Path,
			Paused: d.SharePaused || disabled, Uploaded: d.Uploaded,
			UploadSpeed: speeds[d.Hash], UploadPeers: peers[d.Hash], Peers: peerAddrs[d.Hash],
		}
		d.mu.RUnlock()
		out.Files = append(out.Files, sf)
		out.Uploaded += sf.Uploaded
		out.UploadSpeed += sf.UploadSpeed
	}
	for _, d := range ds {
		if seen[d.Hash] {
			continue
		}
		seen[d.Hash] = true
		add(d, "ed2k")
	}
	for _, d := range external {
		if seen[d.Hash] {
			continue
		}
		seen[d.Hash] = true
		add(d, "disco")
	}
	// Annotate active uploads with the same network shown for their shared file.
	byHash := make(map[string]string, len(out.Files))
	for _, sf := range out.Files {
		byHash[strings.ToLower(sf.Hash)] = sf.Network
	}
	for i := range out.Uploads {
		if network := byHash[strings.ToLower(out.Uploads[i].Hash)]; network != "" {
			out.Uploads[i].Network = network
		} else {
			out.Uploads[i].Network = "eD2k"
		}
	}
	return out
}

func sharedDiskNetwork(path, torrentDir string) string {
	if strings.TrimSpace(torrentDir) == "" || strings.TrimSpace(path) == "" {
		return "eD2k"
	}
	rel, err := filepath.Rel(filepath.Clean(torrentDir), filepath.Clean(path))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "eD2k"
	}
	return "Torrent"
}

// findSharedFile resolves a hash to a completed eD2k download or to a file
// discovered by the recursive share scanner.
func (e *Engine) findSharedFile(h hash.Hash) *Download {
	e.mu.RLock()
	d := e.downloads[h]
	e.mu.RUnlock()
	if d != nil {
		return d
	}
	e.shareMu.Lock()
	d = e.externalShares[h]
	e.shareMu.Unlock()
	return d
}
