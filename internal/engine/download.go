package engine

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/hash"
	"mulez/internal/link"
	"mulez/internal/safety"
	"mulez/internal/wire"
)

// Download states.
const (
	DownloadQueued      = "queued"
	DownloadConnecting  = "connecting"
	DownloadQueuedPeer  = "queued_peer"
	DownloadDownloading = "downloading"
	DownloadVerifying   = "verifying"
	DownloadComplete    = "complete"
	DownloadError       = "error"
	DownloadPaused      = "paused"
)

// DownloadSnapshot is the public view of a download.
// SpeedPoint is one sample of download/upload speed for the detail chart.
type SpeedPoint struct {
	At       time.Time `json:"at"`
	Download uint64    `json:"download"`
	Upload   uint64    `json:"upload"`
}

type DownloadSnapshot struct {
	ID           string         `json:"id,omitempty"`
	Hash         string         `json:"hash"`
	Network      string         `json:"network"`
	Name         string         `json:"name"`
	Size         uint64         `json:"size"`
	Done         uint64         `json:"done"`
	State        string         `json:"state"`
	Error        string         `json:"error,omitempty"`
	Parts        int            `json:"parts"`
	PartsDone    int            `json:"parts_done"`
	Sources      int            `json:"sources"`
	Active       int            `json:"active"`
	Path         string         `json:"path,omitempty"`
	Dir          string         `json:"dir,omitempty"`
	AddedAt      time.Time      `json:"added_at,omitempty"`
	PartMap      []int          `json:"parts_map,omitempty"`
	SourceAddrs  []string       `json:"source_addrs,omitempty"`
	SharePaused  bool           `json:"share_paused,omitempty"`
	Uploaded     uint64         `json:"uploaded,omitempty"`
	Speed        uint64         `json:"speed,omitempty"`
	UploadSpeed  uint64         `json:"upload_speed,omitempty"`
	Seeding      bool           `json:"seeding,omitempty"`
	SpeedHistory []SpeedPoint   `json:"speed_history,omitempty"`
	Ratio        float64        `json:"ratio,omitempty"`
	Peers        int            `json:"peers,omitempty"`
	Seeds        int            `json:"seeds,omitempty"`
	Files        int            `json:"files,omitempty"`
	Priority     string         `json:"priority,omitempty"`
	Safety       *safety.Report `json:"safety,omitempty"`
}

// Download is one file being downloaded.
type Download struct {
	mu sync.RWMutex

	Hash           hash.Hash
	Network        string
	Name           string
	Size           uint64
	Dir            string
	TempDir        string
	State          string
	Err            string
	Done           uint64
	Parts          []bool
	PartHashes     []hash.Hash
	Path           string
	started        bool
	running        bool
	Sources        []string
	nextSource     int
	SharePaused    bool
	Uploaded       uint64
	AddedAt        time.Time
	PeerAddr       string
	PeerUDPPort    uint16
	PeerUDPVersion uint8
	QueueRank      uint16
	Priority       string

	claims            []bool
	peerNames         map[string]bool
	ratings           map[int]int
	comments          []safety.Comment
	header            []byte
	activeWorkers     int
	finalizing        bool
	cancelled         bool
	paused            bool
	retryScheduled    bool
	noSourceScheduled bool
	retryCount        int
	lastNoSourceEvent time.Time
	probing           bool
	probeStarted      time.Time
	probeFinished     time.Time
	probes            map[string]PeerProbe
	conns             map[net.Conn]struct{}
	workerWG          sync.WaitGroup
}

func (d *Download) allDoneLocked() bool {
	if len(d.Parts) == 0 {
		return false
	}
	for _, ok := range d.Parts {
		if !ok {
			return false
		}
	}
	return true
}

func (d *Download) claimPart() (int, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cancelled || d.paused {
		return 0, false
	}
	if len(d.claims) != len(d.Parts) {
		d.claims = make([]bool, len(d.Parts))
	}
	for i := range d.Parts {
		if !d.Parts[i] && !d.claims[i] {
			d.claims[i] = true
			return i, true
		}
	}
	return 0, false
}

func (d *Download) releasePart(i int) {
	d.mu.Lock()
	if i >= 0 && i < len(d.claims) {
		d.claims[i] = false
	}
	d.mu.Unlock()
}

func (d *Download) partRange(i int) (uint64, uint64) {
	start := uint64(i) * hash.PartSize
	end := start + hash.PartSize
	if end > d.Size {
		end = d.Size
	}
	return start, end - 1
}

func (d *Download) completedBytesLocked() uint64 {
	var n uint64
	for i, ok := range d.Parts {
		if !ok {
			continue
		}
		start, end := d.partRange(i)
		n += end - start + 1
	}
	return n
}

func (d *Download) snapshot() DownloadSnapshot {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.snapshotLocked()
}

func (d *Download) snapshotLocked() DownloadSnapshot {
	doneParts := 0
	partMap := make([]int, len(d.Parts))
	for i, ok := range d.Parts {
		if ok {
			doneParts++
			partMap[i] = 1
		} else if i < len(d.claims) && d.claims[i] {
			partMap[i] = 2
		}
	}
	return DownloadSnapshot{
		ID:          "ed2k:" + d.Hash.String(),
		Hash:        d.Hash.String(),
		Network:     normalizeNetwork(d.Network),
		Name:        d.Name,
		Size:        d.Size,
		Done:        d.Done,
		State:       d.State,
		Error:       d.Err,
		Parts:       len(d.Parts),
		PartsDone:   doneParts,
		Sources:     len(d.Sources),
		Active:      d.activeWorkers,
		Path:        d.Path,
		Dir:         d.Dir,
		AddedAt:     d.AddedAt,
		PartMap:     partMap,
		SourceAddrs: append([]string(nil), d.Sources...),
		SharePaused: d.SharePaused,
		Uploaded:    d.Uploaded,
		Priority:    normalizePriority(d.Priority),
		Safety:      d.safetyLocked(),
	}
}

// safetyLocked builds the trust report from the evidence collected so far.
// The caller must hold d.mu (read or write).
func (d *Download) safetyLocked() *safety.Report {
	names := make([]string, 0, len(d.peerNames))
	for name := range d.peerNames {
		names = append(names, name)
	}
	sort.Strings(names)
	ratings := make(map[int]int, len(d.ratings))
	for rating, count := range d.ratings {
		ratings[rating] = count
	}
	comments := append([]safety.Comment(nil), d.comments...)
	header := append([]byte(nil), d.header...)
	return safety.AnalyzeED2K(safety.ED2KObservations{
		Name:     d.Name,
		Size:     d.Size,
		Names:    names,
		Ratings:  ratings,
		Comments: comments,
		Header:   header,
	})
}

// notePeerFilename records a filename announced by another copy of the file.
func (e *Engine) notePeerFilename(d *Download, name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	d.mu.Lock()
	if d.peerNames == nil {
		d.peerNames = make(map[string]bool)
	}
	if len(d.peerNames) < 32 {
		d.peerNames[name] = true
	}
	d.mu.Unlock()
}

