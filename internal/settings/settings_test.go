package settings

import (
	"path/filepath"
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
