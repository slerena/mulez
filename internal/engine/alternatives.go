package engine

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"mulez/internal/hash"
)

var alternativeSourceWait = 4 * time.Second
var alternativeSearchWait = 6 * time.Second

// SourceCheck is the result of looking for fresh sources and, when the exact
// hash has none, for other copies of the same content.
type SourceCheck struct {
	Hash         string         `json:"hash"`
	Name         string         `json:"name"`
	Sources      int            `json:"sources"`
	NewSources   int            `json:"new_sources"`
	Error        string         `json:"error,omitempty"`
	Alternatives []SearchResult `json:"alternatives"`
}

// CheckAlternativeSources forces a fresh source lookup for one download,
// waits briefly for answers and, if the swarm is empty, searches Kad for files
// with a similar name.
func (e *Engine) CheckAlternativeSources(ctx context.Context, h hash.Hash) (SourceCheck, error) {
	d := e.findDownload(h)
	if d == nil {
		return SourceCheck{}, errNotDownload
	}
	if ctx == nil {
		ctx = context.Background()
	}
	d.mu.RLock()
	name, size := d.Name, d.Size
	before := len(d.Sources)
	d.mu.RUnlock()

	e.ResetSourceCooldowns()
	e.mu.Lock()
	delete(e.lastSourceRequest, h)
	e.mu.Unlock()

	checkErr := e.getSources(h, size, true)
	e.startNextSource(d)

	deadline := time.Now().Add(alternativeSourceWait)
	for {
		if time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			goto done
		case <-time.After(200 * time.Millisecond):
		}
	}
done:
	d.mu.RLock()
	after := len(d.Sources)
	d.mu.RUnlock()
	report := SourceCheck{
		Hash: h.String(), Name: name, Sources: after,
		Alternatives: []SearchResult{},
	}
	if after > before {
		report.NewSources = after - before
	}
	if checkErr != nil {
		report.Error = checkErr.Error()
	}
	if after == 0 {
		report.Alternatives = e.findAlternativeCopies(ctx, h, name)
	}
	return report, nil
}

var alternativeStopWords = map[string]bool{
	"spanish": true, "english": true, "espanol": true, "latino": true,
	"subs": true, "sub": true, "subtitulos": true, "castellano": true,
	"hdrip": true, "bdrip": true, "brrip": true, "dvdrip": true, "webrip": true,
	"web": true, "dl": true, "xvid": true, "divx": true, "x264": true, "x265": true,
	"h264": true, "h265": true, "hevc": true, "aac": true, "ac3": true, "mp3": true,
	"mkv": true, "avi": true, "mp4": true, "mpeg": true, "torrent": true,
	"1080p": true, "720p": true, "480p": true, "2160p": true, "4k": true,
	"complete": true, "temporada": true, "season": true, "capitulo": true,
	"episode": true, "bluray": true, "remux": true, "proper": true, "repack": true,
}

func alternativeQuery(name string) string {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	tokens := significantTokens(base)
	if len(tokens) > 4 {
		tokens = tokens[:4]
	}
	return strings.Join(tokens, " ")
}

func significantTokens(name string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, 8)
	for _, token := range strings.Fields(normalizeQueryText(name)) {
		if len(token) < 3 || alternativeStopWords[token] || seen[token] {
			continue
		}
		seen[token] = true
		out = append(out, token)
	}
	return out
}

func alternativeMatches(original []string, candidate string) (int, bool) {
	tokens := significantTokens(candidate)
	if len(tokens) == 0 {
		return 0, false
	}
	have := make(map[string]bool, len(tokens))
	for _, token := range tokens {
		have[token] = true
	}
	shared := 0
	for _, token := range original {
		if have[token] {
			shared++
		}
	}
	if len(original) <= 1 {
		return shared, shared == 1
	}
	return shared, shared >= 2 && shared*2 >= len(original)
}

func (e *Engine) findAlternativeCopies(ctx context.Context, h hash.Hash, name string) []SearchResult {
	query := alternativeQuery(name)
	if query == "" {
		return []SearchResult{}
	}
	id, err := e.searchNetworkSession(query, "kad", true)
	if err != nil {
		return []SearchResult{}
	}
	deadline := time.Now().Add(alternativeSearchWait)
	for {
		if time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			break
		case <-time.After(250 * time.Millisecond):
		}
		if ctx.Err() != nil {
			break
		}
	}
	results := e.ResultsFor(id)
	e.dropSearchSession(id)

	original := significantTokens(name)
	type scored struct {
		result SearchResult
		shared int
	}
	matches := make([]scored, 0, len(results))
	seen := map[string]bool{}
	for _, r := range results {
		if r.Hash == "" || r.Name == "" || r.Hash == h.String() || seen[r.Hash] {
			continue
		}
		shared, ok := alternativeMatches(original, r.Name)
		if !ok {
			continue
		}
		seen[r.Hash] = true
		matches = append(matches, scored{result: r, shared: shared})
	}
	sort.Slice(matches, func(i, j int) bool {
		a, b := matches[i], matches[j]
		if a.result.Sources != b.result.Sources {
			return a.result.Sources > b.result.Sources
		}
		if a.shared != b.shared {
			return a.shared > b.shared
		}
		return a.result.Size > b.result.Size
	})
	if len(matches) > 12 {
		matches = matches[:12]
	}
	out := make([]SearchResult, 0, len(matches))
	for _, m := range matches {
		out = append(out, m.result)
	}
	return out
}
