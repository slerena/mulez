package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"mulez/internal/hash"
)

func addCompletedDownload(e *Engine, path, name string) hash.Hash {
	return addCompletedDownloadHash(e, hash.Sum([]byte(path)), path, name)
}

func addCompletedDownloadHash(e *Engine, h hash.Hash, path, name string) hash.Hash {
	d := &Download{
		Hash: h, Name: name, Size: 1, Path: path, State: DownloadComplete,
		Network: "eD2k",
	}
	e.mu.Lock()
	e.downloads[h] = d
	e.downloadOrder = append(e.downloadOrder, h)
	e.mu.Unlock()
	return h
}

func TestForgetPathRemovesDownloadAndShare(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sub", "file.bin")
	writeShareFile(t, path, "contenido")
	e := New(Config{
		DownloadDir: root, TempDir: filepath.Join(root, "temporal"),
		ShareCachePath: filepath.Join(root, "shares.json"), StatePath: filepath.Join(root, "state.json"),
		Logger: testLogger(),
	})
	e.runShareScan(context.Background())
	if len(e.Sharing().Files) != 1 {
		t.Fatalf("compartidos iniciales = %+v", e.Sharing().Files)
	}
	addCompletedDownload(e, path, "file.bin")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if removed := e.ForgetPath(path); removed != 2 {
		t.Fatalf("eliminados = %d", removed)
	}
	if got := e.Downloads(); len(got) != 0 {
		t.Fatalf("descargas = %+v", got)
	}
	if got := e.Sharing().Files; len(got) != 0 {
		t.Fatalf("compartidos = %+v", got)
	}
}

func TestMoveDownloadPathRebases(t *testing.T) {
	root := t.TempDir()
	oldPath := filepath.Join(root, "dir", "movie.mkv")
	newPath := filepath.Join(root, "dir2", "movie.mkv")
	writeShareFile(t, oldPath, "pelicula")
	e := New(Config{
		DownloadDir: root, TempDir: filepath.Join(root, "temporal"),
		ShareCachePath: filepath.Join(root, "shares.json"), StatePath: filepath.Join(root, "state.json"),
		Logger: testLogger(),
	})
	e.runShareScan(context.Background())
	shared := e.Sharing().Files
	if len(shared) != 1 {
		t.Fatalf("compartidos iniciales = %+v", shared)
	}
	h, err := hash.Parse(shared[0].Hash)
	if err != nil {
		t.Fatal(err)
	}
	addCompletedDownloadHash(e, h, oldPath, "movie.mkv")
	if err := os.MkdirAll(filepath.Dir(newPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(oldPath, newPath); err != nil {
		t.Fatal(err)
	}
	if moved := e.MoveDownloadPath(oldPath, newPath); moved != 2 {
		t.Fatalf("movidos = %d", moved)
	}
	downloads := e.Downloads()
	if len(downloads) != 1 || downloads[0].Path != newPath {
		t.Fatalf("descargas = %+v", downloads)
	}
	files := e.Sharing().Files
	if len(files) != 1 || files[0].Path != newPath {
		t.Fatalf("compartidos = %+v", files)
	}
}

func TestPruneMissingDownloadsOnlyInsideRoot(t *testing.T) {
	root := t.TempDir()
	e := New(Config{
		DownloadDir: root, TempDir: filepath.Join(root, "temporal"),
		ShareCachePath: filepath.Join(root, "shares.json"), StatePath: filepath.Join(root, "state.json"),
		Logger: testLogger(),
	})
	inside := filepath.Join(root, "gone.bin")
	outside := filepath.Join(t.TempDir(), "outside.bin")
	addCompletedDownload(e, inside, "gone.bin")
	addCompletedDownload(e, outside, "outside.bin")
	e.pruneMissingDownloads()
	downloads := e.Downloads()
	if len(downloads) != 1 || downloads[0].Path != outside {
		t.Fatalf("descargas tras limpiar = %+v", downloads)
	}
}
