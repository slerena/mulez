package subtitles

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"mulez/internal/settings"
)

type fakeProvider struct {
	mu           sync.Mutex
	searches     int
	downloads    int
	candidates   []Candidate
	zipData      []byte
	downloadErr  error
	failFileIDs  map[int64]bool
	downloadedID []int64
}

func (f *fakeProvider) Name() string { return "opensubtitles" }

func (f *fakeProvider) Search(ctx context.Context, q Query) ([]Candidate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.searches++
	return append([]Candidate(nil), f.candidates...), nil
}

func (f *fakeProvider) Download(ctx context.Context, fileID int64) (ProviderDownload, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.downloads++
	f.downloadedID = append(f.downloadedID, fileID)
	if f.downloadErr != nil {
		return ProviderDownload{}, f.downloadErr
	}
	if f.failFileIDs[fileID] {
		return ProviderDownload{}, &ProviderError{Provider: "opensubtitles", Status: 404, Message: "subtitle file not found"}
	}
	return ProviderDownload{Data: f.zipData, FileName: "sub.zip"}, nil
}

func testSubtitleZip(name string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create(name)
	_, _ = w.Write([]byte("1\n00:00:01,000 --> 00:00:02,000\nHello\n"))
	zw.Close()
	return buf.Bytes()
}