// noteFileComment records an eMule rating/comment received from a peer.
func (e *Engine) noteFileComment(d *Download, rating int, comment string) {
	comment = strings.TrimSpace(comment)
	if (rating < 1 || rating > 5) && comment == "" {
		return
	}
	d.mu.Lock()
	if rating >= 1 && rating <= 5 {
		if d.ratings == nil {
			d.ratings = make(map[int]int)
		}
		d.ratings[rating]++
	}
	if comment != "" && len(d.comments) < 40 {
		d.comments = append(d.comments, safety.Comment{
			Rating: rating,
			Label:  safety.RatingLabel(rating),
			Text:   comment,
		})
	}
	d.mu.Unlock()
}

// handlePeerFileDesc consumes OP_FILEDESC control packets seen while a
// download is running. It reports whether the packet was handled.
func (e *Engine) handlePeerFileDesc(d *Download, p *wire.Packet) bool {
	if p == nil || p.Protocol != wire.ProtocolEMule || p.Opcode != ed2k.OpFileDesc {
		return false
	}
	if fd, err := ed2k.ParseFileDesc(p.Payload); err == nil {
		e.noteFileComment(d, int(fd.Rating), fd.Comment)
	}
	return true
}

// inspectPartHeader reads the beginning of the verified first part and stores
// it so the safety report can compare the real format with the filename.
func (e *Engine) inspectPartHeader(d *Download) {
	if d == nil {
		return
	}
	d.mu.RLock()
	if len(d.header) > 0 || len(d.Parts) == 0 || !d.Parts[0] {
		d.mu.RUnlock()
		return
	}
	partPath := d.partPath()
	finalPath := d.Path
	d.mu.RUnlock()
	openPath := partPath
	if finalPath != "" {
		if _, err := os.Stat(finalPath); err == nil {
			openPath = finalPath
		}
	}
	f, err := os.Open(openPath)
	if err != nil {
		return
	}
	defer f.Close()
	buf := make([]byte, 64)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return
	}
	if n == 0 {
		return
	}
	d.mu.Lock()
	if len(d.header) == 0 {
		d.header = append([]byte(nil), buf[:n]...)
	}
	d.mu.Unlock()
}

func (d *Download) setState(state string, err error) {
	d.mu.Lock()
	d.State = state
	if err != nil {
		d.Err = err.Error()
	} else if state != DownloadError {
		d.Err = ""
	}
	d.mu.Unlock()
}

// AddDownload registers an eD2k download and asks the connected server for sources.
func (e *Engine) AddDownload(ctx context.Context, h hash.Hash, size uint64, name, dir string) (DownloadSnapshot, error) {
	return e.addDownload(ctx, h, size, name, dir, "eD2k")
}

// AddDownloadNetwork registers a download with an explicit source network.
func (e *Engine) AddDownloadNetwork(ctx context.Context, h hash.Hash, size uint64, name, dir, network string) (DownloadSnapshot, error) {
	return e.addDownload(ctx, h, size, name, dir, network)
}

func normalizeNetwork(network string) string {
	switch strings.ToLower(strings.TrimSpace(network)) {
	case "kad", "kademlia":
		return "Kad"
	case "web", "http", "https":
		return "WEB"
	case "torrent", "bittorrent":
		return "Torrent"
	default:
		return "eD2k"
	}
}

func normalizePriority(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "high", "alta", "alto":
		return "high"
	case "low", "baja", "bajo":
		return "low"
	default:
		return "normal"
	}
}

// SetDownloadPriority changes the scheduling priority of an eD2k download.
func (e *Engine) SetDownloadPriority(h hash.Hash, priority string) (DownloadSnapshot, error) {
	d := e.findDownload(h)
	if d == nil {
		return DownloadSnapshot{}, errors.New("download not found")
	}
	p := normalizePriority(priority)
	d.mu.Lock()
	d.Priority = p
	d.mu.Unlock()
	e.emitDownloads()
	e.persist()
	if p == "high" {
		e.fillWorkers(d)
	}
	return d.snapshot(), nil
}

func (e *Engine) maxWorkersFor(d *Download) int {
	max := e.cfg.MaxPeersPerFile
	if max <= 0 {
		max = 4
	}
	switch normalizePriority(d.Priority) {
	case "high":
		max *= 2
		if max > 16 {
			max = 16
		}
	case "low":
		max /= 2
		if max < 1 {
			max = 1
		}
	}
	return max
}

func (e *Engine) addDownload(ctx context.Context, h hash.Hash, size uint64, name, dir, network string) (DownloadSnapshot, error) {
	if size == 0 {
		return DownloadSnapshot{}, errors.New("file size is required")
	}
	if dir == "" {
		dir = e.cfg.DownloadDir
	}
	if dir == "" {
		dir = "./downloads"
	}
	if name == "" {
		name = h.String()
	}
	name = link.SanitizeName(name)

	e.mu.Lock()
	if d, ok := e.downloads[h]; ok {
		s := d.snapshot()
		e.mu.Unlock()
		return s, nil
	}
	parts := int((size + hash.PartSize - 1) / hash.PartSize)
	d := &Download{
		Hash:     h,
		Network:  normalizeNetwork(network),
		Name:     name,
		Size:     size,
		Dir:      dir,
		TempDir:  e.cfg.TempDir,
		State:    DownloadQueued,
		Priority: "normal",
		Parts:    make([]bool, parts),
		claims:   make([]bool, parts),
		AddedAt:  time.Now(),
	}
	e.downloads[h] = d
	e.downloadOrder = append(e.downloadOrder, h)
	e.mu.Unlock()
	e.emitDownloads()
	e.persist()

	if err := e.GetSources(h, size); err != nil {
		// The download stays queued so a later connection can ask again.
		e.log.Warn("cannot ask for sources yet", "hash", h.String(), "err", err)
	}
	e.watchNoSources(h)
	return d.snapshot(), nil
}

// resumeDownloads restarts partial downloads after a server connection.
func (e *Engine) resumeDownloads() {
	e.mu.RLock()
	ds := make([]*Download, 0, len(e.downloadOrder))
	for _, h := range e.downloadOrder {
		if d := e.downloads[h]; d != nil {
			ds = append(ds, d)
		}
	}
	e.mu.RUnlock()
	for _, d := range ds {
		d.mu.RLock()
		state, running, sources, h, size := d.State, d.running, len(d.Sources), d.Hash, d.Size
		d.mu.RUnlock()
		if state == DownloadComplete || state == DownloadPaused || running {
			continue
		}
		if sources > 0 {
			e.startNextSource(d)
			continue
		}
		if err := e.GetSources(h, size); err != nil {
			e.log.Debug("cannot resume download yet", "hash", h.String(), "err", err)
		}
		e.watchNoSources(h)
	}
}

// PauseDownload stops a transfer without losing its partial file or sources.
func (e *Engine) PauseDownload(h hash.Hash) error {
	d := e.findDownload(h)
	if d == nil {
		return errors.New("download not found")
	}
	d.mu.Lock()
	if d.State == DownloadComplete {
		d.mu.Unlock()
		return errors.New("download is already complete")
	}
	d.paused = true
	d.State = DownloadPaused
	d.Err = ""
	conns := make([]net.Conn, 0, len(d.conns))
	for c := range d.conns {
		conns = append(conns, c)
	}
	d.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
	e.emitDownloads()
	e.persist()
	return nil
}

