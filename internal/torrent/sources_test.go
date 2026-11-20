package torrent

import (
	"context"
	"path/filepath"
	"testing"
)

func TestAddTrackersAndPeers(t *testing.T) {
	base := t.TempDir()
	state := filepath.Join(base, "torrents.json")
	m := testManagerAt(t, base, state)
	path := writeTorrent(t, []byte("source-test"), "source.bin")
	snap, err := m.AddTorrentFile(context.Background(), path, "")
	if err != nil {
		t.Fatal(err)
	}
	if n, err := m.AddTrackers(snap.ID, []string{"udp://tracker.example:6969/announce"}); err != nil || n != 1 {
		t.Fatalf("trackers = %d, %v", n, err)
	}
	trackers, err := m.Trackers(snap.ID)
	if err != nil || len(trackers) != 1 {
		t.Fatalf("trackers = %+v, %v", trackers, err)
	}
	if n, err := m.AddPeers(snap.ID, []string{"127.0.0.1:51413"}); err != nil || n < 0 {
		t.Fatalf("peers = %d, %v", n, err)
	}
	if _, err := m.AddTrackers(snap.ID, []string{"file:///bad"}); err == nil {
		t.Fatal("invalid tracker accepted")
	}
}

func TestFindSourcesWithoutTrackers(t *testing.T) {
	base := t.TempDir()
	state := filepath.Join(base, "torrents.json")
	m := testManagerAt(t, base, state)
	path := writeTorrent(t, []byte("source-hunt"), "hunt.bin")
	snap, err := m.AddTorrentFile(context.Background(), path, "")
	if err != nil {
		t.Fatal(err)
	}
	report, err := m.FindSources(context.Background(), snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	if report.Trackers != 0 || report.DHT || report.PEX {
		t.Fatalf("unexpected report: %+v", report)
	}
}

func TestPeerInfoValidation(t *testing.T) {
	if _, ok := peerInfo("127.0.0.1:51413"); !ok {
		t.Fatal("valid peer rejected")
	}
	if _, ok := peerInfo("not-a-peer"); ok {
		t.Fatal("invalid peer accepted")
	}
}
