package torrent

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	bt "github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

func testManager(t *testing.T, statePath string) *Manager {
	t.Helper()
	return testManagerAt(t, t.TempDir(), statePath)
}

func testManagerAt(t *testing.T, base, statePath string) *Manager {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	m := New(Config{
		Enabled: true, DataDir: base, DownloadDir: filepath.Join(base, "downloads"),
		StatePath: statePath, ListenPort: port, DHT: false, PEX: false, UTP: false,
		MaxPeers: 4,
	})
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func writeTorrent(t *testing.T, data []byte, name string) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "payload.bin")
	if err := os.WriteFile(src, data, 0o600); err != nil {
		t.Fatal(err)
	}
	info := &metainfo.Info{PieceLength: 16 << 10, Name: name, Length: int64(len(data))}
	if err := info.GeneratePieces(func(metainfo.FileInfo) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(data)), nil
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := bencode.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	mi := metainfo.MetaInfo{InfoBytes: raw}
	path := filepath.Join(dir, "test.torrent")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := mi.Write(f); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestManagerAddPauseResumeRemove(t *testing.T) {
	state := filepath.Join(t.TempDir(), "torrents.json")
	m := testManager(t, state)
	path := writeTorrent(t, bytes.Repeat([]byte("payload"), 4096), "payload.bin")
	snap, err := m.AddTorrentFile(context.Background(), path, "")
	if err != nil {
		t.Fatal(err)
	}
	if snap.ID == "" || snap.Hash == "" || snap.Network != Network || snap.Size == 0 {
		t.Fatalf("snapshot = %+v", snap)
	}
	if snap.Name != "payload.bin" {
		t.Fatalf("name = %q", snap.Name)
	}
	files, err := m.Files(snap.ID)
	if err != nil || len(files) != 1 {
		t.Fatalf("files = %+v, %v", files, err)
	}
	if err := m.Pause(snap.ID); err != nil {
		t.Fatal(err)
	}
	got, err := m.Get(snap.ID)
	if err != nil || got.State != StatePaused {
		t.Fatalf("paused = %+v, %v", got, err)
	}
	if err := m.Resume(snap.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(snap.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Get(snap.ID); err == nil {
		t.Fatal("torrent still present after removal")
	}
}

func TestManagerPersistsAndRestores(t *testing.T) {
	base := t.TempDir()
	state := filepath.Join(base, "torrents.json")
	m := testManagerAt(t, base, state)
	path := writeTorrent(t, bytes.Repeat([]byte("persist"), 2048), "persist.bin")
	snap, err := m.AddTorrentFile(context.Background(), path, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}

	m2 := testManagerAt(t, base, state)
	list := m2.List()
	if len(list) != 1 || list[0].Hash != snap.Hash {
		t.Fatalf("restored = %+v", list)
	}
}

func TestManagerRejectsInvalidInput(t *testing.T) {
	state := filepath.Join(t.TempDir(), "torrents.json")
	m := testManager(t, state)
	if _, err := m.AddMagnet(context.Background(), "not a magnet", ""); err == nil {
		t.Fatal("expected invalid magnet error")
	}
	if _, err := m.AddTorrentFile(context.Background(), "/does/not/exist.torrent", ""); err == nil {
		t.Fatal("expected missing torrent error")
	}
	if err := validatePathPart(".."); err == nil {
		t.Fatal("expected traversal rejection")
	}
	if err := validatePathPart("a/b"); err == nil {
		t.Fatal("expected separator rejection")
	}
}

func TestManagerDisabled(t *testing.T) {
	m := New(Config{Enabled: false})
	if _, err := m.AddMagnet(context.Background(), "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567", ""); err == nil {
		t.Fatal("expected disabled error")
	}
}

func TestManagerDownloadsFromLocalSeeder(t *testing.T) {
	base := t.TempDir()
	state := filepath.Join(base, "torrents.json")
	data := bytes.Repeat([]byte("mulez-torrent-"), 4096)
	torrentPath := writeTorrent(t, data, "payload.bin")

	seedDir := filepath.Join(base, "seed")
	if err := os.MkdirAll(seedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seedDir, "payload.bin"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	seedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	seedCfg := bt.NewDefaultClientConfig()
	seedCfg.DataDir = seedDir
	seedCfg.ListenPort = seedPort
	seedCfg.NoDHT = true
	seedCfg.DisablePEX = true
	seedCfg.DisableUTP = true
	seedCfg.Seed = true
	seedCfg.NoUpload = false
	seeder, err := bt.NewClient(seedCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer seeder.Close()
	mi, err := metainfo.LoadFromFile(torrentPath)
	if err != nil {
		t.Fatal(err)
	}
	st, err := seeder.AddTorrent(mi)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for st.Info() == nil || !st.Complete().Bool() {
		if time.Now().After(deadline) {
			t.Fatal("seeder did not verify its data")
		}
		time.Sleep(50 * time.Millisecond)
	}

	m := testManagerAt(t, base, state)
	snap, err := m.AddTorrentFile(context.Background(), torrentPath, "")
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	rec := m.records[snap.ID]
	if rec == nil || rec.t == nil {
		m.mu.Unlock()
		t.Fatal("torrent record missing")
	}
	rec.t.AddClientPeer(seeder)
	m.mu.Unlock()

	deadline = time.Now().Add(20 * time.Second)
	for {
		got, err := m.Get(snap.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.State == StateComplete && got.Done == uint64(len(data)) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("download did not complete: %+v", got)
		}
		time.Sleep(100 * time.Millisecond)
	}
	downloaded, err := os.ReadFile(filepath.Join(base, "downloads", "payload.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(downloaded, data) {
		t.Fatal("downloaded data does not match")
	}
}

func TestManagerAddsMagnetAndFetchesMetadata(t *testing.T) {
	base := t.TempDir()
	state := filepath.Join(base, "torrents.json")
	data := bytes.Repeat([]byte("magnet-payload-"), 2048)
	torrentPath := writeTorrent(t, data, "payload.bin")
	seedDir := filepath.Join(base, "seed")
	if err := os.MkdirAll(seedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seedDir, "payload.bin"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	seedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	seedCfg := bt.NewDefaultClientConfig()
	seedCfg.DataDir = seedDir
	seedCfg.ListenPort = seedPort
	seedCfg.NoDHT = true
	seedCfg.DisablePEX = true
	seedCfg.DisableUTP = true
	seedCfg.Seed = true
	seedCfg.NoUpload = false
	seeder, err := bt.NewClient(seedCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer seeder.Close()
	mi, err := metainfo.LoadFromFile(torrentPath)
	if err != nil {
		t.Fatal(err)
	}
	st, err := seeder.AddTorrent(mi)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for st.Info() == nil || !st.Complete().Bool() {
		if time.Now().After(deadline) {
			t.Fatal("seeder did not verify its data")
		}
		time.Sleep(50 * time.Millisecond)
	}

	m := testManagerAt(t, base, state)
	magnet := "magnet:?xt=urn:btih:" + mi.HashInfoBytes().HexString() + "&dn=payload.bin"
	snap, err := m.AddMagnet(context.Background(), magnet, "")
	if err != nil {
		t.Fatal(err)
	}
	if snap.ID != idFor(mi.HashInfoBytes()) {
		t.Fatalf("snapshot id = %q", snap.ID)
	}
	m.mu.Lock()
	rec := m.records[snap.ID]
	if rec == nil || rec.t == nil {
		m.mu.Unlock()
		t.Fatal("magnet record missing")
	}
	rec.t.AddClientPeer(seeder)
	m.mu.Unlock()
	deadline = time.Now().Add(20 * time.Second)
	for {
		got, err := m.Get(snap.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Size == uint64(len(data)) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("magnet metadata did not arrive: %+v", got)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestManagerRemoveDeletesPartialFile(t *testing.T) {
	base := t.TempDir()
	state := filepath.Join(base, "torrents.json")
	m := testManagerAt(t, base, state)
	path := writeTorrent(t, bytes.Repeat([]byte("partial"), 512), "partial.bin")
	snap, err := m.AddTorrentFile(context.Background(), path, "")
	if err != nil {
		t.Fatal(err)
	}
	part := filepath.Join(base, "downloads", "partial.bin.part")
	if err := os.WriteFile(part, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(snap.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Fatalf("partial file still exists: %v", err)
	}
}

func TestManagerMultiFileTorrent(t *testing.T) {
	base := t.TempDir()
	state := filepath.Join(base, "torrents.json")
	m := testManagerAt(t, base, state)
	a := bytes.Repeat([]byte("file-a-"), 1024)
	b := bytes.Repeat([]byte("file-b-"), 2048)
	info := &metainfo.Info{
		PieceLength: 16 << 10,
		Name:        "bundle",
		Files: []metainfo.FileInfo{
			{Length: int64(len(a)), Path: []string{"a.txt"}},
			{Length: int64(len(b)), Path: []string{"sub", "b.txt"}},
		},
	}
	if err := info.GeneratePieces(func(fi metainfo.FileInfo) (io.ReadCloser, error) {
		if len(fi.Path) > 1 {
			return io.NopCloser(bytes.NewReader(b)), nil
		}
		return io.NopCloser(bytes.NewReader(a)), nil
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := bencode.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	mi := metainfo.MetaInfo{InfoBytes: raw}
	path := filepath.Join(t.TempDir(), "multi.torrent")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := mi.Write(f); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	snap, err := m.AddTorrentFile(context.Background(), path, "")
	if err != nil {
		t.Fatal(err)
	}
	files, err := m.Files(snap.ID)
	if err != nil || len(files) != 2 {
		t.Fatalf("files = %+v, %v", files, err)
	}
	for _, file := range files {
		if file.Parts == 0 || len(file.PartsMap) == 0 {
			t.Fatalf("file parts missing: %+v", file)
		}
	}
}

func TestManagerFileSelectionPersists(t *testing.T) {
	base := t.TempDir()
	state := filepath.Join(base, "torrents.json")
	m := testManagerAt(t, base, state)
	// Build a two-file torrent.
	a := bytes.Repeat([]byte("a"), 1024)
	b := bytes.Repeat([]byte("b"), 2048)
	info := &metainfo.Info{
		PieceLength: 16 << 10, Name: "bundle",
		Files: []metainfo.FileInfo{
			{Length: int64(len(a)), Path: []string{"a.txt"}},
			{Length: int64(len(b)), Path: []string{"b.txt"}},
		},
	}
	if err := info.GeneratePieces(func(fi metainfo.FileInfo) (io.ReadCloser, error) {
		if fi.Path[0] == "a.txt" {
			return io.NopCloser(bytes.NewReader(a)), nil
		}
		return io.NopCloser(bytes.NewReader(b)), nil
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := bencode.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	mi := metainfo.MetaInfo{InfoBytes: raw}
	path := filepath.Join(t.TempDir(), "select.torrent")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := mi.Write(f); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	snap, err := m.AddTorrentFile(context.Background(), path, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetFiles(snap.ID, []string{"b.txt"}); err != nil {
		t.Fatal(err)
	}
	files, err := m.Files(snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Path == "a.txt" && f.Selected {
			t.Fatal("a.txt should be deselected")
		}
		if f.Path == "b.txt" && !f.Selected {
			t.Fatal("b.txt should be selected")
		}
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	m2 := testManagerAt(t, base, state)
	files, err = m2.Files(snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Path == "a.txt" && f.Selected {
			t.Fatal("a.txt selection was not persisted")
		}
	}
}

func TestManagerSetSeedAndTrackerStatus(t *testing.T) {
	base := t.TempDir()
	state := filepath.Join(base, "torrents.json")
	m := testManagerAt(t, base, state)
	path := writeTorrent(t, bytes.Repeat([]byte("seed"), 512), "seed.bin")
	mi, err := metainfo.LoadFromFile(path)
	if err != nil {
		t.Fatal(err)
	}
	mi.Announce = "http://tracker.example/announce"
	tracked := filepath.Join(t.TempDir(), "tracked.torrent")
	f, err := os.Create(tracked)
	if err != nil {
		t.Fatal(err)
	}
	if err := mi.Write(f); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	snap, err := m.AddTorrentFile(context.Background(), tracked, "")
	if err != nil {
		t.Fatal(err)
	}
	snap, err = m.SetSeed(snap.ID, true)
	if err != nil || !snap.Seeding {
		t.Fatalf("seed snapshot = %+v, %v", snap, err)
	}
	trackers, err := m.Trackers(snap.ID)
	if err != nil || len(trackers) != 1 {
		t.Fatalf("trackers = %+v, %v", trackers, err)
	}
	m.onStatusUpdated(bt.StatusUpdatedEvent{
		Event: bt.TrackerAnnounceSuccessful, Url: trackers[0].URL, InfoHash: snap.Hash,
	})
	trackers, _ = m.Trackers(snap.ID)
	if trackers[0].Status != "ok" || trackers[0].LastResponse.IsZero() {
		t.Fatalf("tracker success not recorded: %+v", trackers[0])
	}
	m.onStatusUpdated(bt.StatusUpdatedEvent{
		Event: bt.TrackerAnnounceError, Url: trackers[0].URL, InfoHash: snap.Hash, Error: errors.New("timeout"),
	})
	trackers, _ = m.Trackers(snap.ID)
	if trackers[0].Status != "error" || trackers[0].Error != "timeout" {
		t.Fatalf("tracker error not recorded: %+v", trackers[0])
	}
}

func TestManagerDownloadsOnlySelectedFiles(t *testing.T) {
	base := t.TempDir()
	state := filepath.Join(base, "torrents.json")
	a := bytes.Repeat([]byte("selected-a-"), 4096)
	b := bytes.Repeat([]byte("unselected-b-"), 8192)
	info := &metainfo.Info{
		PieceLength: 16 << 10, Name: "bundle",
		Files: []metainfo.FileInfo{
			{Length: int64(len(a)), Path: []string{"a.txt"}},
			{Length: int64(len(b)), Path: []string{"b.txt"}},
		},
	}
	if err := info.GeneratePieces(func(fi metainfo.FileInfo) (io.ReadCloser, error) {
		if fi.Path[0] == "a.txt" {
			return io.NopCloser(bytes.NewReader(a)), nil
		}
		return io.NopCloser(bytes.NewReader(b)), nil
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := bencode.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	mi := metainfo.MetaInfo{InfoBytes: raw}
	torrentPath := filepath.Join(t.TempDir(), "multi.torrent")
	f, err := os.Create(torrentPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := mi.Write(f); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	seedDir := filepath.Join(base, "seed")
	if err := os.MkdirAll(filepath.Join(seedDir, "bundle"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seedDir, "bundle", "a.txt"), a, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seedDir, "bundle", "b.txt"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	seedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	seedCfg := bt.NewDefaultClientConfig()
	seedCfg.DataDir = seedDir
	seedCfg.ListenPort = seedPort
	seedCfg.NoDHT = true
	seedCfg.DisablePEX = true
	seedCfg.DisableUTP = true
	seedCfg.Seed = true
	seedCfg.NoUpload = false
	seeder, err := bt.NewClient(seedCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer seeder.Close()
	st, err := seeder.AddTorrent(&mi)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for st.Info() == nil || !st.Complete().Bool() {
		if time.Now().After(deadline) {
			t.Fatal("seeder did not verify its data")
		}
		time.Sleep(50 * time.Millisecond)
	}

	m := testManagerAt(t, base, state)
	snap, err := m.AddTorrentFile(context.Background(), torrentPath, "")
	if err != nil {
		t.Fatal(err)
	}
	files, err := m.Files(snap.ID)
	if err != nil || len(files) != 2 {
		t.Fatalf("files = %+v, %v", files, err)
	}
	selected := ""
	for _, file := range files {
		if file.Name == "a.txt" || file.Name == "bundle/a.txt" {
			selected = file.Path
		}
	}
	if selected == "" {
		t.Fatalf("a.txt not found in %+v", files)
	}
	if _, err := m.SetFiles(snap.ID, []string{selected}); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	rec := m.records[snap.ID]
	rec.t.AddClientPeer(seeder)
	m.mu.Unlock()
	deadline = time.Now().Add(20 * time.Second)
	for {
		got, err := m.Get(snap.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.State == StateComplete && got.Size == uint64(len(a)) && got.Done == uint64(len(a)) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("selected download did not complete: %+v", got)
		}
		time.Sleep(100 * time.Millisecond)
	}
	got, err := os.ReadFile(filepath.Join(base, "downloads", "bundle", "a.txt"))
	if err != nil || !bytes.Equal(got, a) {
		t.Fatalf("selected file mismatch: %v", err)
	}
}