// ResumeDownload resumes a paused transfer.
func (e *Engine) ResumeDownload(h hash.Hash) error {
	d := e.findDownload(h)
	if d == nil {
		return errors.New("download not found")
	}
	d.mu.Lock()
	if d.State == DownloadComplete {
		d.mu.Unlock()
		return errors.New("download is already complete")
	}
	d.paused = false
	d.State = DownloadQueued
	d.Err = ""
	d.nextSource = 0
	d.retryCount = 0
	d.mu.Unlock()
	e.emitDownloads()
	e.persist()
	_ = e.getSources(h, d.Size, true)
	e.startNextSource(d)
	return nil
}

// RetryDownload requeues a failed transfer and asks the server for fresh
// sources before trying the known ones again.
func (e *Engine) RetryDownload(h hash.Hash) error {
	return e.retryDownload(h, true)
}

// retryDownload requeues a failed transfer. Only a manual retry resets the
// backoff counter; automatic retries must keep growing the delay.
func (e *Engine) retryDownload(h hash.Hash, resetBackoff bool) error {
	d := e.findDownload(h)
	if d == nil {
		return errors.New("download not found")
	}
	d.mu.Lock()
	if d.State == DownloadComplete {
		d.mu.Unlock()
		return errors.New("download is already complete")
	}
	d.paused = false
	d.retryScheduled = false
	if resetBackoff {
		d.retryCount = 0
	}
	d.State = DownloadQueued
	d.Err = ""
	// Keep known sources across retries: a peer that was queued or had a
	// transient failure may work on the next attempt. Fresh server sources
	// are appended by getSources; dedupe keeps them from repeating.
	d.nextSource = 0
	hadSources := len(d.Sources) > 0
	d.mu.Unlock()
	e.emitDownloads()
	e.persist()
	_ = e.getSources(h, d.Size, true)
	e.startNextSource(d)
	if !hadSources {
		e.watchNoSources(h)
	}
	return nil
}

// RemoveDownload stops a transfer and optionally deletes its .part/final file.
func (e *Engine) RemoveDownload(h hash.Hash, deleteFiles bool) error {
	e.mu.Lock()
	d := e.downloads[h]
	delete(e.downloads, h)
	for i, x := range e.downloadOrder {
		if x == h {
			e.downloadOrder = append(e.downloadOrder[:i], e.downloadOrder[i+1:]...)
			break
		}
	}
	e.mu.Unlock()
	if d == nil {
		return errors.New("download not found")
	}
	d.mu.Lock()
	d.cancelled = true
	conns := make([]net.Conn, 0, len(d.conns))
	for c := range d.conns {
		conns = append(conns, c)
	}
	dir, hashStr, path, tempDir := d.Dir, d.Hash.String(), d.Path, d.TempDir
	d.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
	if deleteFiles {
		_ = os.Remove(filepath.Join(dir, hashStr+".part"))
		_ = os.Remove(filepath.Join(tempDir, hashStr+".part"))
		if path != "" {
			_ = os.Remove(path)
		}
	}
	e.emitDownloads()
	e.persist()
	return nil
}

// AddDownloadFromPeer registers a download and immediately tries the source
// reported by a search result. A LowID source goes through the server
// callback path; a HighID source is dialled directly.
func (e *Engine) AddDownloadFromPeer(ctx context.Context, h hash.Hash, size uint64, name, dir string, clientID uint32, port uint16, network string) (DownloadSnapshot, error) {
	snap, err := e.AddDownloadNetwork(ctx, h, size, name, dir, network)
	if err != nil {
		return snap, err
	}
	if clientID == 0 || port == 0 {
		return snap, nil
	}
	d := e.findDownload(h)
	if d == nil {
		return snap, nil
	}
	if ed2k.IsLowID(clientID) {
		e.requestCallback(h, ed2k.Source{ClientID: clientID, Port: port})
		return snap, nil
	}
	ip := ed2k.IPFromHighID(clientID)
	e.startDownload(d, net.JoinHostPort(ip.String(), strconv.Itoa(int(port))))
	return e.downloads[h].snapshot(), nil
}

// AddLink parses an ed2k link and registers its file.
func (e *Engine) AddLink(ctx context.Context, raw, dir string) (DownloadSnapshot, error) {
	l, err := link.ParseFile(raw)
	if err != nil {
		return DownloadSnapshot{}, err
	}
	snap, err := e.AddDownloadNetwork(ctx, l.Hash, l.Size, l.Name, dir, "eD2k")
	if err != nil {
		return snap, err
	}
	d := e.findDownload(l.Hash)
	if d == nil {
		return snap, nil
	}
	for _, src := range l.Sources {
		addr := net.JoinHostPort(src.Addr, strconv.Itoa(int(src.Port)))
		e.startDownload(d, addr)
	}
	return snap, nil
}

// Downloads returns all downloads in insertion order.
func (e *Engine) Downloads() []DownloadSnapshot {
	e.mu.RLock()
	order := append([]hash.Hash(nil), e.downloadOrder...)
	ds := make([]*Download, 0, len(order))
	for _, h := range order {
		if d := e.downloads[h]; d != nil {
			ds = append(ds, d)
		}
	}
	e.mu.RUnlock()
	out := make([]DownloadSnapshot, 0, len(ds))
	for _, d := range ds {
		out = append(out, d.snapshot())
	}
	return out
}

func (e *Engine) emitDownloads() {
	e.emit(Event{Type: "downloads", Downloads: e.Downloads()})
}

func validPeerIP(ip net.IP) bool {
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	if v4[0] == 0 || v4[0] >= 240 {
		return false
	}
	return !ip.IsUnspecified() && !ip.IsMulticast()
}

func (e *Engine) onFoundSources(h hash.Hash, sources []ed2k.Source) {
	e.mu.RLock()
	d := e.downloads[h]
	e.mu.RUnlock()
	if d == nil {
		return
	}
	invalidSources := 0
	addrs := make([]string, 0, len(sources))
	for _, src := range sources {
		if ed2k.IsLowID(src.ClientID) {
			// LowID sources cannot be dialled directly: ask the server to
			// tell them to connect to us, and wait for the incoming hello.
			e.requestCallback(h, src)
			continue
		}
		ip := ed2k.IPFromHighID(src.ClientID)
		if !validPeerIP(ip) {
			invalidSources++
			continue
		}
		addrs = append(addrs, net.JoinHostPort(ip.String(), strconv.Itoa(int(src.Port))))
	}
	e.addSources(d, addrs)
	if invalidSources > 0 {
		e.log.Debug("invalid sources discarded", "hash", h.String(), "count", invalidSources)
	}
	e.startNextSource(d)
}

func (e *Engine) startDownload(d *Download, peerAddr string) {
	e.addSources(d, []string{peerAddr})
}

