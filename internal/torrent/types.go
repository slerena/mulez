package torrent

import (
	"time"

	"mulez/internal/safety"
)

// Network is the normalized network name used by the common transfer model.
const Network = "Torrent"

// Normalized torrent states.
const (
	StateQueued           = "queued"
	StateFetchingMetadata = "fetching_metadata"
	StateDownloading      = "downloading"
	StateVerifying        = "verifying"
	StateComplete         = "complete"
	StatePaused           = "paused"
	StateError            = "error"
)

// Snapshot is the public view of a torrent. It intentionally mirrors the
// common transfer fields used by the web API.
type Snapshot struct {
	ID           string         `json:"id"`
	Hash         string         `json:"hash"`
	Network      string         `json:"network"`
	Name         string         `json:"name"`
	Size         uint64         `json:"size"`
	Done         uint64         `json:"done"`
	State        string         `json:"state"`
	Error        string         `json:"error,omitempty"`
	Speed        uint64         `json:"speed"`
	UploadSpeed  uint64         `json:"upload_speed,omitempty"`
	Uploaded     uint64         `json:"uploaded"`
	Ratio        float64        `json:"ratio"`
	Peers        int            `json:"peers"`
	Seeds        int            `json:"seeds"`
	Files        int            `json:"files"`
	Sources      int            `json:"sources"`
	Parts        int            `json:"parts"`
	PartsDone    int            `json:"parts_done"`
	PartsMap     []int          `json:"parts_map,omitempty"`
	AddedAt      time.Time      `json:"added_at,omitempty"`
	Path         string         `json:"path,omitempty"`
	Dir          string         `json:"dir,omitempty"`
	Paused       bool           `json:"paused,omitempty"`
	Seeding      bool           `json:"seeding,omitempty"`
	SpeedHistory []SpeedPoint   `json:"speed_history,omitempty"`
	Safety       *safety.Report `json:"safety,omitempty"`
}

// SpeedPoint is one sample of transfer speed.
type SpeedPoint struct {
	At       time.Time `json:"at"`
	Download uint64    `json:"download"`
	Upload   uint64    `json:"upload"`
}

// FileSnapshot describes one file inside a torrent.
type FileSnapshot struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Size      uint64 `json:"size"`
	Done      uint64 `json:"done"`
	Selected  bool   `json:"selected"`
	Priority  string `json:"priority"`
	Parts     int    `json:"parts"`
	PartsDone int    `json:"parts_done"`
	PartsMap  []int  `json:"parts_map,omitempty"`
}

// PeerSnapshot describes one connected BitTorrent peer.
type PeerSnapshot struct {
	Addr         string  `json:"addr"`
	Client       string  `json:"client,omitempty"`
	Progress     float64 `json:"progress"`
	Pieces       int     `json:"pieces"`
	DownloadRate uint64  `json:"download_rate"`
	UploadRate   uint64  `json:"upload_rate"`
	Encrypted    bool    `json:"encrypted,omitempty"`
}

// TrackerSnapshot describes one tracker declared by a torrent.
type TrackerSnapshot struct {
	URL          string    `json:"url"`
	Tier         int       `json:"tier"`
	Status       string    `json:"status"`
	Error        string    `json:"error,omitempty"`
	Peers        int       `json:"peers,omitempty"`
	Seeders      int       `json:"seeders,omitempty"`
	Leechers     int       `json:"leechers,omitempty"`
	LastResponse time.Time `json:"last_response,omitempty"`
}
