package engine

import (
	"context"
	"testing"
	"time"

	"mulez/internal/fakeserver"
)

func TestServerAutoReconnect(t *testing.T) {
	base, max := 20*time.Millisecond, 100*time.Millisecond

	cfg := fakeserver.Config{
		Addr:     "127.0.0.1:0",
		PeerAddr: "127.0.0.1:4662",
		Logger:   testLogger(),
	}
	srv, err := fakeserver.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	addr := srv.Addr().String()

	e := New(Config{ClientName: "reconnect-test", ListenPort: 0, Logger: testLogger()})
	e.reconnectBase, e.reconnectMax = base, max
	defer e.Disconnect()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := e.Connect(ctx, addr); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 3*time.Second, func() bool { return e.Status().Connected })

	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 3*time.Second, func() bool { return !e.Status().Connected })

	cfg.Addr = addr
	srv2, err := fakeserver.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv2.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv2.Close()

	waitFor(t, 3*time.Second, func() bool {
		st := e.Status()
		return st.Connected && st.ServerAddr == addr
	})
}