// addSources appends a batch of peers, dropping duplicates, cooling-down peers
// and anything beyond the per-download cap. It persists and schedules workers
// once per batch instead of once per peer.
func (e *Engine) addSources(d *Download, addrs []string) {
	if len(addrs) == 0 {
		return
	}
	clean := make([]string, 0, len(addrs))
	for _, addr := range addrs {
		host, _, err := net.SplitHostPort(addr)
		if err != nil || !validPeerIP(net.ParseIP(host)) || e.sourceCoolingDown(addr) {
			continue
		}
		clean = append(clean, addr)
	}
	if len(clean) == 0 {
		return
	}
	added := 0
	d.mu.Lock()
	seen := make(map[string]bool, len(d.Sources)+len(clean))
	for _, addr := range d.Sources {
		seen[addr] = true
	}
	for _, addr := range clean {
		if len(d.Sources) >= maxSourcesPerDownload {
			break
		}
		if seen[addr] {
			continue
		}
		seen[addr] = true
		d.Sources = append(d.Sources, addr)
		added++
	}
	d.mu.Unlock()
	if added == 0 {
		return
	}
	e.persist()
	e.fillWorkers(d)
}

// startNextSource is kept as an alias for callers that only know about the
// old single-source scheduler.
const (
	sourceDownNetwork     = time.Hour
	sourceDownOther       = 15 * time.Minute
	maxSourcesPerDownload = 120
)

func retryDelay(count int) time.Duration {
	delays := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute}
	if count < 0 {
		count = 0
	}
	if count >= len(delays) {
		return delays[len(delays)-1]
	}
	return delays[count]
}

func isNetworkError(err error) bool {
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return true
	}
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.EHOSTUNREACH) ||
		errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func (e *Engine) markSourceDown(addr string, err error) {
	if addr == "" {
		return
	}
	cooldown := sourceDownOther
	if isNetworkError(err) {
		cooldown = sourceDownNetwork
	}
	until := time.Now().Add(cooldown)
	e.mu.Lock()
	if e.sourceDown == nil {
		e.sourceDown = make(map[string]time.Time)
	}
	if len(e.sourceDown) > 8192 {
		for a, at := range e.sourceDown {
			if time.Now().After(at) {
				delete(e.sourceDown, a)
			}
		}
	}
	e.sourceDown[addr] = until
	e.mu.Unlock()
}

func (e *Engine) sourceCoolingDown(addr string) bool {
	e.mu.RLock()
	until := e.sourceDown[addr]
	e.mu.RUnlock()
	if until.IsZero() {
		return false
	}
	if time.Now().After(until) {
		e.mu.Lock()
		delete(e.sourceDown, addr)
		e.mu.Unlock()
		return false
	}
	return true
}

func (e *Engine) clearSourceDown(addr string) {
	if addr == "" {
		return
	}
	e.mu.Lock()
	delete(e.sourceDown, addr)
	e.mu.Unlock()
}

func (e *Engine) clearAllSourceDown() {
	e.mu.Lock()
	e.sourceDown = make(map[string]time.Time)
	e.lastSourceRequest = make(map[hash.Hash]time.Time)
	e.mu.Unlock()
}

// ResetSourceCooldowns makes a manual retry try the known peers again even if
// they failed recently. Automatic retries keep the cooldown.
func (e *Engine) ResetSourceCooldowns() {
	e.clearAllSourceDown()
}

func (e *Engine) watchNoSources(h hash.Hash) {
	d := e.findDownload(h)
	if d == nil {
		return
	}
	d.mu.Lock()
	if d.noSourceScheduled {
		d.mu.Unlock()
		return
	}
	d.noSourceScheduled = true
	d.mu.Unlock()
	time.AfterFunc(2*time.Minute, func() {
		d := e.findDownload(h)
		if d == nil {
			return
		}
		d.mu.Lock()
		d.noSourceScheduled = false
		if d.cancelled || d.paused || d.State == DownloadComplete || d.State == DownloadPaused ||
			len(d.Sources) > 0 || d.started || d.activeWorkers > 0 {
			d.mu.Unlock()
			return
		}
		d.State = DownloadError
		d.Err = "no sources found"
		record := time.Since(d.lastNoSourceEvent) > 10*time.Minute
		if record {
			d.lastNoSourceEvent = time.Now()
		}
		schedule := !d.retryScheduled
		d.retryScheduled = true
		delay := retryDelay(d.retryCount)
		d.retryCount++
		d.mu.Unlock()
		e.emitDownloads()
		e.persist()
		if record {
			e.RecordEvent("download", "error", "Descarga sin fuentes disponibles", h.String())
		}
		if schedule {
			time.AfterFunc(delay, func() { e.autoRetry(h) })
		}
	})
}

func (e *Engine) scoreOf(addr string) int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.sourceScore[addr]
}

func (e *Engine) scoreSource(addr string, delta int) {
	e.mu.Lock()
	if len(e.sourceScore) > 4096 {
		for k, score := range e.sourceScore {
			if score <= 0 {
				delete(e.sourceScore, k)
			}
		}
	}
	e.sourceScore[addr] += delta
	e.mu.Unlock()
}

func (e *Engine) startNextSource(d *Download) {
	e.fillWorkers(d)
}

func (e *Engine) fillWorkers(d *Download) {
	if err := e.ensurePartFile(d); err != nil {
		e.failDownload(d, err)
		return
	}
	max := e.maxWorkersFor(d)
	for {
		d.mu.Lock()
		if d.State == DownloadComplete || d.State == DownloadPaused || d.finalizing || d.paused {
			d.mu.Unlock()
			return
		}
		if d.activeWorkers >= max || d.nextSource >= len(d.Sources) {
			d.mu.Unlock()
			break
		}
		addr := d.Sources[d.nextSource]
		d.nextSource++
		d.mu.Unlock()
		// Skip recently failed sources on automatic retries: dead peers must
		// not consume worker slots on every retry. A manual Retry clears this
		// cooldown.
		if e.sourceCoolingDown(addr) {
			continue
		}
		d.mu.Lock()
		if d.State == DownloadComplete || d.State == DownloadPaused || d.finalizing || d.paused {
			d.mu.Unlock()
			return
		}
		d.activeWorkers++
		d.workerWG.Add(1)
		d.started = true
		if d.State != DownloadDownloading {
			d.State = DownloadConnecting
		}
		d.Err = ""
		d.mu.Unlock()
		e.emitDownloads()
		go e.runWorker(d, addr)
	}
	e.checkStalled(d)
}

func (e *Engine) checkStalled(d *Download) {
	d.mu.Lock()
	stalled := !d.cancelled && !d.paused && d.activeWorkers == 0 && !d.finalizing && d.State != DownloadComplete &&
		d.State != DownloadPaused && !d.allDoneLocked() && d.nextSource >= len(d.Sources) && d.started
	schedule := false
	delay := time.Duration(0)
	record := false
	if stalled {
		d.State = DownloadError
		d.Err = "no reachable sources"
		if !d.retryScheduled {
			d.retryScheduled = true
			schedule = true
			delay = retryDelay(d.retryCount)
			d.retryCount++
		}
		if time.Since(d.lastNoSourceEvent) > 10*time.Minute {
			d.lastNoSourceEvent = time.Now()
			record = true
		}
	}
	h := d.Hash
	d.mu.Unlock()
	if stalled {
		e.emitDownloads()
		e.persist()
		if record {
			e.RecordEvent("download", "error", "Descarga sin fuentes alcanzables", d.Hash.String())
		}
	}
	if schedule {
		time.AfterFunc(delay, func() { e.autoRetry(h) })
	}
}

