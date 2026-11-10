package engine

import (
	"path/filepath"
	"testing"
	"time"
)

func TestSearchSessionsKeepResultsSeparate(t *testing.T) {
	e := New(Config{StatePath: filepath.Join(t.TempDir(), "state.json")})
	now := time.Now()
	e.mu.Lock()
	e.searchSessions["a"] = &searchSession{id: "a", query: "alpha", results: nil, started: now, updated: now}
	e.searchSessions["b"] = &searchSession{id: "b", query: "beta", results: nil, started: now, updated: now}
	e.searchID = "a"
	e.mu.Unlock()

	e.onSearchResultsFor("a", []SearchResult{{Hash: "aaa", Name: "alpha", Network: "Kad"}})
	e.onSearchResultsFor("b", []SearchResult{{Hash: "bbb", Name: "beta", Network: "eD2k"}})

	alpha := e.ResultsFor("a")
	beta := e.ResultsFor("b")
	if len(alpha) != 1 || alpha[0].Hash != "aaa" {
		t.Fatalf("alpha = %+v", alpha)
	}
	if len(beta) != 1 || beta[0].Hash != "bbb" {
		t.Fatalf("beta = %+v", beta)
	}
}
