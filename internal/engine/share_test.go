package engine

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mulez/internal/hash"
)

func writeShareFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Minute)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}
}

func TestShareScanIsRecursiveAndSkipsPartials(t *testing.T) {
	root := t.TempDir()
	writeShareFile(t, filepath.Join(root, "complete.bin"), "complete file")
	writeShareFile(t, filepath.Join(root, "torrents", "movie.mkv"), "torrent payload")
	writeShareFile(t, filepath.Join(root, "torrents", "movie.mkv.part"), "partial")
	writeShareFile(t, filepath.Join(root, "temporal", "tmp.bin"), "temporary")
	writeShareFile(t, filepath.Join(root, ".hidden", "secret.bin"), "hidden")

	e := New(Config{
		DownloadDir:    root,
		TempDir:        filepath.Join(root, "temporal"),
		ShareDirs:      []string{filepath.Join(root, "torrents")},
		TorrentDir:     filepath.Join(root, "torrents"),
		ShareCachePath: filepath.Join(root, "shares.json"),
		StatePath:      filepath.Join(root, "state.json"),
		Logger:         testLogger(),
	})
	e.runShareScan(context.Background())

	st := e.ShareStatus()
	if st.Scanning || st.Files != 2 || st.Hashed != 2 || st.Errors != 0 {
		t.Fatalf("estado inesperado: %+v", st)
	}
	files := e.Sharing().Files
	if len(files) != 2 {
		t.Fatalf("compartidos = %+v", files)
	}
	for _, f := range files {
		if f.Source != "disco" {
			t.Fatalf("origen = %q", f.Source)
		}
		if f.Name == "tmp.bin" || f.Name == "secret.bin" {
			t.Fatalf("archivo excluido compartido: %+v", f)
		}
		raw, err := os.ReadFile(f.Path)
		if err != nil {
			t.Fatal(err)
		}
		want, _, err := hash.File(bytes.NewReader(raw), uint64(len(raw)))
		if err != nil {
			t.Fatal(err)
		}
		if want.String() != f.Hash {
			t.Fatalf("hash %s != %s", f.Hash, want)
		}
		if f.Name == "movie.mkv" && f.Network != "Torrent" {
			t.Fatalf("torrent share network = %q", f.Network)
		}
		if f.Name == "complete.bin" && f.Network != "eD2k" {
			t.Fatalf("disk share network = %q", f.Network)
		}
	}

	// A second scan must reuse the cached hashes.
	e.runShareScan(context.Background())
	st = e.ShareStatus()
	if st.Hashed != 0 || st.Reused != 2 {
		t.Fatalf("cache no reutilizada: %+v", st)
	}

	// The excluder hides files that are still being written.
	e.SetShareExcluder(func() []string {
		return []string{filepath.Join(root, "complete.bin")}
	})
	e.runShareScan(context.Background())
	if got := e.ShareStatus().Files; got != 1 {
		t.Fatalf("archivos tras excluir = %d", got)
	}
}

func TestShareCacheSurvivesRestart(t *testing.T) {
	root := t.TempDir()
	writeShareFile(t, filepath.Join(root, "one.bin"), "one")
	cache := filepath.Join(root, "shares.json")

	first := New(Config{
		DownloadDir: root, TempDir: filepath.Join(root, "temporal"),
		ShareCachePath: cache, StatePath: filepath.Join(root, "state.json"), Logger: testLogger(),
	})
	first.runShareScan(context.Background())
	if first.ShareStatus().Hashed != 1 {
		t.Fatalf("primer escaneo: %+v", first.ShareStatus())
	}

	second := New(Config{
		DownloadDir: root, TempDir: filepath.Join(root, "temporal"),
		ShareCachePath: cache, StatePath: filepath.Join(root, "state.json"), Logger: testLogger(),
	})
	second.runShareScan(context.Background())
	if st := second.ShareStatus(); st.Hashed != 0 || st.Reused != 1 {
		t.Fatalf("segundo escaneo no usó la caché: %+v", st)
	}
}

func TestPauseExternalShare(t *testing.T) {
	root := t.TempDir()
	writeShareFile(t, filepath.Join(root, "paused.bin"), "paused")
	e := New(Config{
		DownloadDir: root, TempDir: filepath.Join(root, "temporal"),
		ShareCachePath: filepath.Join(root, "shares.json"), StatePath: filepath.Join(root, "state.json"),
		Logger: testLogger(),
	})
	e.runShareScan(context.Background())
	files := e.Sharing().Files
	if len(files) != 1 {
		t.Fatalf("compartidos = %+v", files)
	}
	h, err := hash.Parse(files[0].Hash)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.SetFileSharing(h, false); err != nil {
		t.Fatal(err)
	}
	if e.findCompleted(h) != nil {
		t.Fatal("un archivo pausado no debe servirse")
	}
	if err := e.SetFileSharing(h, true); err != nil {
		t.Fatal(err)
	}
	if e.findCompleted(h) == nil {
		t.Fatal("el archivo reanudado debe servirse")
	}
}
