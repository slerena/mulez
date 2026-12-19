package torrent

import (
	"context"
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"testing"
)

func TestNodeStatusDisabledAndRunning(t *testing.T) {
	var nilManager *Manager
	if st := nilManager.Status(); st.Enabled || st.Running {
		t.Fatalf("nil manager status = %+v", st)
	}
	off := New(Config{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if st := off.Status(); st.Enabled || st.Running {
		t.Fatalf("disabled manager status = %+v", st)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	dir := t.TempDir()
	m := New(Config{
		Enabled:     true,
		DataDir:     filepath.Join(dir, "data"),
		DownloadDir: filepath.Join(dir, "downloads"),
		ListenPort:  port,
		DHT:         false,
		PEX:         false,
		UTP:         false,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	st := m.Status()
	if !st.Enabled || !st.Running || st.DHTEnabled {
		t.Fatalf("running status = %+v", st)
	}
	if st.Port != port {
		t.Fatalf("port = %d, want %d", st.Port, port)
	}
	if st.Peers != 0 || st.Torrents != 0 || st.DHTNodes != 0 {
		t.Fatalf("empty status = %+v", st)
	}
}
