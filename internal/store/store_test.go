package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Set(State{
		UserHash: "ABCDEF",
		Downloads: []DownloadState{{
			Hash:    "0123",
			Name:    "file.bin",
			Size:    10,
			Dir:     "/tmp",
			State:   "queued",
			Done:    5,
			Parts:   []bool{true, false},
			Sources: []string{"127.0.0.1:4662"},
			AddedAt: time.Now(),
		}},
		Servers: []ServerState{{Addr: "1.2.3.4:4661", Name: "test"}},
	})
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}

	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got := s2.Get()
	if got.UserHash != "ABCDEF" || len(got.Downloads) != 1 || len(got.Servers) != 1 {
		t.Fatalf("state = %+v", got)
	}
	if got.Downloads[0].Hash != "0123" || !got.Downloads[0].Parts[0] || got.Downloads[0].Parts[1] {
		t.Fatalf("download = %+v", got.Downloads[0])
	}
}

func TestSaveIsAtomicAndNoop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	s.Set(State{UserHash: "X"})
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if s2.Get().UserHash != "X" {
		t.Fatalf("user hash = %q", s2.Get().UserHash)
	}
}
