package torrent

import (
	"time"

	"github.com/anacrolix/dht/v2"
	bt "github.com/anacrolix/torrent"
)

// NodeStatus is the public health view of our BitTorrent node.
type NodeStatus struct {
	Enabled     bool      `json:"enabled"`
	Running     bool      `json:"running"`
	Port        int       `json:"port"`
	PeerLimit   int       `json:"peer_limit"`
	DHTEnabled  bool      `json:"dht_enabled"`
	DHTActive   bool      `json:"dht_active"`
	DHTNodes    int       `json:"dht_nodes"`
	DHTGood     int       `json:"dht_good_nodes"`
	PEX         bool      `json:"pex"`
	UTP         bool      `json:"utp"`
	Seeding     bool      `json:"seeding_enabled"`
	Torrents    int       `json:"torrents"`
	Active      int       `json:"active"`
	SeedingNow  int       `json:"seeding"`
	Peers       int       `json:"peers"`
	Inbound     int       `json:"inbound_peers"`
	Outbound    int       `json:"outbound_peers"`
	InboundSeen bool      `json:"inbound_seen"`
	Download    uint64    `json:"download_speed"`
	Upload      uint64    `json:"upload_speed"`
	Downloaded  uint64    `json:"downloaded"`
	Uploaded    uint64    `json:"uploaded"`
	Error       string    `json:"error,omitempty"`
	Updated     time.Time `json:"updated"`
}

// Status returns the current health and reachability view of the BitTorrent
// node. It is safe to call even when BitTorrent is disabled or not started.
func (m *Manager) Status() NodeStatus {
	if m == nil {
		return NodeStatus{Updated: time.Now()}
	}
	st := NodeStatus{
		Enabled:    m.cfg.Enabled,
		Port:       m.cfg.ListenPort,
		PeerLimit:  m.cfg.MaxPeers,
		DHTEnabled: m.cfg.DHT,
		PEX:        m.cfg.PEX,
		UTP:        m.cfg.UTP,
		Seeding:    m.cfg.Seed,
		Updated:    time.Now(),
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	cl := m.client
	if !m.cfg.Enabled || m.closed {
		return st
	}
	if !m.started || cl == nil {
		return st
	}
	st.Running = true
	if port := cl.LocalPort(); port > 0 {
		st.Port = port
	}
	if m.cfg.DHT {
		servers := cl.DhtServers()
		st.DHTActive = len(servers) > 0
		for _, srv := range servers {
			if srv == nil {
				continue
			}
			if raw, ok := srv.Stats().(dht.ServerStats); ok {
				st.DHTNodes += raw.Nodes
				st.DHTGood += raw.GoodNodes
			}
		}
	}
	for _, rec := range m.records {
		snap := m.snapshotLocked(rec)
		st.Torrents++
		switch snap.State {
		case StateDownloading, StateFetchingMetadata, StateVerifying:
			st.Active++
		}
		if snap.State == StateComplete && snap.Seeding {
			st.SeedingNow++
		}
		st.Download += snap.Speed
		st.Upload += snap.UploadSpeed
		if rec.t == nil {
			continue
		}
		for _, pc := range rec.t.PeerConns() {
			st.Peers++
			if pc.Discovery == bt.PeerSourceIncoming {
				st.Inbound++
				m.inboundSeen.Store(true)
			} else {
				st.Outbound++
			}
		}
	}
	st.InboundSeen = m.inboundSeen.Load()
	if stats := cl.Stats(); stats.BytesReadUsefulData.Int64() > 0 || stats.BytesWrittenData.Int64() > 0 {
		st.Downloaded = uint64(max64(stats.BytesReadUsefulData.Int64(), 0))
		st.Uploaded = uint64(max64(stats.BytesWrittenData.Int64(), 0))
	}
	return st
}