func testService(t *testing.T) (*Service, *fakeProvider, settings.Settings) {
	t.Helper()
	root := t.TempDir()
	video := filepath.Join(root, "Show.S01E02.1080p.WEB-DL.mkv")
	data := make([]byte, 200*1024)
	if err := os.WriteFile(video, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Show.S01E02.1080p.WEB-DL.es.srt"), []byte("1\n00:00:01,000 --> 00:00:02,000\nHola\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := settings.Settings{
		SubtitleLanguages: []string{"es", "en"}, OpenSubtitlesAPIKey: "test-key", SubtitlesAuto: true,
	}
	fp := &fakeProvider{
		candidates: []Candidate{
			{Provider: "opensubtitles", FileID: 101, Language: "en", Release: "Show.S01E02.1080p.WEB-DL", HashMatch: true, Score: 150},
			{Provider: "opensubtitles", FileID: 202, Language: "es", Release: "Show.S01E02.1080p.WEB-DL", Score: 40},
		},
		zipData: testSubtitleZip("Show.S01E02.en.srt"),
	}
	svc := NewWithProvider(root, func() settings.Settings { return st }, func(settings.Settings) (Provider, error) { return fp, nil }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return svc, fp, st
}

func TestLibraryAndExistingSubtitles(t *testing.T) {
	svc, _, _ := testService(t)
	lib, err := svc.Library()
	if err != nil {
		t.Fatal(err)
	}
	if lib.Total != 1 || lib.Missing != 1 || !lib.APIKeyConfigured || !lib.Auto {
		t.Fatalf("library = %+v", lib)
	}
	v := lib.Videos[0]
	if v.MediaInfo.Title != "Show" || v.Season != 1 || v.Episode != 2 {
		t.Fatalf("media = %+v", v.MediaInfo)
	}
	if len(v.Existing) != 1 || v.Existing[0] != "es" {
		t.Fatalf("existing = %+v", v.Existing)
	}
	if len(v.Missing) != 1 || v.Missing[0] != "en" {
		t.Fatalf("missing = %+v", v.Missing)
	}
}

func TestSearchCacheAndDownload(t *testing.T) {
	svc, fp, _ := testService(t)
	ctx := context.Background()
	rel := "Show.S01E02.1080p.WEB-DL.mkv"
	res, err := svc.Search(ctx, rel, []string{"es", "en"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Candidates) != 2 || res.Hash == "" {
		t.Fatalf("search = %+v", res)
	}
	if _, err := svc.Search(ctx, rel, []string{"es", "en"}); err != nil {
		t.Fatal(err)
	}
	fp.mu.Lock()
	searches := fp.searches
	fp.mu.Unlock()
	if searches != 1 {
		t.Fatalf("search no cacheada: %d llamadas", searches)
	}

	saved, err := svc.Download(ctx, rel, "opensubtitles", 101, "en", false)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Path != "Show.S01E02.1080p.WEB-DL.en.srt" || saved.Format != "srt" {
		t.Fatalf("saved = %+v", saved)
	}
	raw, err := os.ReadFile(filepath.Join(svc.root, filepath.FromSlash(saved.Path)))
	if err != nil || !bytes.Contains(raw, []byte("Hello")) {
		t.Fatalf("saved file: %q %v", raw, err)
	}
	var conflict *ConflictError
	if _, err := svc.Download(ctx, rel, "opensubtitles", 101, "en", false); !errors.As(err, &conflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
	if _, err := svc.Download(ctx, rel, "opensubtitles", 101, "en", true); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	if _, err := svc.Download(ctx, "../escape.mkv", "opensubtitles", 101, "en", false); !errors.Is(err, ErrOutsideRoot) {
		t.Fatalf("path traversal: %v", err)
	}
}

func TestAutoProcessDownloadsMissingLanguage(t *testing.T) {
	svc, fp, _ := testService(t)
	svc.autoProcess(context.Background())
	path := filepath.Join(svc.root, "Show.S01E02.1080p.WEB-DL.en.srt")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("auto subtitle missing: %v", err)
	}
	fp.mu.Lock()
	downloads := fp.downloads
	fp.mu.Unlock()
	if downloads != 1 {
		t.Fatalf("downloads = %d", downloads)
	}
	lib, _ := svc.Library()
	if lib.Missing != 0 {
		t.Fatalf("library still missing: %+v", lib)
	}
}

func TestAutoProcessQuotaDoesNotCooldown(t *testing.T) {
	svc, fp, _ := testService(t)
	fp.mu.Lock()
	fp.downloadErr = &ProviderError{Provider: "opensubtitles", Status: 406, Message: "quota exceeded"}
	fp.mu.Unlock()
	svc.autoProcess(context.Background())
	if svc.autoCoolingDown("Show.S01E02.1080p.WEB-DL.mkv", "en") {
		t.Fatal("quota error must not put the video on a 6h cooldown")
	}
	if _, err := os.Stat(filepath.Join(svc.root, "Show.S01E02.1080p.WEB-DL.en.srt")); !os.IsNotExist(err) {
		t.Fatalf("unexpected subtitle file: %v", err)
	}
	// Pretend the quota reset window has passed.
	svc.autoMu.Lock()
	svc.quotaUntil = time.Time{}
	svc.autoMu.Unlock()
	fp.mu.Lock()
	fp.downloadErr = nil
	fp.mu.Unlock()
	svc.autoProcess(context.Background())
	if _, err := os.Stat(filepath.Join(svc.root, "Show.S01E02.1080p.WEB-DL.en.srt")); err != nil {
		t.Fatalf("subtitle not downloaded after quota cleared: %v", err)
	}
}

func TestSortVideosForAutoPriority(t *testing.T) {
	videos := []Video{
		{Path: "old.mkv", Modified: 100},
		{Path: "torrents/Dark.Matter.2024.S02E03.720p.mkv", Modified: 200},
		{Path: "newest.mkv", Modified: 300},
		{Path: "second-priority.mkv", Modified: 50},
	}
	sortVideosForAuto(videos, []string{"Dark.Matter.2024.S02E03", "second-priority"})
	want := []string{"torrents/Dark.Matter.2024.S02E03.720p.mkv", "second-priority.mkv", "newest.mkv", "old.mkv"}
	for i, w := range want {
		if videos[i].Path != w {
			t.Fatalf("order[%d] = %q, want %q (all %+v)", i, videos[i].Path, w, videos)
		}
	}
}

func TestAutoProcessFallsBackToNextCandidate(t *testing.T) {
	svc, fp, _ := testService(t)
	fp.mu.Lock()
	fp.candidates = []Candidate{
		{Provider: "opensubtitles", FileID: 101, Language: "en", Release: "Show.S01E02.dead", Score: 90},
		{Provider: "opensubtitles", FileID: 102, Language: "en", Release: "Show.S01E02.good", Score: 80},
	}
	fp.failFileIDs = map[int64]bool{101: true}
	fp.mu.Unlock()
	svc.autoProcess(context.Background())
	if _, err := os.Stat(filepath.Join(svc.root, "Show.S01E02.1080p.WEB-DL.en.srt")); err != nil {
		t.Fatalf("subtitle not saved via fallback candidate: %v", err)
	}
	fp.mu.Lock()
	ids := append([]int64(nil), fp.downloadedID...)
	fp.mu.Unlock()
	if len(ids) != 2 || ids[0] != 101 || ids[1] != 102 {
		t.Fatalf("download attempts = %v, want [101 102]", ids)
	}
	if svc.autoCoolingDown("Show.S01E02.1080p.WEB-DL.mkv", "en") {
		t.Fatal("successful fallback must not cool down the language")
	}
}

func TestQuotaResetForParsesRenewalTime(t *testing.T) {
	renew := time.Now().UTC().Add(90 * time.Minute).Truncate(time.Second)
	err := &ProviderError{Provider: "opensubtitles", Status: 406, Message: "You have downloaded your allowed 5 subtitles for 24h.Your quota will be renewed in 01 hours and 30 minutes (" + renew.Format("2006-01-02 15:04:05") + " UTC) ts=1797805232  (HTTP 406)"}
	got := quotaResetFor(err, 406)
	if got.Unix() != renew.Unix() {
		t.Fatalf("reset = %v, want %v", got, renew)
	}
	waitMsg := &ProviderError{Provider: "opensubtitles", Status: 406, Message: "Your quota will be renewed in 01 hours and 30 minutes"}
	if got := quotaResetFor(waitMsg, 406); got.Before(time.Now().Add(80 * time.Minute)) {
		t.Fatalf("wait reset = %v", got)
	}
	if fallback := quotaResetFor(errors.New("other"), 406); time.Until(fallback) < 50*time.Minute {
		t.Fatalf("fallback = %v", fallback)
	}
}

func TestNoAPIKey(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "movie.mkv"), make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	st := settings.Settings{SubtitleLanguages: []string{"es"}}
	svc := NewWithProvider(root, func() settings.Settings { return st }, func(settings.Settings) (Provider, error) { return nil, ErrNoAPIKey }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := svc.Search(context.Background(), "movie.mkv", []string{"es"}); !errors.Is(err, ErrNoAPIKey) {
		t.Fatalf("err = %v", err)
	}
	lib, err := svc.Library()
	if err != nil || lib.APIKeyConfigured {
		t.Fatalf("library = %+v err=%v", lib, err)
	}
}
