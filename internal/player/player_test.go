package player

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCanDirectPlay(t *testing.T) {
	cases := []struct {
		ext, v, a, p string
		want         bool
	}{
		{".mp4", "h264", "aac", "yuv420p", true},
		{".mp4", "h264", "ac3", "yuv420p", false},
		{".mp4", "hevc", "aac", "yuv420p", false},
		{".webm", "vp9", "opus", "yuv420p", true},
		{".webm", "h264", "opus", "yuv420p", false},
		{".mkv", "h264", "aac", "yuv420p", false},
		{".avi", "mpeg4", "mp3", "yuv420p", false},
		{".mp4", "h264", "aac", "yuv420p10le", false},
	}
	m := &Manager{}
	for _, c := range cases {
		got, _ := m.canDirectPlay(c.ext, c.v, c.a, c.p)
		if got != c.want {
			t.Errorf("canDirectPlay(%s,%s,%s,%s) = %v, want %v", c.ext, c.v, c.a, c.p, got, c.want)
		}
	}
}

func TestResolveRejectsEscapesAndNonVideo(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "movie.mkv"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New(Config{Root: root, CacheDir: t.TempDir()})
	if _, clean, _, err := m.resolve("movie.mkv"); err != nil || clean != "movie.mkv" {
		t.Fatalf("resolve movie: %q %v", clean, err)
	}
	if _, _, _, err := m.resolve("../movie.mkv"); err == nil {
		t.Fatal("expected escape rejection")
	}
	if _, _, _, err := m.resolve("notes.txt"); !errors.Is(err, ErrNotVideo) {
		t.Fatalf("err = %v", err)
	}
	if _, _, _, err := m.resolve("missing.mkv"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing err = %v", err)
	}
}

func TestSegmentPathValidation(t *testing.T) {
	m := &Manager{sessions: map[string]*session{}}
	dir := t.TempDir()
	s := &session{id: "abc", dir: dir}
	m.sessions["abc"] = s
	if err := os.WriteFile(filepath.Join(dir, "seg_000001.ts"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SegmentPath("abc", "seg_000001.ts"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../x", "seg_1.ts", "index.m3u8", "seg_000001.ts/../x"} {
		if _, err := m.SegmentPath("abc", bad); err == nil {
			t.Errorf("expected rejection for %q", bad)
		}
	}
	if _, err := m.SegmentPath("nope", "seg_000001.ts"); !errors.Is(err, ErrBadSession) {
		t.Fatalf("err = %v", err)
	}
}

func TestOpenWithFakeFFprobe(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "movie.mp4"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ffprobe := filepath.Join(dir, "ffprobe.sh")
	script := `#!/bin/sh
echo '{"format":{"format_name":"mov,mp4","duration":"12.5"},"streams":[{"codec_type":"video","codec_name":"h264","pix_fmt":"yuv420p","width":1280,"height":720},{"codec_type":"audio","codec_name":"aac"}]}'
`
	if err := os.WriteFile(ffprobe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	m := New(Config{Root: root, CacheDir: filepath.Join(dir, "cache"), FFprobe: ffprobe})
	probe, err := m.Open(context.Background(), "movie.mp4")
	if err != nil {
		t.Fatal(err)
	}
	if probe.Mode != "direct" || probe.VideoCodec != "h264" || probe.AudioCodec != "aac" || probe.Duration != 12.5 {
		t.Fatalf("probe = %+v", probe)
	}
}