func (e *Engine) autoRetry(h hash.Hash) {
	d := e.findDownload(h)
	if d == nil {
		return
	}
	d.mu.Lock()
	if d.cancelled || d.paused || d.State != DownloadError || d.activeWorkers != 0 {
		d.retryScheduled = false
		d.mu.Unlock()
		return
	}
	d.retryScheduled = false
	d.mu.Unlock()
	e.log.Info("retrying stalled download", "hash", h.String())
	_ = e.retryDownload(h, false)
}

func (e *Engine) runWorker(d *Download, peerAddr string) {
	defer d.workerWG.Done()
	err := e.workerTransfer(d, peerAddr, nil, hash.Hash{}, 0)
	d.mu.Lock()
	d.activeWorkers--
	all := d.allDoneLocked()
	more := d.nextSource < len(d.Sources)
	active := d.activeWorkers
	paused := d.paused
	d.mu.Unlock()
	d.mu.RLock()
	cancelled := d.cancelled
	d.mu.RUnlock()
	if cancelled || paused {
		return
	}
	if err != nil {
		if errors.Is(err, errDiskWrite) {
			e.failDownload(d, err)
			return
		}
		e.scoreSource(peerAddr, -5)
		e.markSourceDown(peerAddr, err)
		if isNetworkError(err) {
			e.log.Debug("peer unreachable", "hash", d.Hash.String(), "peer", peerAddr, "err", err)
		} else {
			e.log.Warn("peer worker failed", "hash", d.Hash.String(), "peer", peerAddr, "err", err)
		}
	} else {
		e.scoreSource(peerAddr, 10)
		e.clearSourceDown(peerAddr)
	}
	if all {
		e.maybeFinalize(d)
		return
	}
	if active == 0 && more {
		e.fillWorkers(d)
		return
	}
	e.checkStalled(d)
}

func (e *Engine) runIncomingWorker(d *Download, conn net.Conn, peerUser hash.Hash, peerSupport byte) {
	defer d.workerWG.Done()
	if err := e.ensurePartFile(d); err != nil {
		e.failDownload(d, err)
		return
	}
	err := e.workerTransfer(d, "", conn, peerUser, peerSupport)
	d.mu.Lock()
	d.activeWorkers--
	all := d.allDoneLocked()
	d.mu.Unlock()
	if err != nil {
		if errors.Is(err, errDiskWrite) {
			e.failDownload(d, err)
			return
		}
		e.log.Warn("incoming peer worker failed", "hash", d.Hash.String(), "err", err)
	}
	if all {
		e.maybeFinalize(d)
		return
	}
	e.checkStalled(d)
}

var errDiskWrite = errors.New("disk write failed")

func (e *Engine) workerTransfer(d *Download, peerAddr string, incoming net.Conn, peerUser hash.Hash, peerSupport byte) error {
	conn := incoming
	if conn == nil {
		c, err := net.DialTimeout("tcp", peerAddr, 15*time.Second)
		if err != nil {
			return err
		}
		defer c.Close()
		conn = c
	}
	d.mu.Lock()
	if d.cancelled {
		d.mu.Unlock()
		if incoming == nil {
			conn.Close()
		}
		return errors.New("download cancelled")
	}
	if d.conns == nil {
		d.conns = make(map[net.Conn]struct{})
	}
	d.conns[conn] = struct{}{}
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		delete(d.conns, conn)
		d.mu.Unlock()
		e.endSUI(conn)
	}()

	partPath := d.partPath()
	f, err := os.OpenFile(partPath, os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("%w: %v", errDiskWrite, err)
	}
	defer f.Close()
	if incoming != nil {
		return e.downloadFromPeerIncoming(conn, d, f, peerUser, peerSupport)
	}
	return e.downloadFromPeer(conn, d, f)
}

func (e *Engine) ensurePartFile(d *Download) error {
	d.mu.RLock()
	dir, h, size := d.tempDir(), d.Hash, d.Size
	d.mu.RUnlock()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, h.String()+".part")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Truncate(int64(size))
}

func (e *Engine) failDownload(d *Download, err error) {
	d.mu.Lock()
	d.State = DownloadError
	d.Err = err.Error()
	d.activeWorkers = 0
	d.mu.Unlock()
	e.emitDownloads()
	e.persist()
	e.log.Warn("download failed", "hash", d.Hash.String(), "err", err)
	e.RecordEvent("download", "error", "Error en descarga", fmt.Sprintf("%s\n%s", d.Name, err.Error()))
}

func (e *Engine) completePart(d *Download, i int) {
	d.mu.Lock()
	d.Parts[i] = true
	if i < len(d.claims) {
		d.claims[i] = false
	}
	d.Done = d.completedBytesLocked()
	d.State = DownloadDownloading
	d.mu.Unlock()
	if i == 0 {
		e.inspectPartHeader(d)
	}
	e.emitDownloads()
	e.persist()
}

func (e *Engine) maybeFinalize(d *Download) {
	d.mu.Lock()
	if d.finalizing || !d.allDoneLocked() {
		d.mu.Unlock()
		return
	}
	d.finalizing = true
	d.State = DownloadVerifying
	d.mu.Unlock()
	e.emitDownloads()
	go func() {
		d.workerWG.Wait()
		e.finalizeDownload(d)
	}()
}

func (e *Engine) finalizeDownload(d *Download) {
	d.mu.RLock()
	dir, name, size, h := d.Dir, d.Name, d.Size, d.Hash
	partPath := d.partPath()
	d.mu.RUnlock()
	if err := verifyFile(partPath, size, h); err != nil {
		d.mu.Lock()
		d.State = DownloadError
		d.Err = err.Error()
		d.finalizing = false
		d.mu.Unlock()
		e.emitDownloads()
		e.persist()
		e.RecordEvent("download", "error", "Error al verificar descarga", err.Error())
		return
	}
	final, err := finalPath(dir, name, h)
	if err != nil {
		d.mu.Lock()
		d.State = DownloadError
		d.Err = err.Error()
		d.finalizing = false
		d.mu.Unlock()
		e.emitDownloads()
		e.persist()
		e.RecordEvent("download", "error", "Error al preparar archivo final", err.Error())
		return
	}
	if err := os.Rename(partPath, final); err != nil {
		d.mu.Lock()
		d.State = DownloadError
		d.Err = err.Error()
		d.finalizing = false
		d.mu.Unlock()
		e.emitDownloads()
		e.persist()
		e.RecordEvent("download", "error", "Error al mover archivo final", err.Error())
		return
	}
	d.mu.Lock()
	d.State = DownloadComplete
	d.Done = size
	d.Path = final
	d.finalizing = false
	for i := range d.Parts {
		d.Parts[i] = true
	}
	d.mu.Unlock()
	e.emitDownloads()
	e.persist()
	e.log.Info("download complete", "hash", h.String(), "path", final)
	e.RecordEvent("download", "ok", "Descarga completada", fmt.Sprintf("%s\n%s", d.Name, final))
	e.PublishKad(h)
	go e.offerFiles()
}

