// Package settings stores user-facing daemon settings.
//
// The web UI is the source of truth: the first run seeds this file from CLI
// flags, and later changes are written through the HTTP API. Some fields
// (ports, bind addresses, TLS) need a daemon restart; the API reports them.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

const CurrentVersion = 6

type Settings struct {
	Version              int    `json:"version"`
	ClientName           string `json:"client_name"`
	ListenAddr           string `json:"listen_addr"`
	UDPPort              uint16 `json:"udp_port"`
	APIAddr              string `json:"api_addr"`
	TLSCert              string `json:"tls_cert,omitempty"`
	TLSKey               string `json:"tls_key,omitempty"`
	DownloadDir          string `json:"download_dir"`
	TempDir              string `json:"temp_dir"`
	MaxPeersPerFile      int    `json:"max_peers_per_file"`
	MaxIncomingConns     int    `json:"max_incoming_connections"`
	MaxIncomingPerIP     int    `json:"max_incoming_per_ip"`
	MaxUploadSlots       int    `json:"max_upload_slots"`
	MaxUploadsPerIP      int    `json:"max_uploads_per_ip"`
	ReaskIntervalSeconds int    `json:"reask_interval_seconds"`
	DownloadLimitKBps    int    `json:"download_limit_kbps"`
	UploadLimitKBps      int    `json:"upload_limit_kbps"`
	ShareCompleted       bool   `json:"share_completed"`
	PowerShare           bool   `json:"powershare"`
	CreditsRequireSUI    bool   `json:"credits_require_sui"`
	Server               string `json:"server,omitempty"`
	ServerMet            string `json:"server_met,omitempty"`
	Theme                string `json:"theme"`
	Language             string `json:"language"`
	DebugEvents          bool   `json:"debug_events"`

	TorrentEnabled      bool   `json:"torrent_enabled"`
	TorrentDownloadDir  string `json:"torrent_download_dir"`
	TorrentListenPort   int    `json:"torrent_listen_port"`
	TorrentDHT          bool   `json:"torrent_dht"`
	TorrentPEX          bool   `json:"torrent_pex"`
	TorrentUTP          bool   `json:"torrent_utp"`
	TorrentSeed         bool   `json:"torrent_seed"`
	TorrentMaxPeers     int    `json:"torrent_max_peers"`
	TorrentIPFilterPath string `json:"torrent_ip_filter_path,omitempty"`

	DLNAEnabled      bool   `json:"dlna_enabled"`
	DLNAPort         int    `json:"dlna_port"`
	DLNAFriendlyName string `json:"dlna_friendly_name"`

	OpenSubtitlesAPIKey string   `json:"open_subtitles_api_key,omitempty"`
	SubtitleLanguages   []string `json:"subtitle_languages"`
	SubtitlesAuto       bool     `json:"subtitles_auto"`
	SubtitlePriority    []string `json:"subtitle_priority,omitempty"`
}

func Defaults() Settings {
	return Settings{
		Version:              CurrentVersion,
		ClientName:           "MuleZ",
		ListenAddr:           "0.0.0.0:12000",
		UDPPort:              12003,
		APIAddr:              "0.0.0.0:8080",
		DownloadDir:          "./downloads",
		TempDir:              "./temporal",
		MaxPeersPerFile:      4,
		MaxIncomingConns:     128,
		MaxIncomingPerIP:     8,
		MaxUploadSlots:       8,
		MaxUploadsPerIP:      2,
		ReaskIntervalSeconds: 60,
		ShareCompleted:       true,
		PowerShare:           true,
		CreditsRequireSUI:    false,
		Theme:                "dark",
		Language:             "es",
		TorrentDownloadDir:   "./downloads/torrents",
		TorrentListenPort:    51413,
		TorrentDHT:           true,
		TorrentPEX:           true,
		TorrentUTP:           true,
		TorrentSeed:          false,
		TorrentMaxPeers:      50,
		DLNAPort:             8200,
		DLNAFriendlyName:     "MuleZ",
		SubtitleLanguages:    []string{"es", "en"},
	}
}

type Store struct {
	path string
	mu   sync.RWMutex
	cur  Settings
}

