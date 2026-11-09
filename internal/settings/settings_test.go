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
