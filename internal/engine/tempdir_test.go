package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"mulez/internal/hash"
)

func TestPartialFilesUseTempDir(t *testing.T) {
	root := t.TempDir()
	downloads := filepath.Join(root, "downloads")
	temp := filepath.Join(root, "temporal")
	if err := os.MkdirAll(downloads, 0o755); err != nil {
		t.Fatal(err)
	}
	oldPart := filepath.Join(downloads, "0123456789ABCDEF0123456789ABCDEF.part")
	if err := os.WriteFile(oldPart, []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := New(Config{
		DownloadDir: downloads,
		TempDir:     temp,
		StatePath:   filepath.Join(root, "state.json"),
	})
	defer e.Close()
	if _, err := os.Stat(oldPart); !os.IsNotExist(err) {
		t.Fatalf("legacy partial was not moved: %v", err)
	}
	moved := filepath.Join(temp, filepath.Base(oldPart))
	if data, err := os.ReadFile(moved); err != nil || string(data) != "partial" {
		t.Fatalf("temp partial = %q, %v", data, err)
	}

	h, err := hash.Parse("0123456789ABCDEF0123456789ABCDEF")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.AddDownload(context.Background(), h, 1024, "new.bin", downloads); err != nil {
		t.Fatal(err)
	}
	d := e.findDownload(h)
	if d == nil {
		t.Fatal("download not found")
	}
	if d.TempDir != temp {
		t.Fatalf("temp dir = %q, want %q", d.TempDir, temp)
	}
	if err := e.ensurePartFile(d); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(temp, h.String()+".part")); err != nil {
		t.Fatalf("new partial not in temp: %v", err)
	}
}