func Open(path string, defaults Settings) (*Store, error) {
	s := &Store{path: path, cur: defaults}
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, err
		}
		if err := s.writeLocked(); err != nil {
			return nil, err
		}
		return s, nil
	}
	var st Settings
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("settings file %s: %w", path, err)
	}
	// v6 unified download/upload limits across eD2k, Kad and BitTorrent.
	// Read the old per-torrent limits for migration when no general limit was set.
	var legacyLimits struct {
		TorrentDownloadKBps int `json:"torrent_download_kbps"`
		TorrentUploadKBps   int `json:"torrent_upload_kbps"`
	}
	_ = json.Unmarshal(data, &legacyLimits)
	originalVersion := st.Version
	if st.Version == 0 {
		st.Version = 1
	}
	if st.Version < 2 {
		// v2 introduced BitTorrent. Keep the safe defaults for older files.
		st.TorrentDHT = true
		st.TorrentPEX = true
		st.TorrentUTP = true
		st.Version = 2
	}
	if st.Version < 3 {
		// v3 introduced the built-in DLNA server.
		if st.DLNAPort == 0 {
			st.DLNAPort = 8200
		}
		if st.DLNAFriendlyName == "" {
			st.DLNAFriendlyName = "MuleZ"
		}
		st.Version = 3
	}
	if st.Version < 4 {
		// v4 introduced the separate partial-download directory. Leave it
		// empty so mergeDefaults can apply the instance's data directory.
		st.Version = 4
	}
	if st.Version < 5 {
		// v5 introduced PowerShare and strict SUI-only credits.
		st.PowerShare = true
		st.Version = 5
	}
	if st.Version < 6 {
		if st.DownloadLimitKBps == 0 && legacyLimits.TorrentDownloadKBps > 0 {
			st.DownloadLimitKBps = legacyLimits.TorrentDownloadKBps
		}
		if st.UploadLimitKBps == 0 && legacyLimits.TorrentUploadKBps > 0 {
			st.UploadLimitKBps = legacyLimits.TorrentUploadKBps
		}
		st.Version = 6
	}
	mergeDefaults(&st, defaults)
	if err := Validate(st); err != nil {
		return nil, err
	}
	s.cur = st
	if originalVersion < CurrentVersion {
		if err := s.writeLocked(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Store) Get() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cur
}

func (s *Store) Set(st Settings) error {
	if st.Version == 0 {
		st.Version = CurrentVersion
	}
	if err := Validate(st); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.cur
	s.cur = st
	if err := s.writeLocked(); err != nil {
		s.cur = old
		return err
	}
	return nil
}

func (s *Store) Path() string { return s.path }

