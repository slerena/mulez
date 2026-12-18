package subtitles

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"mulez/internal/settings"
)

func TestEnsureForPlaybackDownloadsMissingLanguage(t *testing.T) {
	svc, fp, _ := testService(t)
	res, err := svc.EnsureForPlayback(context.Background(), "Show.S01E02.1080p.WEB-DL.mkv", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Downloaded) != 1 || res.Downloaded[0].Language != "en" {
		t.Fatalf("downloaded = %+v", res.Downloaded)
	}
	if len(res.Video.Existing) != 2 || len(res.Video.Missing) != 0 {
		t.Fatalf("video = %+v", res.Video)
	}
	if _, err := os.Stat(filepath.Join(svc.root, "Show.S01E02.1080p.WEB-DL.en.srt")); err != nil {
		t.Fatal(err)
	}
	if res.Error != "" {
		t.Fatalf("unexpected error field: %s", res.Error)
	}
	fp.mu.Lock()
	defer fp.mu.Unlock()
	if fp.downloads != 1 {
		t.Fatalf("downloads = %d", fp.downloads)
	}
}

func TestEnsureForPlaybackWithoutAPIKey(t *testing.T) {
	svc, _, st := testService(t)
	st.OpenSubtitlesAPIKey = ""
	svc.getSettings = func() settings.Settings { return st }
	res, err := svc.EnsureForPlayback(context.Background(), "Show.S01E02.1080p.WEB-DL.mkv", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Downloaded) != 0 || len(res.Video.Missing) != 1 || res.Video.Missing[0] != "en" {
		t.Fatalf("result = %+v", res)
	}
}

func TestVideoDetails(t *testing.T) {
	svc, _, _ := testService(t)
	v, err := svc.Video("Show.S01E02.1080p.WEB-DL.mkv")
	if err != nil {
		t.Fatal(err)
	}
	if v.Path != "Show.S01E02.1080p.WEB-DL.mkv" || len(v.Existing) != 1 || len(v.Missing) != 1 {
		t.Fatalf("video = %+v", v)
	}
}
