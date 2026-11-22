package engine

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"mulez/internal/ed2k"
)

func testServerEngine(t *testing.T) *Engine {
	t.Helper()
	dir := t.TempDir()
	return New(Config{
		DownloadDir: filepath.Join(dir, "downloads"),
		TempDir:     filepath.Join(dir, "temporal"),
		StatePath:   filepath.Join(dir, "state.json"),
		Logger:      testLogger(),
	})
}

func TestMergeServerListDeduplicatesAndFilters(t *testing.T) {
	e := testServerEngine(t)
	addrs := []ed2k.ServerAddr{
		{IP: net.ParseIP("1.2.3.4"), Port: 1234},
		{IP: net.ParseIP("1.2.3.4"), Port: 1234},
		{IP: net.ParseIP("127.0.0.1"), Port: 5000},
		{IP: net.ParseIP("0.0.0.0"), Port: 5000},
		{IP: net.ParseIP("5.6.7.8"), Port: 0},
		{IP: net.ParseIP("9.9.9.9"), Port: 6969},
	}
	added, total := e.mergeServerList(addrs)
	if added != 2 || total != 2 {
		t.Fatalf("added=%d total=%d", added, total)
	}
	if added, _ := e.mergeServerList(addrs); added != 0 {
		t.Fatalf("segunda mezcla añadió %d", added)
	}
}

func TestHandleServerListReleasesWaiter(t *testing.T) {
	e := testServerEngine(t)
	ch := make(chan serverListResult, 1)
	e.serverListWait = ch
	e.handleServerList(&ed2k.ServerList{Servers: []ed2k.ServerAddr{
		{IP: net.ParseIP("8.8.4.4"), Port: 4661},
	}})
	res := <-ch
	if res.servers != 1 || res.added != 1 || res.total != 1 {
		t.Fatalf("resultado = %+v", res)
	}
}

func TestUpdateServerListFallsBackToServerMet(t *testing.T) {
	raw, err := ed2k.MarshalServerMet([]ed2k.ServerMetEntry{
		{IP: net.ParseIP("1.1.1.1").To4(), Port: 4661, Name: "Uno"},
		{IP: net.ParseIP("2.2.2.2").To4(), Port: 4662, Name: "Dos"},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(raw)
	}))
	defer srv.Close()
	old := serverMetURLs
	serverMetURLs = []string{srv.URL}
	defer func() { serverMetURLs = old }()

	e := testServerEngine(t)
	update, err := e.UpdateServerList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if update.Added != 2 || update.Total != 2 || update.Servers != 2 {
		t.Fatalf("update = %+v", update)
	}
	if update.Source == "" {
		t.Fatal("falta el origen")
	}
	servers := e.Servers()
	if len(servers) != 2 {
		t.Fatalf("servidores = %+v", servers)
	}
	names := map[string]bool{}
	for _, s := range servers {
		names[s.Name] = true
	}
	if !names["Uno"] || !names["Dos"] {
		t.Fatalf("nombres de server.met no aplicados: %+v", servers)
	}
}
