package subtitles

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func makeSubtitleZip() []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("Show.S01E02.en.srt")
	_, _ = w.Write([]byte("1\n00:00:01,000 --> 00:00:02,000\nHello\n"))
	zw.Close()
	return buf.Bytes()
}

func TestOpenSubtitlesSearchDownload(t *testing.T) {
	zipData := makeSubtitleZip()
	var sawHash, sawQuery bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/file.zip" && (r.Header.Get("Api-Key") != "test-key" || !strings.HasPrefix(r.Header.Get("User-Agent"), "MuleZ")) {
			http.Error(w, fmt.Sprintf("missing headers %v", r.Header), http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/subtitles":
			if r.URL.Query().Get("moviehash") != "" {
				sawHash = true
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"total_count":1,"data":[{"id":"1","attributes":{"language":"en","download_count":100,"moviehash_match":true,"release":"Show.S01E02.1080p.WEB-DL","movie_name":"Show","year":2024,"season_number":1,"episode_number":2,"files":[{"file_id":101,"file_name":"Show.S01E02.en.srt"}]}}]}`))
				return
			}
			if r.URL.Query().Get("query") == "Show" {
				sawQuery = true
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"total_count":1,"data":[{"id":"2","attributes":{"language":"es","download_count":50,"release":"Show.S01E02.1080p.WEB-DL","movie_name":"Show","year":2024,"season_number":1,"episode_number":2,"files":[{"file_id":202,"file_name":"Show.S01E02.es.srt"}]}}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[]}`))
		case "/download":
			if r.Method != http.MethodPost {
				http.Error(w, "method", http.StatusMethodNotAllowed)
				return
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["file_id"] == nil {
				http.Error(w, `{"message":"no file_id"}`, http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"link": "http://" + r.Host + "/file.zip", "file_name": "Show.S01E02.en.zip"})
		case "/file.zip":
			_, _ = w.Write(zipData)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	o := NewOpenSubtitles("test-key", "MuleZ test")
	o.BaseURL = srv.URL
	o.Client = srv.Client()
	q := Query{Title: "Show", Season: 1, Episode: 2, Hash: "0123456789abcdef", Size: 12345, Languages: []string{"es", "en"}, Filename: "Show.S01E02.1080p.WEB-DL.mkv"}
	cands, err := o.Search(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	if !sawHash || !sawQuery {
		t.Fatalf("hash=%v query=%v", sawHash, sawQuery)
	}
	if len(cands) != 2 {
		t.Fatalf("candidates = %+v", cands)
	}
	if cands[0].Language != "en" || !cands[0].HashMatch || cands[0].FileID != 101 {
		t.Fatalf("hash candidate first = %+v", cands[0])
	}
	if cands[1].Language != "es" || cands[1].FileID != 202 {
		t.Fatalf("query candidate = %+v", cands[1])
	}

	dl, err := o.Download(context.Background(), 101)
	if err != nil {
		t.Fatal(err)
	}
	if len(dl.Data) == 0 || dl.FileName != "Show.S01E02.en.zip" {
		t.Fatalf("download = %q %d", dl.FileName, len(dl.Data))
	}
}

func TestOpenSubtitlesEpisodeSearchDropsYearAndReadsFeatureDetails(t *testing.T) {
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/subtitles" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		queries = append(queries, r.URL.RawQuery)
		// The real API returns nothing when a year is combined with the
		// episode, and may report season/episode only under feature_details.
		if q.Get("year") != "" || q.Get("season_number") != "2" || q.Get("episode_number") != "3" {
			_, _ = w.Write([]byte(`{"total_count":0,"data":[]}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"total_count":2,"data":[
			{"id":"1","attributes":{"language":"es","download_count":4000,"moviehash_match":false,"release":"Dark Matter 2x03","feature_details":{"title":"Dark Matter","year":2025,"season_number":2,"episode_number":3},"files":[{"file_id":301,"file_name":"Dark.Matter.S02E03.es.srt"}]}},
			{"id":"2","attributes":{"language":"en","download_count":9000,"moviehash_match":false,"release":"Dark.Matter.2024.S02E03.1080p.WEB.H264-CAKES","feature_details":{"title":"Dark Matter","year":2025,"season_number":2,"episode_number":3},"files":[{"file_id":302,"file_name":"Dark.Matter.S02E03.en.srt"}]}}
		]}`))
	}))
	defer srv.Close()

	o := NewOpenSubtitles("test-key", "MuleZ test")
	o.BaseURL = srv.URL
	o.Client = srv.Client()
	q := Query{
		Title: "Dark Matter", Year: 2024, Season: 2, Episode: 3,
		Languages: []string{"es", "en"},
		Filename:  "Dark.Matter.2024.S02E03.720p.HEVC.x265-MeGusta[EZTVx.to].mkv",
	}
	cands, err := o.Search(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 2 {
		t.Fatalf("candidates = %+v, queries = %v", cands, queries)
	}
	if len(queries) == 0 || strings.Contains(queries[0], "year=") {
		t.Fatalf("first query should omit year for episodes: %v", queries)
	}
	cands2, err := o.Search(context.Background(), Query{
		Title: "Dark Matter", Year: 2024, Season: 2, Episode: 3, Languages: []string{"es", "en"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(cands2) != 2 || cands2[0].Score <= 0 {
		t.Fatalf("candidates without filename = %+v", cands2)
	}
}

func TestSubtitleQueryAttempts(t *testing.T) {
	got := subtitleQueryAttempts(Query{Title: "Dark Matter", Year: 2024, Season: 2, Episode: 3})
	if len(got) != 3 {
		t.Fatalf("attempts = %+v", got)
	}
	if got[0].Season != 2 || got[0].Episode != 3 || got[0].Year != 0 {
		t.Fatalf("first attempt = %+v", got[0])
	}
	if got[1].Query != "Dark Matter S02E03" {
		t.Fatalf("second attempt = %+v", got[1])
	}
	if got[2].Year != 2024 || got[2].Query != "Dark Matter" {
		t.Fatalf("third attempt = %+v", got[2])
	}
}

func TestOpenSubtitlesMissingKey(t *testing.T) {
	o := NewOpenSubtitles("", "MuleZ test")
	if _, err := o.Search(context.Background(), Query{Title: "x", Languages: []string{"en"}}); !errors.Is(err, ErrNoAPIKey) {
		t.Fatalf("err = %v", err)
	}
}