func (e *Engine) downloadFromPeer(conn net.Conn, d *Download, f *os.File) error {
	// Hello: use the same tags as every other connection so we advertise
	// Secure User Identification and our UDP port to the peer.
	if err := e.sendHello(conn); err != nil {
		return err
	}
	helloPacket, err := readUntil(conn, ed2k.OpHelloAnswer)
	if err != nil {
		return fmt.Errorf("hello answer: %w", err)
	}
	peerAddr := conn.RemoteAddr().String()
	var peerUDP uint16
	var peerVer uint8
	var peerUser hash.Hash
	var peerSupport byte
	if ha, err := ed2k.ParseHelloAnswer(helloPacket.Payload); err == nil {
		peerUDP = peerUDPPort(ha.Tags)
		peerVer = peerUDPVersion(ha.Tags)
		peerUser = ha.UserHash
		peerSupport = secureIdentVersionFromTags(ha.Tags)
		e.rememberPeerHash(peerAddr, ha.UserHash)
	}
	_ = e.sendEmuleInfo(conn)
	e.beginSUI(conn, peerUser, peerSupport)
	return e.downloadFile(conn, d, f, peerAddr, peerUDP, peerVer)
}

// downloadFromPeerIncoming handles a callback: the uploader connected to us
// and already sent its hello, so we only answer it and start requesting.
func (e *Engine) downloadFromPeerIncoming(conn net.Conn, d *Download, f *os.File, peerUser hash.Hash, peerSupport byte) error {
	if err := e.sendHelloAnswer(conn); err != nil {
		return err
	}
	_ = e.sendEmuleInfo(conn)
	e.beginSUI(conn, peerUser, peerSupport)
	return e.downloadFile(conn, d, f, "", 0, 0)
}

func (e *Engine) downloadFile(conn net.Conn, d *Download, f *os.File, peerAddr string, peerUDP uint16, peerVer uint8) error {
	// File name and size.
	if err := sendPeer(conn, wire.ProtocolED2K, ed2k.OpRequestFilename, hashBytes(d.Hash)); err != nil {
		return err
	}
	p, err := e.readUntilPeer(conn, d, ed2k.OpReqFilenameAnswer)
	if err != nil {
		return fmt.Errorf("file answer: %w", err)
	}
	fa, err := ed2k.ParseFileAnswer(p.Payload)
	if err != nil {
		return fmt.Errorf("parse file answer (%d bytes): %w", len(p.Payload), err)
	}
	e.notePeerFilename(d, fa.Name)

	// Part status.
	if err := sendPeer(conn, wire.ProtocolED2K, ed2k.OpSetReqFileID, hashBytes(d.Hash)); err != nil {
		return err
	}
	p, err = e.readUntilPeer(conn, d, ed2k.OpFileStatus)
	if err != nil {
		return fmt.Errorf("file status: %w", err)
	}
	fs, err := ed2k.ParseFileStatus(p.Payload)
	if err != nil {
		return fmt.Errorf("parse file status (%d bytes): %w", len(p.Payload), err)
	}
	if fs.Parts != 0 && !allPartsAvailable(fs) {
		return errors.New("peer has no complete copy of the file")
	}

	// Hashset. eMule/aMule do not answer this for a single-part file: the
	// part hash is the file hash and nothing else is needed.
	partCount := int((d.Size + hash.PartSize - 1) / hash.PartSize)
	if partCount > 1 {
		if err := sendPeer(conn, wire.ProtocolED2K, ed2k.OpHashSetRequest, hashBytes(d.Hash)); err != nil {
			return err
		}
		p, err = e.readUntilPeer(conn, d, ed2k.OpHashSetAnswer)
		if err != nil {
			return fmt.Errorf("hashset: %w", err)
		}
		hs, err := ed2k.ParseHashSet(p.Payload)
		if err != nil {
			return fmt.Errorf("parse hashset (%d bytes): %w", len(p.Payload), err)
		}
		d.mu.Lock()
		d.PartHashes = hs.Hashes
		d.mu.Unlock()
	}

	// Ask the peer for additional sources while we wait for an upload slot.
	requestPeerSources(conn, d.Hash)

	// Request an upload slot.
	if err := sendPeer(conn, wire.ProtocolED2K, ed2k.OpStartUploadReq, hashBytes(d.Hash)); err != nil {
		return err
	}
	if err := waitForUploadSlot(conn, d, e, peerAddr, peerUDP, peerVer); err != nil {
		return err
	}

	// Download parts until another worker has claimed them all.
	for {
		i, ok := d.claimPart()
		if !ok {
			return nil
		}
		partStart, partEnd := d.partRange(i)
		if err := e.downloadPart(conn, d, f, i, partStart, partEnd); err != nil {
			d.releasePart(i)
			return err
		}
		e.completePart(d, i)
	}
}

func (e *Engine) downloadPart(conn net.Conn, d *Download, f *os.File, partIndex int, partStart, partEnd uint64) error {
	for blockStart := partStart; blockStart <= partEnd; {
		req := ed2k.RequestParts{Hash: d.Hash}
		count := 0
		for count < 3 && blockStart <= partEnd {
			blockEnd := blockStart + hash.BlockSize - 1
			if blockEnd > partEnd {
				blockEnd = partEnd
			}
			req.Starts[count] = uint32(blockStart)
			req.Ends[count] = uint32(blockEnd)
			req.Valid[count] = true
			count++
			blockStart = blockEnd + 1
		}
		if err := sendPeer(conn, wire.ProtocolED2K, ed2k.OpRequestParts, req.Marshal()); err != nil {
			return err
		}
		e.log.Debug("request parts", "part", partIndex, "starts", req.Starts, "ends", req.Ends)
		// A peer may send the requested blocks in any order, and may split
		// each block into several OP_SENDINGPART packets. Track the next
		// expected offset for every requested block instead of assuming
		// the blocks arrive in request order.
		want := make([]uint32, count)
		done := make([]bool, count)
		for j := 0; j < count; j++ {
			want[j] = req.Starts[j]
		}
		remaining := count
		emptyChunks := 0
		pendingCompressed := make(map[uint32]*compressedBuffer)
		for remaining > 0 {
			sp, err := e.readPartChunk(conn, d, pendingCompressed)
			if err != nil {
				return fmt.Errorf("part %d: %w", partIndex, err)
			}
			if sp.Hash != d.Hash {
				return errors.New("block for a different file")
			}
			idx := -1
			for j := 0; j < count; j++ {
				if !done[j] && sp.Start == want[j] && sp.End <= req.Ends[j] {
					idx = j
					break
				}
			}
			if idx < 0 {
				if sp.Start == 0 && sp.End == 0 && len(sp.Data) <= 1 && emptyChunks < 3 {
					emptyChunks++
					e.log.Debug("ignoring empty chunk", "part", partIndex, "peer", conn.RemoteAddr().String())
					continue
				}
				return fmt.Errorf("unexpected chunk %d-%d (part %d, expected one of %v)", sp.Start, sp.End, partIndex, want)
			}
			e.downLimiter.wait(len(sp.Data))
			if _, err := f.WriteAt(sp.Data, int64(sp.Start)); err != nil {
				return fmt.Errorf("%w: %v", errDiskWrite, err)
			}
			e.log.Debug("recv part chunk", "part", partIndex, "start", sp.Start, "end", sp.End, "bytes", len(sp.Data))
			e.recordDownloadTransfer(conn, int64(len(sp.Data)))
			want[idx] = sp.End + 1
			if want[idx] > req.Ends[idx] {
				done[idx] = true
				remaining--
			}
			d.mu.Lock()
			d.State = DownloadDownloading
			d.mu.Unlock()
			e.emitDownloads()
		}
	}

	// Verify this part.
	if partIndex < len(d.PartHashes) {
		want := d.PartHashes[partIndex]
		got, err := hashPart(f, int64(partStart), int64(partEnd-partStart+1))
		if err != nil {
			return fmt.Errorf("%w: %v", errDiskWrite, err)
		}
		if got != want {
			return fmt.Errorf("part %d hash mismatch: got %s want %s", partIndex, got, want)
		}
	}
	return nil
}

