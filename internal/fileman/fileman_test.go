package fileman

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListMkdirMoveDelete(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "Incoming"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Incoming", "movie.mkv"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	clean, entries, err := m.List("")
	if err != nil || clean != "" || len(entries) != 1 || !entries[0].IsDir {
		t.Fatalf("list = %q %+v %v", clean, entries, err)
	}
	if err := m.Mkdir("Classified/Action"); err != nil {
		t.Fatal(err)
	}
	if err := m.Move("Incoming/movie.mkv", "Classified/Action"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "Classified", "Action", "movie.mkv")); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete("Classified"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "Classified")); !os.IsNotExist(err) {
		t.Fatalf("delete left directory: %v", err)
	}
}

func TestRejectsTraversalAndSymlinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	m, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.List("../"); err == nil {
		t.Fatal("expected traversal rejection")
	}
	if _, _, err := m.List("link"); err == nil {
		t.Fatal("expected symlink rejection")
	}
	if err := m.Mkdir("link"); err == nil {
		t.Fatal("expected symlink mkdir rejection")
	}
	if err := m.Delete(""); err == nil {
		t.Fatal("expected root delete rejection")
	}
}

func TestMoveIntoExistingDirectoryAndRename(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "A"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "B"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "A", "one.txt"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, _ := New(root)
	if err := m.Move("A/one.txt", "B"); err != nil {
		t.Fatal(err)
	}
	if err := m.Move("B/one.txt", "B/two.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "B", "two.txt")); err != nil {
		t.Fatal(err)
	}
}

func TestSearchFindsFoldersAndFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "Peliculas", "Acción"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Peliculas", "Accion total.mkv"), []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "otra-cosa.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	m, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	entries, truncated, err := m.Search("accion", 100)
	if err != nil || truncated {
		t.Fatalf("search err=%v truncated=%v", err, truncated)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %+v", entries)
	}
	if !entries[0].IsDir || entries[0].Path != "Peliculas/Acción" {
		t.Fatalf("first = %+v", entries[0])
	}
	if entries[1].IsDir || entries[1].Path != "Peliculas/Accion total.mkv" {
		t.Fatalf("second = %+v", entries[1])
	}
	if all, _, err := m.Search("pelic", 100); err != nil || len(all) != 1 || all[0].Path != "Peliculas" {
		t.Fatalf("folder search = %+v err=%v", all, err)
	}
	if none, _, err := m.Search("zzz", 100); err != nil || len(none) != 0 {
		t.Fatalf("empty search = %+v err=%v", none, err)
	}
}

func TestOverviewIncludesDiskUsage(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "file.bin"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	o, err := m.Overview()
	if err != nil {
		t.Fatal(err)
	}
	if o.Used != 4 || o.Files != 1 {
		t.Fatalf("overview = %+v", o)
	}
	if o.Disk.Total <= 0 || o.Disk.Available <= 0 || o.Disk.UsedPercent < 0 {
		t.Fatalf("disk = %+v", o.Disk)
	}
}
