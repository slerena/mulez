package dlna

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildDIDLUsesTranscodeResourceForVideo(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "Movie.mkv"), "movie")
	idx, err := scanMedia(root)
	if err != nil {
		t.Fatal(err)
	}
	s := New(Config{
		Enabled: true, Root: root, FriendlyName: "MuleZ Test", DisableSSDP: true,
		TranscodeVideos: true, FFmpeg: "ffmpeg", TranscodeDir: t.TempDir(),
	})
	s.index = idx
	s.baseURL = "http://192.0.2.10:8200"
	node := idx.root.children[0]
	n := idx.nodes[idFor("Movie.mkv", false)]
	if n == nil {
		t.Fatal("node missing")
	}
	out := buildDIDL([]*mediaNode{node}, nil, s.resourceFor)
	if !strings.Contains(out, "/Transcode/"+n.id+"/Movie.mkv.ts") || !strings.Contains(out, "video/mp2t") {
		t.Fatalf("didl = %s", out)
	}
	if strings.Contains(out, `size="`) {
		t.Fatalf("transcoded resource must not declare original size: %s", out)
	}
}

func TestTranscodeHandlerStreamsFFmpegOutput(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "Movie.mkv"), "movie")
	idx, err := scanMedia(root)
	if err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	ffmpeg := filepath.Join(binDir, "fake-ffmpeg.sh")
	script := "#!/bin/sh\nprintf 'TSDATA'\n"
	if err := os.WriteFile(ffmpeg, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	s := New(Config{
		Enabled: true, Root: root, FriendlyName: "MuleZ Test", DisableSSDP: true,
		TranscodeVideos: true, FFmpeg: ffmpeg, TranscodeDir: t.TempDir(),
	})
	s.index = idx
	ts := httptest.NewServer(s.handler())
	defer ts.Close()
	s.baseURL = ts.URL

	n := idx.nodes[idFor("Movie.mkv", false)]
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/Transcode/"+n.id+"/Movie.mkv.ts", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "video/mp2t" {
		t.Fatalf("content-type = %q", ct)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "TSDATA" {
		t.Fatalf("body = %q", body)
	}
}

func TestTranscodeArgsBurnsSubtitle(t *testing.T) {
	s := &Server{cfg: Config{FFmpeg: "ffmpeg"}}
	args := strings.Join(s.transcodeArgs("/media/Movie.mkv", "/tmp/dlna-x/subtitle.srt"), " ")
	if !strings.Contains(args, "-f mpegts pipe:1") {
		t.Fatalf("missing mpegts output: %s", args)
	}
	if !strings.Contains(args, "subtitles=filename=/tmp/dlna-x/subtitle.srt") {
		t.Fatalf("missing subtitles filter: %s", args)
	}
	noSub := strings.Join(s.transcodeArgs("/media/Movie.mkv", ""), " ")
	if strings.Contains(noSub, "subtitles=") {
		t.Fatalf("unexpected subtitles filter: %s", noSub)
	}
}
