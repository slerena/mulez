package engine

import "testing"

func TestQueryMatcherMultiKeyword(t *testing.T) {
	q := newQueryMatcher("The Show")
	if !q.matches("The.Show.S01E01.1080p.mkv") {
		t.Fatal("separadores y mayusculas deberian coincidir")
	}
	if q.matches("Show.S02.mkv") {
		t.Fatal("una palabra suelta no debe pasar si falta la otra")
	}
	if q.matches("Otra pelicula.mkv") {
		t.Fatal("resultado sin ninguna palabra no debe pasar")
	}
}

func TestQueryMatcherAccentsAndPhrases(t *testing.T) {
	q := newQueryMatcher("película española")
	if !q.matches("Pelicula.Espanola.2019.mkv") {
		t.Fatal("deberia ignorar acentos")
	}
	if !q.matches("La Pelicula Espanola (2019).mkv") {
		t.Fatal("deberia coincidir con articulo delante")
	}
	phrase := newQueryMatcher(`"the show"`)
	if !phrase.matches("The.Show.S01.mkv") {
		t.Fatal("la frase deberia coincidir con separadores")
	}
	if phrase.matches("The Other Show S01.mkv") {
		t.Fatal("la frase no deberia coincidir con palabras separadas")
	}
}

func TestQueryMatcherExclude(t *testing.T) {
	q := newQueryMatcher("ubuntu -server")
	if !q.matches("ubuntu-24.04-desktop-amd64.iso") {
		t.Fatal("desktop deberia pasar")
	}
	if q.matches("ubuntu-24.04-live-server-amd64.iso") {
		t.Fatal("server deberia quedar excluido")
	}
}

func TestQueryMatcherHashes(t *testing.T) {
	q := newQueryMatcher("0123456789ABCDEF0123456789ABCDEF")
	if !q.matches("cualquier-nombre.bin") {
		t.Fatal("un hash no debe filtrar por nombre")
	}
	link := newQueryMatcher("ed2k://|file|algo.bin|1234|0123456789ABCDEF0123456789ABCDEF|/")
	if !link.matches("otro-nombre.bin") {
		t.Fatal("un enlace ed2k no debe filtrar por nombre")
	}
}

func TestSearchSessionFiltersResults(t *testing.T) {
	e := &Engine{
		searchID:       "s1",
		searchSessions: map[string]*searchSession{},
		log:            testLogger(),
	}
	e.searchSessions["s1"] = &searchSession{
		id: "s1", query: "the show", network: "all", matcher: newQueryMatcher("the show"),
	}
	e.onSearchResultsFor("s1", []SearchResult{
		{Hash: "a", Name: "The.Show.S01E01.1080p.mkv"},
		{Hash: "b", Name: "Show.S02.mkv"},
		{Hash: "c", Name: "Otra pelicula.mkv"},
	})
	got := e.ResultsFor("s1")
	if len(got) != 1 || got[0].Hash != "a" {
		t.Fatalf("resultados = %+v", got)
	}
}
