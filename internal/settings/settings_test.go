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
