package engine

import (
	"os"
	"path/filepath"
	"testing"

	"mulez/internal/hash"
	"mulez/internal/safety"
)

func TestDownloadSafetyCollectsED2KEvidence(t *testing.T) {
	e := &Engine{}
	h := hash.Sum([]byte("fake-file"))
	d := &Download{
		Hash:  h,
		Name:  "Pelicula.2024.1080p.mkv",
		Size:  2 << 30,
		Dir:   t.TempDir(),
		Parts: []bool{false},
	}
	e.notePeerFilename(d, "Pelicula.2024.1080p.mkv")
	e.notePeerFilename(d, "Otro.Nombre.Completamente.Distinto.avi")
	e.noteFileComment(d, 1, "es un fake")
	snap := d.snapshot()
	if snap.Safety == nil {
		t.Fatal("snapshot sin informe de confianza")
	}
	if snap.Safety.Verdict != safety.VerdictFake {
		t.Fatalf("verdict=%s score=%d reasons=%+v", snap.Safety.Verdict, snap.Safety.Score, snap.Safety.Reasons)
	}
	if len(snap.Safety.Comments) != 1 || snap.Safety.Comments[0].Label != "Fake" {
		t.Fatalf("comments=%+v", snap.Safety.Comments)
	}
}

func TestDownloadSafetyDetectsHeaderMismatch(t *testing.T) {
	e := &Engine{}
	h := hash.Sum([]byte("header-file"))
	dir := t.TempDir()
	d := &Download{
		Hash:  h,
		Name:  "Pelicula.avi",
		Size:  1024,
		Dir:   dir,
		Parts: []bool{true},
	}
	path := filepath.Join(dir, h.String()+".part")
	if err := os.WriteFile(path, []byte("MZ\x90\x00\x03\x00\x00\x00fake executable payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.inspectPartHeader(d)
	snap := d.snapshot()
	if snap.Safety == nil || snap.Safety.Verdict != safety.VerdictFake {
		t.Fatalf("safety=%+v", snap.Safety)
	}
}
