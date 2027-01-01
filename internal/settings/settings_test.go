package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoreRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := Open(path, Defaults())
	if err != nil {
		t.Fatal(err)
	}
	st := s.Get()
	st.MaxPeersPerFile = 6
	st.DownloadDir = "/tmp/downloads"
	st.Theme = "light"
	if err := s.Set(st); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(path, Defaults())
	if err != nil {
		t.Fatal(err)
	}
	got := s2.Get()
	if got.MaxPeersPerFile != 6 || got.DownloadDir != "/tmp/downloads" || got.Theme != "light" {
		t.Fatalf("got %+v", got)
	}
}

func TestValidate(t *testing.T) {
	st := Defaults()
	st.MaxPeersPerFile = 0
	if err := Validate(st); err == nil {
		t.Fatal("expected max peers error")
	}
	st = Defaults()
	st.UDPPort = 0
	if err := Validate(st); err == nil {
		t.Fatal("expected UDP port error")
	}
}

func TestDefaultConnectionLimits(t *testing.T) {
	st := Defaults()
	if st.MaxIncomingConns != 128 || st.MaxIncomingPerIP != 8 || st.MaxUploadSlots != 8 || st.MaxUploadsPerIP != 2 {
		t.Fatalf("unsafe defaults: %+v", st)
	}
	st.MaxIncomingConns = 7
	if err := Validate(st); err == nil {
		t.Fatal("expected max incoming connections error")
	}
	st = Defaults()
	st.MaxIncomingPerIP = 0
	if err := Validate(st); err == nil {
		t.Fatal("expected max incoming per IP error")
	}
}

func TestTorrentDefaultsAndValidation(t *testing.T) {
	st := Defaults()
	if st.TorrentEnabled || !st.TorrentDHT || !st.TorrentPEX || !st.TorrentUTP || st.TorrentSeed {
		t.Fatalf("unsafe torrent defaults: %+v", st)
	}
	st.TorrentEnabled = true
	st.TorrentListenPort = int(st.UDPPort)
	if err := Validate(st); err == nil {
		t.Fatal("expected torrent port conflict")
	}
	st = Defaults()
	st.TorrentMaxPeers = 0
	if err := Validate(st); err == nil {
		t.Fatal("expected torrent max peers error")
	}
	st = Defaults()
	st.TorrentDownloadDir = "/tmp/torrents"
	st.TorrentEnabled = true
	st.TorrentListenPort = 51413
	if err := Validate(st); err != nil {
		t.Fatalf("unexpected torrent settings error: %v", err)
	}
}

func TestDLNADefaultsAndValidation(t *testing.T) {
	st := Defaults()
	if st.DLNAEnabled || st.DLNAPort != 8200 || st.DLNAFriendlyName != "MuleZ" {
		t.Fatalf("unexpected DLNA defaults: %+v", st)
	}
	st.DLNAEnabled = true
	st.DLNAPort = 8080
	if err := Validate(st); err == nil {
		t.Fatal("expected DLNA/API port conflict")
	}
	st = Defaults()
	st.DLNAEnabled = true
	st.DLNAPort = 8200
	if err := Validate(st); err != nil {
		t.Fatalf("unexpected DLNA error: %v", err)
	}
}

func TestTempDirDefaultsAndValidation(t *testing.T) {
	st := Defaults()
	if st.TempDir == "" || st.TempDir == st.DownloadDir {
		t.Fatalf("invalid temp default: %q", st.TempDir)
	}
	st.TempDir = st.DownloadDir
	if err := Validate(st); err == nil {
		t.Fatal("expected temp/download conflict")
	}
}

func TestV5MigrationUnifiesLimits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	def := Defaults()
	// v5 file with a general download limit but only an old torrent upload limit.
	data := `{"version":5,"client_name":"MuleZ","listen_addr":"0.0.0.0:12000","udp_port":12003,"api_addr":"0.0.0.0:8080","download_dir":"./downloads","temp_dir":"./temporal","max_peers_per_file":4,"max_incoming_connections":128,"max_incoming_per_ip":8,"max_upload_slots":8,"max_uploads_per_ip":2,"reask_interval_seconds":60,"download_limit_kbps":1000,"upload_limit_kbps":0,"share_completed":true,"theme":"dark","language":"es","torrent_enabled":true,"torrent_download_dir":"./downloads/torrents","torrent_listen_port":51413,"torrent_dht":true,"torrent_pex":true,"torrent_utp":true,"torrent_max_peers":50,"torrent_download_kbps":500,"torrent_upload_kbps":120}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path, def)
	if err != nil {
		t.Fatal(err)
	}
	got := s.Get()
	if got.Version != CurrentVersion {
		t.Fatalf("version = %d", got.Version)
	}
	if got.DownloadLimitKBps != 1000 || got.UploadLimitKBps != 120 {
		t.Fatalf("unified limits = down %d up %d", got.DownloadLimitKBps, got.UploadLimitKBps)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "torrent_download_kbps") || strings.Contains(string(raw), "torrent_upload_kbps") {
		t.Fatalf("legacy torrent limits were not removed: %s", raw)
	}
}

func TestV4MigrationEnablesPowerShare(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	def := Defaults()
	st := def
	st.Version = 4
	st.PowerShare = false
	st.CreditsRequireSUI = false
	if err := (&Store{path: path, cur: def}).Set(def); err != nil {
		t.Fatal(err)
	}
	// Simulate a v4 file written before PowerShare existed.
	if err := os.WriteFile(path, []byte(`{"version":4,"client_name":"MuleZ","listen_addr":"0.0.0.0:12000","udp_port":12003,"api_addr":"0.0.0.0:8080","download_dir":"./downloads","temp_dir":"./temporal","max_peers_per_file":4,"max_incoming_connections":128,"max_incoming_per_ip":8,"max_upload_slots":8,"max_uploads_per_ip":2,"reask_interval_seconds":60,"share_completed":true,"theme":"dark","language":"es"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path, def)
	if err != nil {
		t.Fatal(err)
	}
	got := s.Get()
	if got.Version != CurrentVersion || !got.PowerShare || got.CreditsRequireSUI {
		t.Fatalf("v4 migration = %+v", got)
	}
}
