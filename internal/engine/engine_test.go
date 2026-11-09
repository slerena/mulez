package engine

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/fakeserver"
	"mulez/internal/hash"
	"mulez/internal/store"
	"mulez/internal/wire"
)

func TestEngineLoginAndSearch(t *testing.T) {
	data := make([]byte, 512*1024)
	for i := range data {
		data[i] = byte(i*13 + 7)
	}
	fileHash, parts, err := hash.File(bytes.NewReader(data), uint64(len(data)))
	if err != nil {
		t.Fatal(err)
	}

	peer, err := fakeserver.NewPeer(fakeserver.PeerConfig{
		Addr:       "127.0.0.1:0",
		ServerAddr: "127.0.0.1:4661",
		FileName:   "engine-test.bin",
		FileHash:   fileHash,
		PartHashes: parts,
		Data:       data,
		Logger:     testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Start(); err != nil {
		t.Fatal(err)
	}
	defer peer.Close()

	srv, err := fakeserver.New(fakeserver.Config{
		Addr:         "127.0.0.1:0",
		ClientID:     ed2k.HighIDFromIP(net.ParseIP("192.0.2.10")),
		PeerAddr:     peer.Addr().String(),
		PeerClientID: ed2k.HighIDFromIP(net.ParseIP("192.0.2.10")),
		FileName:     "engine-test.bin",
		FileSize:     uint64(len(data)),
		FileHash:     fileHash,
		PartHashes:   parts,
		Logger:       testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	e := New(Config{ClientName: "test", ListenPort: 12000, Logger: testLogger()})
	defer e.Disconnect()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := e.Connect(ctx, srv.Addr().String()); err != nil {
		t.Fatal(err)
	}

	waitFor(t, 3*time.Second, func() bool {
		s := e.Status()
		return s.Connected && s.ClientID != 0
	})
	s := e.Status()
	if s.LowID {
		t.Fatalf("expected HighID, got %+v", s)
	}
	if s.ServerName != "MuleZ fake server" {
		t.Fatalf("server name = %q", s.ServerName)
	}

	if err := e.Search("engine-test"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 3*time.Second, func() bool { return len(e.Results()) > 0 })
	results := e.Results()
	if len(results) != 1 {
		t.Fatalf("results = %d", len(results))
	}
	if results[0].Name != "engine-test.bin" || results[0].Hash != fileHash.String() {
		t.Fatalf("result = %+v", results[0])
	}
	if results[0].Size != uint64(len(data)) {
		t.Fatalf("size = %d", results[0].Size)
	}
}

func TestEngineLowID(t *testing.T) {
	peer, err := fakeserver.NewPeer(fakeserver.PeerConfig{
		Addr:       "127.0.0.1:0",
		ServerAddr: "127.0.0.1:4661",
		FileName:   "lowid.bin",
		FileHash:   hash.Sum([]byte("lowid")),
		Data:       []byte("lowid"),
		Logger:     testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Start(); err != nil {
		t.Fatal(err)
	}
	defer peer.Close()

	srv, err := fakeserver.New(fakeserver.Config{
		Addr:         "127.0.0.1:0",
		ClientID:     0x00001234,
		PeerAddr:     peer.Addr().String(),
		PeerClientID: ed2k.HighIDFromIP(net.ParseIP("192.0.2.10")),
		FileName:     "lowid.bin",
		FileSize:     5,
		FileHash:     hash.Sum([]byte("lowid")),
		Logger:       testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	e := New(Config{ClientName: "test", ListenPort: 12000, Logger: testLogger()})
	defer e.Disconnect()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := e.Connect(ctx, srv.Addr().String()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 3*time.Second, func() bool { return e.Status().ClientID != 0 })
	s := e.Status()
	if !s.LowID {
		t.Fatalf("expected LowID, got %+v", s)
	}
	if s.ClientID != 0x00001234 {
		t.Fatalf("client id = 0x%08X", s.ClientID)
	}
}

func waitFor(t *testing.T, d time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout after %s", d)
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestEngineServesCompletedFile(t *testing.T) {
	data := make([]byte, 2*1024*1024)
	for i := range data {
		data[i] = byte(i*7 + 3)
	}
	fileHash, parts, err := hash.File(bytes.NewReader(data), uint64(len(data)))
	if err != nil {
		t.Fatal(err)
	}

	fakePeer, err := fakeserver.NewPeer(fakeserver.PeerConfig{
		Addr:       "127.0.0.1:0",
		ServerAddr: "127.0.0.1:4661",
		FileName:   "served.bin",
		FileHash:   fileHash,
		PartHashes: parts,
		Data:       data,
		Logger:     testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fakePeer.Start(); err != nil {
		t.Fatal(err)
	}
	defer fakePeer.Close()

	sourceServer, err := fakeserver.New(fakeserver.Config{
		Addr:         "127.0.0.1:0",
		ClientID:     ed2k.HighIDFromIP(net.ParseIP("127.0.0.1")),
		PeerAddr:     fakePeer.Addr().String(),
		PeerClientID: ed2k.HighIDFromIP(net.ParseIP("127.0.0.1")),
		FileName:     "served.bin",
		FileSize:     uint64(len(data)),
		FileHash:     fileHash,
		PartHashes:   parts,
		Logger:       testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sourceServer.Start(); err != nil {
		t.Fatal(err)
	}
	defer sourceServer.Close()

	port1 := freePort(t)
	dir1 := t.TempDir()
	e1 := New(Config{
		ClientName:  "serving-node",
		ListenAddr:  fmt.Sprintf("127.0.0.1:%d", port1),
		ListenPort:  uint16(port1),
		DownloadDir: dir1,
		Logger:      testLogger(),
	})
	if _, err := e1.Start(); err != nil {
		t.Fatal(err)
	}
	defer e1.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := e1.Connect(ctx, sourceServer.Addr().String()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return e1.Status().ClientID != 0 })
	if _, err := e1.AddDownload(ctx, fileHash, uint64(len(data)), "served.bin", dir1); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, func() bool {
		ds := e1.Downloads()
		return len(ds) == 1 && ds[0].State == DownloadComplete
	})

	// A second server points at e1's listener, so e2 downloads from e1.
	server2, err := fakeserver.New(fakeserver.Config{
		Addr:         "127.0.0.1:0",
		ClientID:     ed2k.HighIDFromIP(net.ParseIP("127.0.0.2")),
		PeerAddr:     fmt.Sprintf("127.0.0.1:%d", port1),
		PeerClientID: ed2k.HighIDFromIP(net.ParseIP("127.0.0.1")),
		FileName:     "served.bin",
		FileSize:     uint64(len(data)),
		FileHash:     fileHash,
		PartHashes:   parts,
		Logger:       testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server2.Start(); err != nil {
		t.Fatal(err)
	}
	defer server2.Close()

	port2 := freePort(t)
	dir2 := t.TempDir()
	e2 := New(Config{
		ClientName:  "downloading-node",
		ListenAddr:  fmt.Sprintf("127.0.0.1:%d", port2),
		ListenPort:  uint16(port2),
		DownloadDir: dir2,
		Logger:      testLogger(),
	})
	if _, err := e2.Start(); err != nil {
		t.Fatal(err)
	}
	defer e2.Close()
	ctx2, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel2()
	if err := e2.Connect(ctx2, server2.Addr().String()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return e2.Status().ClientID != 0 })
	if _, err := e2.AddDownload(ctx2, fileHash, uint64(len(data)), "served.bin", dir2); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, func() bool {
		ds := e2.Downloads()
		return len(ds) == 1 && ds[0].State == DownloadComplete
	})
	got, _, err := hash.File(bytes.NewReader(mustRead(t, e2.Downloads()[0].Path)), uint64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if !got.Equal(fileHash) {
		t.Fatalf("downloaded hash %s != %s", got, fileHash)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return port
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestEngineLowIDCallbackDownload(t *testing.T) {
	data := make([]byte, 1024*1024)
	for i := range data {
		data[i] = byte(i*19 + 5)
	}
	fileHash, parts, err := hash.File(bytes.NewReader(data), uint64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	const peerLowID = 0x00005678
	peer, err := fakeserver.NewPeer(fakeserver.PeerConfig{
		Addr:       "127.0.0.1:0",
		ServerAddr: "127.0.0.1:4661",
		ClientID:   peerLowID,
		FileName:   "lowid-callback.bin",
		FileHash:   fileHash,
		PartHashes: parts,
		Data:       data,
		Logger:     testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Start(); err != nil {
		t.Fatal(err)
	}
	defer peer.Close()

	srv, err := fakeserver.New(fakeserver.Config{
		Addr:         "127.0.0.1:0",
		ClientID:     0x00001234,
		PeerAddr:     peer.Addr().String(),
		PeerClientID: peerLowID,
		FileName:     "lowid-callback.bin",
		FileSize:     uint64(len(data)),
		FileHash:     fileHash,
		PartHashes:   parts,
		Logger:       testLogger(),
		OnCallback: func(targetID uint32, requesterIP net.IP, requesterPort uint16) {
			if targetID != peerLowID {
				return
			}
			addr := net.JoinHostPort(requesterIP.String(), fmt.Sprintf("%d", requesterPort))
			_ = peer.ServeOutgoing(addr)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	port := freePort(t)
	dir := t.TempDir()
	e := New(Config{
		ClientName:  "lowid-downloader",
		ListenAddr:  fmt.Sprintf("127.0.0.1:%d", port),
		ListenPort:  uint16(port),
		DownloadDir: dir,
		Logger:      testLogger(),
	})
	if _, err := e.Start(); err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := e.Connect(ctx, srv.Addr().String()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return e.Status().ClientID != 0 })
	if !e.Status().LowID {
		t.Fatalf("engine should be LowID: %+v", e.Status())
	}
	if _, err := e.AddDownload(ctx, fileHash, uint64(len(data)), "lowid-callback.bin", dir); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, func() bool {
		ds := e.Downloads()
		return len(ds) == 1 && ds[0].State == DownloadComplete
	})
	got, _, err := hash.File(bytes.NewReader(mustRead(t, e.Downloads()[0].Path)), uint64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if !got.Equal(fileHash) {
		t.Fatalf("downloaded hash %s != %s", got, fileHash)
	}
}

func TestEngineCallbackUploadServesFile(t *testing.T) {
	data := make([]byte, 700_000)
	for i := range data {
		data[i] = byte(i*11 + 1)
	}
	fileHash, _, err := hash.File(bytes.NewReader(data), uint64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "callback-serve.bin")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	e := New(Config{ClientName: "callback-uploader", ListenPort: 12000, Logger: testLogger()})
	e.mu.Lock()
	e.downloads[fileHash] = &Download{
		Hash:  fileHash,
		Name:  "callback-serve.bin",
		Size:  uint64(len(data)),
		Dir:   dir,
		State: DownloadComplete,
		Path:  path,
		Parts: []bool{true},
	}
	e.downloadOrder = append(e.downloadOrder, fileHash)
	e.mu.Unlock()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	done := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			done <- err
			return
		}
		defer conn.Close()
		p, err := readPacket(conn)
		if err != nil {
			done <- err
			return
		}
		if p.Opcode != ed2k.OpHello {
			done <- fmt.Errorf("expected hello, got 0x%02X", p.Opcode)
			return
		}
		answer, err := ed2k.HelloAnswer{
			UserHash:   hash.Sum([]byte("requester")),
			ClientID:   0x00002222,
			Port:       12001,
			ServerIP:   net.ParseIP("127.0.0.1"),
			ServerPort: 4661,
		}.Marshal()
		if err != nil {
			done <- err
			return
		}
		if err := sendPeer(conn, wire.ProtocolED2K, ed2k.OpHelloAnswer, answer); err != nil {
			done <- err
			return
		}
		if err := sendPeer(conn, wire.ProtocolED2K, ed2k.OpRequestFilename, hashBytes(fileHash)); err != nil {
			done <- err
			return
		}
		if _, err := readUntil(conn, ed2k.OpReqFilenameAnswer); err != nil {
			done <- err
			return
		}
		if err := sendPeer(conn, wire.ProtocolED2K, ed2k.OpStartUploadReq, hashBytes(fileHash)); err != nil {
			done <- err
			return
		}
		if _, err := readUntil(conn, ed2k.OpAcceptUploadReq); err != nil {
			done <- err
			return
		}
		req := ed2k.RequestParts{
			Hash:   fileHash,
			Starts: [3]uint32{0, 0, 0},
			Ends:   [3]uint32{99, 0, 0},
		}
		if err := sendPeer(conn, wire.ProtocolED2K, ed2k.OpRequestParts, req.Marshal()); err != nil {
			done <- err
			return
		}
		sp, err := ed2k.ParseSendingPart((mustReadPacket(t, conn)).Payload)
		if err != nil {
			done <- err
			return
		}
		if !bytes.Equal(sp.Data, data[:100]) {
			done <- fmt.Errorf("served data mismatch")
			return
		}
		done <- nil
	}()

	e.handleCallbackUpload(net.ParseIP("127.0.0.1"), uint16(port))
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func mustReadPacket(t *testing.T, conn net.Conn) *wire.Packet {
	t.Helper()
	p, err := readPacket(conn)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestEngineRetriesNextSource(t *testing.T) {
	data := make([]byte, 256*1024)
	for i := range data {
		data[i] = byte(i*5 + 2)
	}
	fileHash, parts, err := hash.File(bytes.NewReader(data), uint64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	peer, err := fakeserver.NewPeer(fakeserver.PeerConfig{
		Addr:       "127.0.0.1:0",
		ServerAddr: "127.0.0.1:4661",
		FileName:   "retry.bin",
		FileHash:   fileHash,
		PartHashes: parts,
		Data:       data,
		Logger:     testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Start(); err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	peerPort := peer.Addr().(*net.TCPAddr).Port

	dir := t.TempDir()
	e := New(Config{ClientName: "retry", ListenPort: 12000, DownloadDir: dir, Logger: testLogger()})
	ctx := context.Background()
	if _, err := e.AddDownload(ctx, fileHash, uint64(len(data)), "retry.bin", dir); err != nil {
		t.Fatal(err)
	}
	deadPort := freePort(t)
	e.onFoundSources(fileHash, []ed2k.Source{
		{ClientID: ed2k.HighIDFromIP(net.ParseIP("127.0.0.1")), Port: uint16(deadPort)},
		{ClientID: ed2k.HighIDFromIP(net.ParseIP("127.0.0.1")), Port: uint16(peerPort)},
	})
	waitFor(t, 10*time.Second, func() bool {
		ds := e.Downloads()
		return len(ds) == 1 && ds[0].State == DownloadComplete
	})
}

func TestEngineAddLinkWithSource(t *testing.T) {
	data := make([]byte, 128*1024)
	for i := range data {
		data[i] = byte(i*3 + 9)
	}
	fileHash, parts, err := hash.File(bytes.NewReader(data), uint64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	peer, err := fakeserver.NewPeer(fakeserver.PeerConfig{
		Addr:       "127.0.0.1:0",
		ServerAddr: "127.0.0.1:4661",
		FileName:   "link-source.bin",
		FileHash:   fileHash,
		PartHashes: parts,
		Data:       data,
		Logger:     testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Start(); err != nil {
		t.Fatal(err)
	}
	defer peer.Close()

	dir := t.TempDir()
	e := New(Config{ClientName: "link", ListenPort: 12000, DownloadDir: dir, Logger: testLogger()})
	raw := fmt.Sprintf("ed2k://|file|link-source.bin|%d|%s|sources,127.0.0.1:%d|/", len(data), fileHash, peer.Addr().(*net.TCPAddr).Port)
	if _, err := e.AddLink(context.Background(), raw, dir); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, func() bool {
		ds := e.Downloads()
		return len(ds) == 1 && ds[0].State == DownloadComplete
	})
}

func TestEnginePersistsCompletedDownloadAndUserHash(t *testing.T) {
	data := make([]byte, 512*1024)
	for i := range data {
		data[i] = byte(i*17 + 4)
	}
	fileHash, parts, err := hash.File(bytes.NewReader(data), uint64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	peer, srv := startTestPeerAndServer(t, "persist.bin", fileHash, parts, data)
	defer peer.Close()
	defer srv.Close()

	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	e1 := New(Config{
		ClientName:  "persist",
		ListenPort:  12000,
		DownloadDir: dir,
		StatePath:   statePath,
		Logger:      testLogger(),
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := e1.Connect(ctx, srv.Addr().String()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return e1.Status().ClientID != 0 })
	if _, err := e1.AddDownload(ctx, fileHash, uint64(len(data)), "persist.bin", dir); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, func() bool {
		ds := e1.Downloads()
		return len(ds) == 1 && ds[0].State == DownloadComplete
	})
	userHash := e1.Config().UserHash
	e1.Close()

	e2 := New(Config{
		ClientName:  "persist",
		ListenPort:  12000,
		DownloadDir: dir,
		StatePath:   statePath,
		Logger:      testLogger(),
	})
	defer e2.Close()
	if !e2.Config().UserHash.Equal(userHash) {
		t.Fatalf("user hash was not persisted: e1=%s e2=%s", userHash, e2.Config().UserHash)
	}
	ds := e2.Downloads()
	if len(ds) != 1 || ds[0].State != DownloadComplete || ds[0].Path == "" {
		t.Fatalf("downloads after restart = %+v", ds)
	}
}

func TestEngineResumesPartialPart(t *testing.T) {
	size := int(hash.PartSize + 1024)
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i*23 + 8)
	}
	fileHash, parts, err := hash.File(bytes.NewReader(data), uint64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	peer, srv := startTestPeerAndServer(t, "resume.bin", fileHash, parts, data)
	defer peer.Close()
	defer srv.Close()

	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	st, err := store.Open(statePath)
	if err != nil {
		t.Fatal(err)
	}
	st.Set(store.State{
		Version: store.CurrentVersion,
		Downloads: []store.DownloadState{{
			Hash:       fileHash.String(),
			Name:       "resume.bin",
			Size:       uint64(size),
			Dir:        dir,
			State:      DownloadQueued,
			Done:       hash.PartSize,
			Parts:      []bool{true, false},
			PartHashes: []string{parts[0].String(), parts[1].String()},
			Sources:    []string{peer.Addr().String()},
			AddedAt:    time.Now(),
		}},
	})
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
	partPath := filepath.Join(dir, fileHash.String()+".part")
	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(int64(size)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt(data[:hash.PartSize], 0); err != nil {
		t.Fatal(err)
	}
	f.Close()

	e := New(Config{
		ClientName:  "resume",
		ListenPort:  12000,
		DownloadDir: dir,
		StatePath:   statePath,
		Logger:      testLogger(),
	})
	defer e.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := e.Connect(ctx, srv.Addr().String()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 15*time.Second, func() bool {
		ds := e.Downloads()
		return len(ds) == 1 && ds[0].State == DownloadComplete
	})
	got, _, err := hash.File(bytes.NewReader(mustRead(t, e.Downloads()[0].Path)), uint64(size))
	if err != nil {
		t.Fatal(err)
	}
	if !got.Equal(fileHash) {
		t.Fatalf("resumed hash = %s want %s", got, fileHash)
	}
}

func startTestPeerAndServer(t *testing.T, name string, fileHash hash.Hash, parts []hash.Hash, data []byte) (*fakeserver.Peer, *fakeserver.Server) {
	t.Helper()
	peer, err := fakeserver.NewPeer(fakeserver.PeerConfig{
		Addr:       "127.0.0.1:0",
		ServerAddr: "127.0.0.1:4661",
		FileName:   name,
		FileHash:   fileHash,
		PartHashes: parts,
		Data:       data,
		Logger:     testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Start(); err != nil {
		t.Fatal(err)
	}
	srv, err := fakeserver.New(fakeserver.Config{
		Addr:         "127.0.0.1:0",
		ClientID:     ed2k.HighIDFromIP(net.ParseIP("127.0.0.1")),
		PeerAddr:     peer.Addr().String(),
		PeerClientID: ed2k.HighIDFromIP(net.ParseIP("127.0.0.1")),
		FileName:     name,
		FileSize:     uint64(len(data)),
		FileHash:     fileHash,
		PartHashes:   parts,
		Logger:       testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	return peer, srv
}

func TestEngineQueueRankAndUDPReask(t *testing.T) {
	data := make([]byte, 256*1024)
	for i := range data {
		data[i] = byte(i*29 + 6)
	}
	fileHash, parts, err := hash.File(bytes.NewReader(data), uint64(len(data)))
	if err != nil {
		t.Fatal(err)
	}

	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	peerUDPPort := udp.LocalAddr().(*net.UDPAddr).Port

	peer, err := fakeserver.NewPeer(fakeserver.PeerConfig{
		Addr:       "127.0.0.1:0",
		ServerAddr: "127.0.0.1:4661",
		FileName:   "queue.bin",
		FileHash:   fileHash,
		PartHashes: parts,
		Data:       data,
		UDPPort:    uint16(peerUDPPort),
		QueueRank:  9,
		QueueDelay: 400 * time.Millisecond,
		Logger:     testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Start(); err != nil {
		t.Fatal(err)
	}
	defer peer.Close()

	srv, err := fakeserver.New(fakeserver.Config{
		Addr:         "127.0.0.1:0",
		ClientID:     ed2k.HighIDFromIP(net.ParseIP("127.0.0.1")),
		PeerAddr:     peer.Addr().String(),
		PeerClientID: ed2k.HighIDFromIP(net.ParseIP("127.0.0.1")),
		FileName:     "queue.bin",
		FileSize:     uint64(len(data)),
		FileHash:     fileHash,
		PartHashes:   parts,
		Logger:       testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	reask := make(chan *wire.Packet, 1)
	go func() {
		buf := make([]byte, 2048)
		udp.SetReadDeadline(time.Now().Add(8 * time.Second))
		n, _, err := udp.ReadFromUDP(buf)
		if err != nil {
			return
		}
		p, err := wire.ParseUDP(buf[:n])
		if err == nil {
			reask <- p
		}
	}()

	port := freePort(t)
	udpPort := freeUDPPort(t)
	dir := t.TempDir()
	e := New(Config{
		ClientName:    "queue",
		ListenAddr:    fmt.Sprintf("127.0.0.1:%d", port),
		ListenPort:    uint16(port),
		UDPPort:       uint16(udpPort),
		ReaskInterval: 100 * time.Millisecond,
		DownloadDir:   dir,
		Logger:        testLogger(),
	})
	if _, err := e.Start(); err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := e.Connect(ctx, srv.Addr().String()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return e.Status().ClientID != 0 })
	if _, err := e.AddDownload(ctx, fileHash, uint64(len(data)), "queue.bin", dir); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, func() bool {
		ds := e.Downloads()
		return len(ds) == 1 && ds[0].State == DownloadComplete
	})
	select {
	case p := <-reask:
		if p.Protocol != wire.ProtocolEMule || p.Opcode != ed2k.OpReaskFilePing {
			t.Fatalf("unexpected reask packet: protocol=0x%02X opcode=0x%02X", p.Protocol, p.Opcode)
		}
		if len(p.Payload) < 16 || !bytes.Equal(p.Payload[:16], fileHash[:]) {
			t.Fatalf("reask payload does not carry the file hash")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no UDP reask received")
	}
}

func freeUDPPort(t *testing.T) int {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	port := c.LocalAddr().(*net.UDPAddr).Port
	c.Close()
	return port
}

func TestEngineUDPSearch(t *testing.T) {
	data := make([]byte, 64*1024)
	fileHash, parts, err := hash.File(bytes.NewReader(data), uint64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	peer, srv := startTestPeerAndServer(t, "tcp-result.bin", fileHash, parts, data)
	defer peer.Close()
	defer srv.Close()

	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	udpPort := udp.LocalAddr().(*net.UDPAddr).Port

	udpResult, err := (ed2k.SearchResult{
		Hash:     hash.Sum([]byte("udp-result")),
		ClientID: ed2k.HighIDFromIP(net.ParseIP("127.0.0.1")),
		Port:     4662,
		Tags: []wire.Tag{
			wire.NewTagString(ed2k.TagFileName, "udp-result.bin"),
			wire.NewTagUint32(ed2k.TagFileSize, 1234),
			wire.NewTagString(ed2k.TagFileType, "Pro"),
		},
	}).MarshalOne()
	if err != nil {
		t.Fatal(err)
	}

	go func() {
		buf := make([]byte, 4096)
		udp.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, addr, err := udp.ReadFromUDP(buf)
		if err != nil {
			return
		}
		p, err := wire.ParseUDP(buf[:n])
		if err != nil || p.Protocol != wire.ProtocolED2K || p.Opcode != ed2k.OpGlobSearchReq {
			return
		}
		reply := &wire.Packet{Protocol: wire.ProtocolED2K, Opcode: ed2k.OpGlobSearchRes, Payload: udpResult}
		raw, _ := reply.MarshalUDP()
		udp.WriteToUDP(raw, addr)
	}()

	port := freePort(t)
	e := New(Config{
		ClientName:  "udp-search",
		ListenAddr:  fmt.Sprintf("127.0.0.1:%d", port),
		ListenPort:  uint16(port),
		UDPPort:     uint16(freeUDPPort(t)),
		DownloadDir: t.TempDir(),
		Logger:      testLogger(),
	})
	if _, err := e.Start(); err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := e.Connect(ctx, srv.Addr().String()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return e.Status().ClientID != 0 })
	// A second server whose UDP port is our test listener.
	e.rememberServer(net.JoinHostPort("127.0.0.1", fmt.Sprintf("%d", udpPort-4)), "udp-test")
	if err := e.Search("test"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		for _, r := range e.Results() {
			if r.Name == "udp-result.bin" {
				return true
			}
		}
		return false
	})
}

func TestEngineDownloadsFromMultiplePeers(t *testing.T) {
	size := int(hash.PartSize + 1024*1024)
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i*41 + 13)
	}
	fileHash, parts, err := hash.File(bytes.NewReader(data), uint64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	barrier := make(chan struct{})
	peer1, err := fakeserver.NewPeer(fakeserver.PeerConfig{
		Addr:       "127.0.0.1:0",
		ServerAddr: "127.0.0.1:4661",
		FileName:   "multi.bin",
		FileHash:   fileHash,
		PartHashes: parts,
		Data:       data,
		Barrier:    barrier,
		Logger:     testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := peer1.Start(); err != nil {
		t.Fatal(err)
	}
	defer peer1.Close()
	peer2, err := fakeserver.NewPeer(fakeserver.PeerConfig{
		Addr:       "127.0.0.1:0",
		ServerAddr: "127.0.0.1:4661",
		FileName:   "multi.bin",
		FileHash:   fileHash,
		PartHashes: parts,
		Data:       data,
		Barrier:    barrier,
		Logger:     testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := peer2.Start(); err != nil {
		t.Fatal(err)
	}
	defer peer2.Close()

	srv, err := fakeserver.New(fakeserver.Config{
		Addr:         "127.0.0.1:0",
		ClientID:     ed2k.HighIDFromIP(net.ParseIP("127.0.0.1")),
		PeerAddr:     peer1.Addr().String(),
		PeerClientID: ed2k.HighIDFromIP(net.ParseIP("127.0.0.1")),
		FileName:     "multi.bin",
		FileSize:     uint64(size),
		FileHash:     fileHash,
		PartHashes:   parts,
		Logger:       testLogger(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	dir := t.TempDir()
	e := New(Config{ClientName: "multi", ListenPort: 12000, DownloadDir: dir, MaxPeersPerFile: 2, Logger: testLogger()})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := e.Connect(ctx, srv.Addr().String()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return e.Status().ClientID != 0 })
	if _, err := e.AddDownload(ctx, fileHash, uint64(size), "multi.bin", dir); err != nil {
		t.Fatal(err)
	}
	d := e.findDownload(fileHash)
	e.startDownload(d, peer2.Addr().String())
	time.Sleep(300 * time.Millisecond)
	close(barrier)
	waitFor(t, 20*time.Second, func() bool {
		ds := e.Downloads()
		return len(ds) == 1 && ds[0].State == DownloadComplete
	})
	if peer1.BlocksServed() == 0 || peer2.BlocksServed() == 0 {
		t.Fatalf("both peers should serve blocks: peer1=%d peer2=%d", peer1.BlocksServed(), peer2.BlocksServed())
	}
}
