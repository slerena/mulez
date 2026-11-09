package engine

import (
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"

	"mulez/internal/hash"
)

func TestIncomingConnectionLimits(t *testing.T) {
	e := New(Config{
		ClientName:       "limits-test",
		MaxIncomingConns: 8,
		MaxIncomingPerIP: 1,
		Logger:           testLogger(),
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go e.acceptLoop(ln)

	first, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	waitFor(t, 2*time.Second, func() bool {
		e.mu.RLock()
		defer e.mu.RUnlock()
		return e.activeConns == 1 && e.activeByIP["127.0.0.1"] == 1
	})

	second, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	_ = second.SetReadDeadline(time.Now().Add(time.Second))
	var b [1]byte
	if _, err := second.Read(b[:]); err == nil {
		t.Fatal("second connection from the same IP was not rejected")
	}
}

func TestDownloadNetworkPersists(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{
		ClientName:  "network-test",
		ListenPort:  0,
		DownloadDir: filepath.Join(dir, "downloads"),
		StatePath:   filepath.Join(dir, "state.json"),
		Logger:      testLogger(),
	}
	h := hash.Sum([]byte("kad-download"))
	e := New(cfg)
	snap, err := e.AddDownloadNetwork(context.Background(), h, 4096, "kad.bin", cfg.DownloadDir, "Kad")
	if err != nil {
		t.Fatal(err)
	}
	if snap.Network != "Kad" {
		t.Fatalf("snapshot network = %q", snap.Network)
	}
	e.Close()

	e2 := New(cfg)
	defer e2.Close()
	got := e2.findDownload(h)
	if got == nil {
		t.Fatal("download was not restored")
	}
	if got.snapshot().Network != "Kad" {
		t.Fatalf("restored network = %q", got.snapshot().Network)
	}
}
