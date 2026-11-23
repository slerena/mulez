package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"mulez/internal/hash"
)

func TestAlternativeQueryAndMatching(t *testing.T) {
	name := "Tren.De.Noche.A.Lisboa.(2013).(Spanish).HDrip.XviD-mp3.avi"
	query := alternativeQuery(name)
	if query != "tren noche lisboa 2013" {
		t.Fatalf("query = %q", query)
	}
	original := significantTokens(name)
	shared, ok := alternativeMatches(original, "Tren de noche a Lisboa 2013 DVDRip.avi")
	if !ok || shared < 4 {
		t.Fatalf("copia válida rechazada: shared=%d ok=%v", shared, ok)
	}
	if _, ok := alternativeMatches(original, "Otra pelicula completamente distinta.avi"); ok {
		t.Fatal("nombre no relacionado aceptado")
	}
}

func TestHiddenSearchDoesNotPolluteCurrentResults(t *testing.T) {
	e := &Engine{
		searchID:       "user-search",
		searchSessions: map[string]*searchSession{},
		results:        []SearchResult{{Hash: "user", Name: "user file"}},
		log:            testLogger(),
	}
	e.searchSessions["hidden"] = &searchSession{
		id: "hidden", hidden: true, matcher: newQueryMatcher("foo"),
	}
	e.onSearchResultsFor("hidden", []SearchResult{{Hash: "a", Name: "foo.bar"}})
	if got := e.ResultsFor("hidden"); len(got) != 1 {
		t.Fatalf("resultados ocultos = %+v", got)
	}
	if len(e.results) != 1 || e.results[0].Hash != "user" {
		t.Fatalf("resultados visibles contaminados: %+v", e.results)
	}
	// A late result for a closed session must be ignored.
	e.onSearchResultsFor("closed-session", []SearchResult{{Hash: "late", Name: "late file"}})
	if len(e.results) != 1 || e.results[0].Hash != "user" {
		t.Fatalf("resultado tardío contaminó la vista: %+v", e.results)
	}
}

func TestCheckAlternativeSourcesWithoutSources(t *testing.T) {
	oldSource, oldSearch := alternativeSourceWait, alternativeSearchWait
	alternativeSourceWait = 50 * time.Millisecond
	alternativeSearchWait = 50 * time.Millisecond
	defer func() { alternativeSourceWait, alternativeSearchWait = oldSource, oldSearch }()

	e := testServerEngine(t)
	h := hash.Sum([]byte("empty-swarm"))
	d := &Download{Hash: h, Name: "Foo Bar 2020.avi", Size: 100, State: DownloadError}
	e.mu.Lock()
	e.downloads[h] = d
	e.downloadOrder = append(e.downloadOrder, h)
	e.mu.Unlock()

	report, err := e.CheckAlternativeSources(context.Background(), h)
	if err != nil {
		t.Fatal(err)
	}
	if report.Sources != 0 || report.NewSources != 0 {
		t.Fatalf("report = %+v", report)
	}
	if !strings.Contains(report.Error, "not connected") {
		t.Fatalf("error esperado, got %q", report.Error)
	}
	if report.Alternatives == nil {
		t.Fatal("las alternativas deben ser una lista vacía, no nil")
	}
}