func (s *Store) writeLocked() error {
	data, err := json.MarshalIndent(s.cur, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".settings-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, s.path)
}

func mergeDefaults(st *Settings, d Settings) {
	if st.ClientName == "" {
		st.ClientName = d.ClientName
	}
	if st.ListenAddr == "" {
		st.ListenAddr = d.ListenAddr
	}
	if st.APIAddr == "" {
		st.APIAddr = d.APIAddr
	}
	if st.DownloadDir == "" {
		st.DownloadDir = d.DownloadDir
	}
	if st.TempDir == "" {
		st.TempDir = d.TempDir
	}
	if st.UDPPort == 0 {
		st.UDPPort = d.UDPPort
	}
	if st.MaxPeersPerFile == 0 {
		st.MaxPeersPerFile = d.MaxPeersPerFile
	}
	if st.MaxIncomingConns == 0 {
		st.MaxIncomingConns = d.MaxIncomingConns
	}
	if st.MaxIncomingPerIP == 0 {
		st.MaxIncomingPerIP = d.MaxIncomingPerIP
	}
	if st.MaxUploadSlots == 0 {
		st.MaxUploadSlots = d.MaxUploadSlots
	}
	if st.MaxUploadsPerIP == 0 {
		st.MaxUploadsPerIP = d.MaxUploadsPerIP
	}
	if st.ReaskIntervalSeconds == 0 {
		st.ReaskIntervalSeconds = d.ReaskIntervalSeconds
	}
	if st.Theme == "" {
		st.Theme = d.Theme
	}
	if st.Language == "" {
		st.Language = d.Language
	}
	if st.TorrentDownloadDir == "" {
		st.TorrentDownloadDir = d.TorrentDownloadDir
	}
	if st.TorrentListenPort == 0 {
		st.TorrentListenPort = d.TorrentListenPort
	}
	if st.TorrentMaxPeers == 0 {
		st.TorrentMaxPeers = d.TorrentMaxPeers
	}
	if st.DLNAPort == 0 {
		st.DLNAPort = d.DLNAPort
	}
	if st.DLNAFriendlyName == "" {
		st.DLNAFriendlyName = d.DLNAFriendlyName
	}
	if len(st.SubtitleLanguages) == 0 {
		st.SubtitleLanguages = append([]string(nil), d.SubtitleLanguages...)
	}
}

func Validate(st Settings) error {
	if strings.TrimSpace(st.ClientName) == "" {
		return errors.New("settings: client name is required")
	}
	if _, _, err := splitHostPort(st.ListenAddr); err != nil {
		return fmt.Errorf("settings: listen address: %w", err)
	}
	if _, _, err := splitHostPort(st.APIAddr); err != nil {
		return fmt.Errorf("settings: api address: %w", err)
	}
	if st.UDPPort == 0 {
		return errors.New("settings: UDP port is required")
	}
	if st.MaxPeersPerFile < 1 || st.MaxPeersPerFile > 32 {
		return errors.New("settings: max peers per file must be 1..32")
	}
	if st.MaxIncomingConns < 8 || st.MaxIncomingConns > 4096 {
		return errors.New("settings: max incoming connections must be 8..4096")
	}
	if st.MaxIncomingPerIP < 1 || st.MaxIncomingPerIP > 256 {
		return errors.New("settings: max incoming connections per IP must be 1..256")
	}
	if st.MaxUploadSlots < 1 || st.MaxUploadSlots > 64 {
		return errors.New("settings: max upload slots must be 1..64")
	}
	if st.MaxUploadsPerIP < 1 || st.MaxUploadsPerIP > 32 {
		return errors.New("settings: max uploads per IP must be 1..32")
	}
	if st.ReaskIntervalSeconds < 10 || st.ReaskIntervalSeconds > 86400 {
		return errors.New("settings: reask interval must be 10..86400 seconds")
	}
	if (st.TLSCert == "") != (st.TLSKey == "") {
		return errors.New("settings: TLS certificate and key must be set together")
	}
	if st.DownloadLimitKBps < 0 || st.UploadLimitKBps < 0 {
		return errors.New("settings: rate limits cannot be negative")
	}
	if st.TorrentListenPort < 1 || st.TorrentListenPort > 65535 {
		return errors.New("settings: torrent port must be 1..65535")
	}
	if st.TorrentMaxPeers < 1 || st.TorrentMaxPeers > 500 {
		return errors.New("settings: torrent max peers must be 1..500")
	}
	if st.TorrentEnabled {
		if strings.TrimSpace(st.TorrentDownloadDir) == "" {
			return errors.New("settings: torrent download directory is required")
		}
		_, listenPort, _ := splitHostPort(st.ListenAddr)
		if port, err := strconv.Atoi(listenPort); err == nil && (st.TorrentListenPort == port || st.TorrentListenPort == int(st.UDPPort)) {
			return errors.New("settings: torrent port must differ from eD2k TCP/UDP ports")
		}
	}
	if strings.TrimSpace(st.TempDir) == "" {
		return errors.New("settings: temp download directory is required")
	}
	if filepath.Clean(st.TempDir) == filepath.Clean(st.DownloadDir) {
		return errors.New("settings: temp directory must differ from download directory")
	}
	if st.DLNAEnabled {
		if strings.TrimSpace(st.DLNAFriendlyName) == "" {
			return errors.New("settings: DLNA friendly name is required")
		}
		if st.DLNAPort < 1 || st.DLNAPort > 65535 {
			return errors.New("settings: DLNA port must be 1..65535")
		}
		_, listenPort, _ := splitHostPort(st.ListenAddr)
		listenNum, _ := strconv.Atoi(listenPort)
		_, apiPort, _ := splitHostPort(st.APIAddr)
		apiNum, _ := strconv.Atoi(apiPort)
		if st.DLNAPort == listenNum || st.DLNAPort == int(st.UDPPort) || st.DLNAPort == apiNum || st.DLNAPort == 1900 {
			return errors.New("settings: DLNA port conflicts with another MuleZ port")
		}
	}
	switch st.Theme {
	case "dark", "light", "auto":
	default:
		return errors.New("settings: theme must be dark, light or auto")
	}
	if st.Language == "" {
		return errors.New("settings: language is required")
	}
	if len(st.SubtitleLanguages) == 0 {
		return errors.New("settings: at least one subtitle language is required")
	}
	for _, lang := range st.SubtitleLanguages {
		if !subtitleLanguageRe.MatchString(lang) {
			return fmt.Errorf("settings: invalid subtitle language %q", lang)
		}
	}
	return nil
}

var subtitleLanguageRe = regexp.MustCompile(`^[a-z]{2,3}(-[a-z0-9]{2,4})?$`)

func splitHostPort(addr string) (string, string, error) {
	if strings.TrimSpace(addr) == "" {
		return "", "", errors.New("empty address")
	}
	i := strings.LastIndex(addr, ":")
	if i < 0 || i == len(addr)-1 {
		return "", "", errors.New("missing port")
	}
	port := addr[i+1:]
	if _, err := strconv.Atoi(port); err != nil {
		return "", "", errors.New("invalid port")
	}
	return addr[:i], port, nil
}
