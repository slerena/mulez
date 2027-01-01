package torrent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	bt "github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/tracker"
	"github.com/anacrolix/torrent/types/infohash"
)

// SourceReport summarizes one manual source hunt.
type SourceReport struct {
	StartedAt         time.Time `json:"started_at"`
	FinishedAt        time.Time `json:"finished_at"`
	Trackers          int       `json:"trackers"`
	TrackersOK        int       `json:"trackers_ok"`
	TrackerErrors     int       `json:"tracker_errors"`
	Seeders           int       `json:"seeders"`
	Leechers          int       `json:"leechers"`
	PeersFromTrackers int       `json:"peers_from_trackers"`
	PeersFromCache    int       `json:"peers_from_cache"`
	PeersAdded        int       `json:"peers_added"`
	CacheSize         int       `json:"cache_size"`
	DHT               bool      `json:"dht"`
	PEX               bool      `json:"pex"`
}

type trackerHuntResult struct {
	url      string
	seeders  int
	leechers int
	peers    []string
	err      error
}

var dhtBootstrapNodes = []string{
	"router.bittorrent.com:6881",
	"router.utorrent.com:6881",
	"dht.transmissionbt.com:6881",
	"dht.libtorrent.org:25401",
}

// FindSources forces tracker announces, refreshes DHT and probes the global
// cross-torrent peer cache against this torrent.
func (m *Manager) FindSources(ctx context.Context, id string) (SourceReport, error) {
	if err := m.available(); err != nil {
		return SourceReport{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rec, err := m.find(id)
	if err != nil {
		return SourceReport{}, err
	}
	m.mu.RLock()
	t := rec.t
	if t == nil {
		m.mu.RUnlock()
		return SourceReport{}, errors.New("torrent not ready")
	}
	if infoReady(t) == nil {
		m.mu.RUnlock()
		return SourceReport{}, errors.New("torrent metadata not ready")
	}
	mi := t.Metainfo()
	private := false
	if info := t.Info(); info != nil && info.Private != nil {
		private = *info.Private
	}
	peerID := m.client.PeerID()
	port := m.client.LocalPort()
	stats := t.Stats()
	written := stats.BytesWrittenData
	downloaded := t.BytesCompleted()
	left := t.Length() - downloaded
	if left < 0 {
		left = 0
	}
	ih := rec.ih
	lists := mi.UpvertedAnnounceList()
	trackers := make([]string, 0)
	seenTrackers := map[string]bool{}
	for _, urls := range lists {
		for _, u := range urls {
			if u != "" && !seenTrackers[u] {
				seenTrackers[u] = true
				trackers = append(trackers, u)
			}
		}
	}
	for _, u := range rec.extraTrackers {
		if u != "" && !seenTrackers[u] {
			seenTrackers[u] = true
			trackers = append(trackers, u)
		}
	}
	m.mu.RUnlock()

	report := SourceReport{
		StartedAt: time.Now(), Trackers: len(trackers),
		DHT: m.cfg.DHT && !private, PEX: m.cfg.PEX && !private,
	}
	if report.DHT {
		m.client.AddDhtNodes(dhtBootstrapNodes)
	}

	// Reuse peers observed in every torrent. This is the practical version of
	// "ask another torrent": peers are processes and may serve several swarms.
	// Private torrents must not leak their infohash to unrelated peers.
	if !private {
		m.rememberPeers()
	}
	existing := make(map[string]bool)
	for _, p := range t.KnownSwarm() {
		existing[p.Addr.String()] = true
	}
	var peers []string
	if !private {
		peers = m.cachedPeers()
	}
	var infos []bt.PeerInfo
	seenPeer := map[string]bool{}
	for _, addr := range peers {
		if existing[addr] || seenPeer[addr] {
			continue
		}
		seenPeer[addr] = true
		if p, ok := peerInfo(addr); ok {
			infos = append(infos, p)
			if len(infos) >= 200 {
				break
			}
		}
	}
	report.PeersFromCache = len(infos)
	report.CacheSize = m.cacheSize()
	if len(infos) > 0 {
		report.PeersAdded = t.AddPeers(infos)
	}

	// Force every tracker announce, plus a scrape for seeders/leechers.
	results := make(chan trackerHuntResult, len(trackers))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, url := range trackers {
		url := url
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results <- m.huntTracker(ctx, ih, url, peerID, port, downloaded, written.Int64(), left)
		}()
	}
	go func() { wg.Wait(); close(results) }()

	for res := range results {
		if res.err != nil {
			report.TrackerErrors++
			continue
		}
		report.TrackersOK++
		report.Seeders += res.seeders
		report.Leechers += res.leechers
		report.PeersFromTrackers += len(res.peers)
		if len(res.peers) > 0 {
			var ps []bt.PeerInfo
			for _, a := range res.peers {
				if p, ok := peerInfo(a); ok {
					ps = append(ps, p)
				}
			}
			if len(ps) > 0 {
				report.PeersAdded += t.AddPeers(ps)
			}
		}
	}
	report.FinishedAt = time.Now()
	m.rememberPeers()
	report.CacheSize = m.cacheSize()
	return report, nil
}

func (m *Manager) huntTracker(ctx context.Context, ih metainfo.Hash, url string, peerID bt.PeerID, port int, downloaded, uploaded, left int64) trackerHuntResult {
	res := trackerHuntResult{url: url}
	client, err := tracker.NewClient(url, tracker.NewClientOpts{Slogger: m.log})
	if err != nil {
		res.err = err
		m.setTrackerError(ih.HexString(), url, err)
		return res
	}
	defer client.Close()
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ann, err := client.Announce(runCtx, tracker.AnnounceRequest{
		InfoHash: infohash.T(ih), PeerId: peerID, Port: uint16(port),
		Downloaded: downloaded, Uploaded: uploaded, Left: left,
		Event: tracker.None, NumWant: 200,
	}, tracker.AnnounceOpt{})
	if err != nil {
		res.err = err
		m.setTrackerError(ih.HexString(), url, err)
		return res
	}
	res.seeders = int(ann.Seeders)
	res.leechers = int(ann.Leechers)
	for _, p := range ann.Peers {
		res.peers = append(res.peers, p.String())
	}
	if scrape, err := client.Scrape(runCtx, []infohash.T{infohash.T(ih)}); err == nil && len(scrape) > 0 {
		res.seeders = int(scrape[0].Seeders)
		res.leechers = int(scrape[0].Leechers)
	}
	m.setTrackerSuccess(ih.HexString(), url, len(res.peers), res.seeders, res.leechers)
	return res
}

func (m *Manager) setTrackerSuccess(infoHash, url string, peers, seeders, leechers int) {
	m.trackerMu.Lock()
	defer m.trackerMu.Unlock()
	byURL := m.trackerStatus[strings.ToLower(infoHash)]
	if byURL == nil {
		byURL = make(map[string]trackerState)
		m.trackerStatus[strings.ToLower(infoHash)] = byURL
	}
	byURL[url] = trackerState{
		status: "ok", last: time.Now(), peers: peers, seeders: seeders, leechers: leechers,
	}
}

// AddPeers injects manual peer addresses into a torrent.
func (m *Manager) AddPeers(id string, addrs []string) (int, error) {
	if err := m.available(); err != nil {
		return 0, err
	}
	if len(addrs) == 0 {
		return 0, errors.New("at least one peer is required")
	}
	rec, err := m.find(id)
	if err != nil {
		return 0, err
	}
	m.mu.RLock()
	t := rec.t
	m.mu.RUnlock()
	if t == nil {
		return 0, errors.New("torrent not ready")
	}
	infos := make([]bt.PeerInfo, 0, len(addrs))
	seen := map[string]bool{}
	for _, raw := range addrs {
		raw = strings.TrimSpace(raw)
		if raw == "" || seen[raw] {
			continue
		}
		seen[raw] = true
		if p, ok := peerInfo(raw); ok {
			infos = append(infos, p)
		}
	}
	if len(infos) == 0 {
		return 0, errors.New("no valid peers")
	}
	n := t.AddPeers(infos)
	m.rememberPeers()
	for _, p := range infos {
		m.cachePeer(p.Addr.String())
	}
	return n, nil
}

// AddTrackers appends tracker URLs to a torrent and persists them.
func (m *Manager) AddTrackers(id string, urls []string) (int, error) {
	if err := m.available(); err != nil {
		return 0, err
	}
	clean := make([]string, 0, len(urls))
	seen := map[string]bool{}
	for _, u := range urls {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] {
			continue
		}
		lower := strings.ToLower(u)
		if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "udp://") {
			return 0, fmt.Errorf("tracker no válido: %s", u)
		}
		seen[u] = true
		clean = append(clean, u)
	}
	if len(clean) == 0 {
		return 0, errors.New("at least one tracker is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	rec := m.records[normalizeID(id)]
	if rec == nil || rec.t == nil {
		return 0, errors.New("torrent not found")
	}
	rec.t.AddTrackers([][]string{clean})
	existing := map[string]bool{}
	for _, u := range rec.extraTrackers {
		existing[u] = true
	}
	for _, u := range clean {
		if !existing[u] {
			rec.extraTrackers = append(rec.extraTrackers, u)
		}
	}
	m.dirty = true
	m.saveLocked()
	return len(clean), nil
}

func (m *Manager) rememberPeers() {
	m.mu.RLock()
	torrents := make([]*bt.Torrent, 0, len(m.records))
	for _, rec := range m.records {
		if rec.t != nil {
			torrents = append(torrents, rec.t)
		}
	}
	m.mu.RUnlock()
	for _, t := range torrents {
		for _, p := range t.KnownSwarm() {
			m.cachePeer(p.Addr.String())
		}
		for _, p := range t.PeerConns() {
			m.cachePeer(p.RemoteAddr.String())
		}
	}
}

func (m *Manager) cachePeer(addr string) {
	if _, ok := peerInfo(addr); !ok {
		return
	}
	m.peerMu.Lock()
	defer m.peerMu.Unlock()
	if m.peerCache == nil {
		m.peerCache = make(map[string]time.Time)
	}
	m.peerCache[addr] = time.Now()
	if len(m.peerCache) > 8192 {
		for k := range m.peerCache {
			delete(m.peerCache, k)
			if len(m.peerCache) <= 7000 {
				break
			}
		}
	}
}

func (m *Manager) cachedPeers() []string {
	m.peerMu.Lock()
	defer m.peerMu.Unlock()
	all := make([]string, 0, len(m.peerCache))
	for addr := range m.peerCache {
		all = append(all, addr)
	}
	sort.Strings(all)
	return all
}

func (m *Manager) cacheSize() int {
	m.peerMu.Lock()
	defer m.peerMu.Unlock()
	return len(m.peerCache)
}

func peerInfo(addr string) (bt.PeerInfo, bool) {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return bt.PeerInfo{}, false
	}
	ip := net.ParseIP(host)
	port, err := net.LookupPort("tcp", portStr)
	if err != nil || ip == nil || port <= 0 || port > 65535 {
		return bt.PeerInfo{}, false
	}
	return bt.PeerInfo{Addr: &net.TCPAddr{IP: ip, Port: port}}, true
}

// SeededPaths returns the absolute paths of complete files belonging to
// torrents that are currently seeding (enabled and not paused).
func (m *Manager) SeededPaths() []string {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []string
	for _, rec := range m.records {
		if !rec.seed || rec.paused || rec.t == nil || infoReady(rec.t) == nil {
			continue
		}
		for _, f := range rec.t.Files() {
			if f.Length() <= 0 || f.BytesCompleted() < f.Length() {
				continue
			}
			out = append(out, filepath.Join(rec.dir, filepath.FromSlash(f.Path())))
		}
	}
	return out
}

// IncompletePaths returns the files of torrents that are still downloading.
// The eD2k share scanner uses it to avoid publishing half-written files.
func (m *Manager) IncompletePaths() []string {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	torrents := make([]*bt.Torrent, 0, len(m.records))
	for _, rec := range m.records {
		if rec.t != nil {
			torrents = append(torrents, rec.t)
		}
	}
	m.mu.RUnlock()
	var out []string
	for _, t := range torrents {
		if t.Info() == nil || t.BytesCompleted() >= t.Length() {
			continue
		}
		for _, f := range t.Files() {
			if f.BytesCompleted() >= f.Length() {
				continue
			}
			out = append(out, f.Path())
		}
	}
	return out
}
