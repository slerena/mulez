package torrent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	testHashA = "224bf45881252643dfc2e71abc7b2660a21c68c4"
	testHashB = "ce9156eb497762f8b7577b71c0647a4b0c3423e1"
	testHashC = "ccac811e217609f25082495a63abaeb6f12f44a2"
	testHashD = "a017ac9bf02de9e36f1f9177bdb60612186b0b0d"
)

func TestTPBProviderSearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/q.php" || r.URL.Query().Get("q") != "inception" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`[
			{"id":"7349754","name":"Inception (2010) 1080p BrRip","info_hash":"224BF45881252643DFC2E71ABC7B2660A21C68C4","seeders":"898","leechers":"64","size":"1991613584","category":"207"},
			{"id":"99","name":"Adult movie","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","seeders":"10","leechers":"1","size":"1000","category":"501"},
			{"id":"0","name":"No results returned","info_hash":"0000000000000000000000000000000000000000","seeders":"0","leechers":"0","size":"0","category":"0"}
		]`))
	}))
	defer srv.Close()
	p := NewTPBProvider()
	p.BaseURL = srv.URL
	p.Client = srv.Client()
	results, err := p.Search(context.Background(), "inception")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %+v", results)
	}
	r := results[0]
	if r.Hash != testHashA || r.Seeders != 898 || r.Leechers != 64 || r.Size != 1991613584 || r.Type != "Vídeo" || r.Provider != "TPB" {
		t.Fatalf("result = %+v", r)
	}
	if !strings.HasPrefix(r.Magnet, "magnet:?xt=urn:btih:"+testHashA) || !strings.Contains(r.Magnet, "tr=udp") {
		t.Fatalf("magnet = %s", r.Magnet)
	}
}

func TestYTSProviderSearchAndFallback(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusBadGateway)
	}))
	defer bad.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("query_term") != "inception" {
			http.Error(w, "query", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"status":"ok","data":{"movies":[{"title_long":"Inception (2010)","torrents":[
			{"hash":"CE9156EB497762F8B7577B71C0647A4B0C3423E1","quality":"1080p","type":"bluray","video_codec":"x264","seeds":100,"peers":72,"size":"1.85 GB","size_bytes":1986422374}
		]}]}}`))
	}))
	defer good.Close()
	p := NewYTSProvider()
	p.BaseURLs = []string{bad.URL, good.URL}
	p.Client = good.Client()
	results, err := p.Search(context.Background(), "inception")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %+v", results)
	}
	r := results[0]
	if r.Hash != testHashB || r.Seeders != 100 || r.Leechers != 72 || r.Size != 1986422374 {
		t.Fatalf("result = %+v", r)
	}
	if !strings.Contains(r.Name, "Inception (2010)") || !strings.Contains(r.Name, "1080p") || r.Type != "Vídeo" {
		t.Fatalf("name/type = %q %q", r.Name, r.Type)
	}
}

func TestNyaaProviderSearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != "inception" {
			http.Error(w, "query", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<rss xmlns:nyaa="https://nyaa.si/xmlns/nyaa" version="2.0"><channel>
<item>
  <title>Inception [1080p]</title>
  <nyaa:seeders>10</nyaa:seeders>
  <nyaa:leechers>2</nyaa:leechers>
  <nyaa:infoHash>ccac811e217609f25082495a63abaeb6f12f44a2</nyaa:infoHash>
  <nyaa:categoryId>1_2</nyaa:categoryId>
  <nyaa:size>99.4 MiB</nyaa:size>
</item>
</channel></rss>`))
	}))
	defer srv.Close()
	p := NewNyaaProvider()
	p.BaseURL = srv.URL
	p.Client = srv.Client()
	results, err := p.Search(context.Background(), "inception")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %+v", results)
	}
	r := results[0]
	if r.Hash != testHashC || r.Seeders != 10 || r.Leechers != 2 || r.Type != "Vídeo" || r.Size != parseHumanSize("99.4 MiB") {
		t.Fatalf("result = %+v", r)
	}
}

func TestEZTVProviderIMDbOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("imdb_id") != "0944947" {
			http.Error(w, "imdb", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"torrents":[{"hash":"a017ac9bf02de9e36f1f9177bdb60612186b0b0d","filename":"Game.of.Thrones.S01E10.mkv","magnet_url":"magnet:?xt=urn:btih:a017ac9bf02de9e36f1f9177bdb60612186b0b0d&dn=got","seeds":8,"peers":1,"size_bytes":"10387327388"}]}`))
	}))
	defer srv.Close()
	p := NewEZTVProvider()
	p.BaseURL = srv.URL
	p.Client = srv.Client()
	results, err := p.Search(context.Background(), "game of thrones")
	if err != nil || len(results) != 0 {
		t.Fatalf("text query should not call EZTV: %v %+v", err, results)
	}
	results, err = p.Search(context.Background(), "tt0944947")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %+v", results)
	}
	r := results[0]
	if r.Hash != testHashD || r.Seeders != 8 || r.Leechers != 1 || r.Size != 10387327388 || r.Provider != "EZTV" {
		t.Fatalf("result = %+v", r)
	}
}

type fakeSearchProvider struct {
	name    string
	results []SearchResult
	err     error
}

func (f fakeSearchProvider) Name() string { return f.name }
func (f fakeSearchProvider) Search(context.Context, string) ([]SearchResult, error) {
	return f.results, f.err
}

func TestSearcherDedupesAndToleratesProviderFailures(t *testing.T) {
	s := &Searcher{Providers: []SearchProvider{
		fakeSearchProvider{name: "A", results: []SearchResult{
			{Name: "Movie A", Hash: strings.ToUpper(testHashA), Size: 10, Seeders: 5, Sources: 5, Type: "Vídeo"},
		}},
		fakeSearchProvider{name: "B", results: []SearchResult{
			{Name: "Movie A better", Hash: testHashA, Size: 10, Seeders: 50, Sources: 50, Type: "Vídeo"},
			{Name: "Movie B", Hash: testHashB, Size: 20, Seeders: 10, Sources: 10, Type: "Vídeo"},
		}},
		fakeSearchProvider{name: "Broken", err: context.DeadlineExceeded},
	}}
	resp, err := s.Search(context.Background(), "movie")
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Results) != 2 {
		t.Fatalf("results = %+v", resp.Results)
	}
	if resp.Results[0].Hash != testHashA || resp.Results[0].Seeders != 50 || resp.Results[0].Name != "Movie A better" {
		t.Fatalf("dedupe/sort failed: %+v", resp.Results)
	}
	if resp.Results[1].Hash != testHashB || resp.Results[1].Network != Network || !strings.HasPrefix(resp.Results[1].Magnet, "magnet:?xt=urn:btih:"+testHashB) {
		t.Fatalf("second result = %+v", resp.Results[1])
	}
	failed := false
	for _, p := range resp.Providers {
		if p.Name == "Broken" && p.Error != "" {
			failed = true
		}
	}
	if !failed {
		t.Fatalf("provider status = %+v", resp.Providers)
	}

	_, err = (&Searcher{Providers: []SearchProvider{fakeSearchProvider{name: "Broken", err: context.DeadlineExceeded}}}).Search(context.Background(), "x")
	if err == nil {
		t.Fatal("expected error when every provider fails")
	}
}