func waitForUploadSlot(conn net.Conn, d *Download, e *Engine, peerAddr string, peerUDP uint16, peerVer uint8) error {
	interval := e.cfg.ReaskInterval
	if interval <= 0 {
		interval = 60 * time.Second
	}
	for {
		p, err := readPacketTimeout(conn, interval)
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				// Peers sometimes ignore the first source request or only
				// answer it once the connection has settled; ask again while
				// we wait in their queue.
				requestPeerSources(conn, d.Hash)
				e.sendReask(d, peerAddr, peerUDP, peerVer)
				continue
			}
			return err
		}
		if e.handleSUIPacket(conn, p) {
			continue
		}
		if e.handlePeerFileDesc(d, p) {
			continue
		}
		switch p.Opcode {
		case ed2k.OpAcceptUploadReq:
			return nil
		case ed2k.OpQueueRanking:
			q, _ := ed2k.ParseQueueRanking(p.Payload)
			d.mu.Lock()
			d.State = DownloadQueuedPeer
			if q != nil {
				d.QueueRank = q.Rank
			}
			rank := d.QueueRank
			d.mu.Unlock()
			e.emitDownloads()
			e.log.Debug("peer queue rank", "hash", d.Hash.String(), "rank", rank)
		case ed2k.OpQueueRank:
			if len(p.Payload) >= 4 {
				rank := binary.LittleEndian.Uint32(p.Payload[:4])
				d.mu.Lock()
				d.State = DownloadQueuedPeer
				d.QueueRank = uint16(rank)
				d.mu.Unlock()
				e.emitDownloads()
			}
		case ed2k.OpOutOfPartReqs:
			// Go back to the queue and ask again.
			requestPeerSources(conn, d.Hash)
			if err := sendPeer(conn, wire.ProtocolED2K, ed2k.OpStartUploadReq, hashBytes(d.Hash)); err != nil {
				return err
			}
		case ed2k.OpCancelTransfer:
			return errors.New("peer cancelled the transfer")
		case ed2k.OpAnswerSources:
			e.handleSourceExchangeAnswer(p.Payload, false)
		case ed2k.OpAnswerSources2:
			e.handleSourceExchangeAnswer(p.Payload, true)
		default:
			// Ignore eMule info and other control packets.
		}
	}
}

type compressedBuffer struct {
	size uint32
	data []byte
}

// readPartChunk reads the next complete data chunk for a download, accepting
// plain OP_SENDINGPART and reassembling eMule OP_COMPRESSEDPART streams that
// may be split across several packets with the same start and packed size.
func (e *Engine) readPartChunk(conn net.Conn, d *Download, pending map[uint32]*compressedBuffer) (*ed2k.SendingPart, error) {
	expected := d.Hash
	for {
		p, err := readPacket(conn)
		if err != nil {
			return nil, err
		}
		if e.handleSUIPacket(conn, p) {
			continue
		}
		if e.handlePeerFileDesc(d, p) {
			continue
		}
		switch p.Opcode {
		case ed2k.OpSendingPart:
			return ed2k.ParseSendingPart(p.Payload)
		case ed2k.OpCompressedPart:
			cp, err := ed2k.ParseCompressedPart(p.Payload)
			if err != nil {
				return nil, fmt.Errorf("parse compressed part: %w", err)
			}
			if cp.Hash != expected {
				return nil, errors.New("block for a different file")
			}
			if cp.Size > 1<<20 {
				return nil, fmt.Errorf("compressed part too large: %d", cp.Size)
			}
			if pending == nil {
				pending = make(map[uint32]*compressedBuffer)
			}
			buf := pending[cp.Start]
			if buf == nil {
				buf = &compressedBuffer{size: cp.Size}
				pending[cp.Start] = buf
			} else if buf.size != cp.Size {
				return nil, fmt.Errorf("compressed part size changed for offset %d", cp.Start)
			}
			if len(buf.data)+len(cp.Data) > int(buf.size) {
				return nil, fmt.Errorf("compressed part overflow at offset %d", cp.Start)
			}
			buf.data = append(buf.data, cp.Data...)
			if len(buf.data) < int(buf.size) {
				continue
			}
			delete(pending, cp.Start)
			raw, err := inflatePart(cp.Hash, expected, cp.Start, buf.data)
			if err != nil {
				return nil, err
			}
			end := uint64(cp.Start) + uint64(len(raw)) - 1
			if end > uint64(^uint32(0)) {
				return nil, errors.New("compressed part range overflow")
			}
			return &ed2k.SendingPart{Hash: cp.Hash, Start: cp.Start, End: uint32(end), Data: raw}, nil
		case ed2k.OpCompressedPart64:
			cp, err := ed2k.ParseCompressedPart64(p.Payload)
			if err != nil {
				return nil, fmt.Errorf("parse compressed part64: %w", err)
			}
			if cp.Start > uint64(^uint32(0)) {
				return nil, errors.New("compressed part64 offset too large")
			}
			if cp.Size > 1<<20 {
				return nil, fmt.Errorf("compressed part64 too large: %d", cp.Size)
			}
			start32 := uint32(cp.Start)
			if pending == nil {
				pending = make(map[uint32]*compressedBuffer)
			}
			buf := pending[start32]
			if buf == nil {
				buf = &compressedBuffer{size: cp.Size}
				pending[start32] = buf
			} else if buf.size != cp.Size {
				return nil, fmt.Errorf("compressed part size changed for offset %d", start32)
			}
			if len(buf.data)+len(cp.Data) > int(buf.size) {
				return nil, fmt.Errorf("compressed part overflow at offset %d", start32)
			}
			buf.data = append(buf.data, cp.Data...)
			if len(buf.data) < int(buf.size) {
				continue
			}
			delete(pending, start32)
			raw, err := inflatePart(cp.Hash, expected, start32, buf.data)
			if err != nil {
				return nil, err
			}
			end := cp.Start + uint64(len(raw)) - 1
			if end > uint64(^uint32(0)) {
				return nil, errors.New("compressed part64 range overflow")
			}
			return &ed2k.SendingPart{Hash: cp.Hash, Start: start32, End: uint32(end), Data: raw}, nil
		case ed2k.OpAnswerSources:
			e.handleSourceExchangeAnswer(p.Payload, false)
		case ed2k.OpAnswerSources2:
			e.handleSourceExchangeAnswer(p.Payload, true)
		case ed2k.OpCancelTransfer:
			return nil, errors.New("peer cancelled the transfer")
		case ed2k.OpFileReqAnsNoFil, ed2k.OpFileNotFound:
			return nil, errors.New("peer does not have the file")
		case ed2k.OpEmuleInfo, ed2k.OpEmuleInfoAnswer, ed2k.OpQueueRanking, ed2k.OpQueueRank, ed2k.OpOutOfPartReqs:
			// Control traffic that may arrive while a part is being sent.
		default:
			// Ignore unsolicited control packets rather than failing the transfer.
		}
	}
}

func inflatePart(got, expected hash.Hash, start uint32, compressed []byte) ([]byte, error) {
	if got != expected {
		return nil, errors.New("block for a different file")
	}
	zr, err := zlib.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, fmt.Errorf("compressed part zlib: %w", err)
	}
	defer zr.Close()
	raw, err := io.ReadAll(io.LimitReader(zr, 16<<20+1))
	if err != nil {
		return nil, fmt.Errorf("compressed part inflate: %w", err)
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("compressed part %d empty", start)
	}
	if len(raw) > 16<<20 {
		return nil, errors.New("compressed part too large")
	}
	return raw, nil
}

func (e *Engine) readUntilPeer(conn net.Conn, d *Download, opcode byte) (*wire.Packet, error) {
	for {
		p, err := readPacket(conn)
		if err != nil {
			return nil, err
		}
		if e.handleSUIPacket(conn, p) {
			continue
		}
		if e.handlePeerFileDesc(d, p) {
			continue
		}
		if p.Opcode == opcode {
			return p, nil
		}
		switch p.Opcode {
		case ed2k.OpAnswerSources:
			e.handleSourceExchangeAnswer(p.Payload, false)
		case ed2k.OpAnswerSources2:
			e.handleSourceExchangeAnswer(p.Payload, true)
		case ed2k.OpEmuleInfo, ed2k.OpQueueRanking, ed2k.OpQueueRank:
			// Control traffic that can legitimately precede the answer.
		default:
			// Ignore unsolicited control packets rather than failing a
			// download because a peer sent an optional extension.
		}
	}
}

func readUntil(conn net.Conn, opcode byte) (*wire.Packet, error) {
	for {
		p, err := readPacket(conn)
		if err != nil {
			return nil, err
		}
		if p.Opcode == opcode {
			return p, nil
		}
		if p.Opcode == ed2k.OpFileReqAnsNoFil {
			return nil, errors.New("peer does not have the file")
		}
	}
}

func readPacket(conn net.Conn) (*wire.Packet, error) {
	return readPacketTimeout(conn, 2*time.Minute)
}

func readPacketTimeout(conn net.Conn, d time.Duration) (*wire.Packet, error) {
	conn.SetReadDeadline(time.Now().Add(d))
	p, err := wire.ReadTCP(conn)
	if err != nil {
		return nil, err
	}
	if p.IsPacked() {
		u, err := p.Unpack(wire.MaxDecompressed, wire.ProtocolED2K)
		if err != nil {
			return nil, err
		}
		p = u
	}
	return p, nil
}

func requestPeerSources(conn net.Conn, h hash.Hash) {
	// SX1 is deprecated but still answered by old clients; SX2 (version 4
	// request, aMule/eMule layout: version + reserved uint16 + hash) is
	// answered by modern clients and carries user hashes in the reply.
	_ = sendPeer(conn, wire.ProtocolEMule, ed2k.OpRequestSources, hashBytes(h))
	sx2 := make([]byte, 0, 19)
	sx2 = append(sx2, 4, 0, 0)
	sx2 = append(sx2, hashBytes(h)...)
	_ = sendPeer(conn, wire.ProtocolEMule, ed2k.OpRequestSources2, sx2)
}

func sendPeer(conn net.Conn, protocol, opcode byte, payload []byte) error {
	p := &wire.Packet{Protocol: protocol, Opcode: opcode, Payload: payload}
	raw, err := p.MarshalTCP()
	if err != nil {
		return err
	}
	conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	_, err = conn.Write(raw)
	return err
}

func hashBytes(h hash.Hash) []byte {
	b := make([]byte, 16)
	copy(b, h[:])
	return b
}

func allPartsAvailable(fs *ed2k.FileStatus) bool {
	if fs.Parts == 0 {
		return true
	}
	for i := 0; i < int(fs.Parts); i++ {
		byteIdx := i / 8
		if byteIdx >= len(fs.Bits) {
			return false
		}
		if fs.Bits[byteIdx]&(1<<uint(i%8)) == 0 {
			return false
		}
	}
	return true
}

func hashPart(f *os.File, offset, size int64) (hash.Hash, error) {
	h := hash.Sum(nil)
	buf := make([]byte, 1<<20)
	var all []byte
	remaining := size
	pos := offset
	for remaining > 0 {
		n := int64(len(buf))
		if remaining < n {
			n = remaining
		}
		read, err := f.ReadAt(buf[:n], pos)
		if err != nil && err != io.EOF {
			return h, err
		}
		if read == 0 {
			return h, io.ErrUnexpectedEOF
		}
		all = append(all, buf[:read]...)
		pos += int64(read)
		remaining -= int64(read)
	}
	return hash.Sum(all), nil
}

func verifyFile(path string, size uint64, want hash.Hash) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	got, _, err := hash.File(f, size)
	if err != nil {
		return err
	}
	if !got.Equal(want) {
		return fmt.Errorf("file hash mismatch: got %s want %s", got, want)
	}
	return nil
}

func (d *Download) tempDir() string {
	if d.TempDir != "" {
		return d.TempDir
	}
	return d.Dir
}

func (d *Download) partPath() string {
	return filepath.Join(d.tempDir(), d.Hash.String()+".part")
}

func finalPath(dir, name string, h hash.Hash) (string, error) {
	name = link.SanitizeName(name)
	if name == "" {
		name = h.String()
	}
	path := filepath.Join(dir, name)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return path, nil
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 1; i < 1000; i++ {
		candidate := filepath.Join(dir, fmt.Sprintf("%s.%d%s", base, i, ext))
		if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
			return candidate, nil
		}
	}
	return "", errors.New("cannot find a free destination name")
}
