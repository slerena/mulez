package engine

import "strings"

// queryMatcher implements the multi-keyword filter applied to every search
// result before it reaches the UI.
//
//	foo bar        both words must appear in the file name
//	"foo bar"      exact phrase
//	foo -bar       foo must appear, bar must not
//
// Matching ignores case, accents and the usual name separators (dot, dash,
// underscore), so "the.show" matches "The Show S01E01".
type queryMatcher struct {
	include []string
	exclude []string
	// all disables filtering for queries that are not free text, such as an
	// ed2k link or a bare file hash.
	all bool
}

func newQueryMatcher(query string) *queryMatcher {
	q := &queryMatcher{}
	query = strings.TrimSpace(query)
	if query == "" {
		q.all = true
		return q
	}
	lower := strings.ToLower(query)
	if strings.Contains(lower, "ed2k://") || looksLikeHash(query) {
		q.all = true
		return q
	}
	seenInclude := map[string]bool{}
	seenExclude := map[string]bool{}
	for _, token := range splitQueryTokens(query) {
		negative := false
		if strings.HasPrefix(token, "-") && len(token) > 1 {
			negative = true
			token = token[1:]
		} else if strings.HasPrefix(token, "+") && len(token) > 1 {
			token = token[1:]
		}
		token = strings.Trim(strings.TrimSpace(token), `"`)
		token = normalizeQueryText(token)
		if token == "" {
			continue
		}
		if negative {
			if !seenExclude[token] {
				seenExclude[token] = true
				q.exclude = append(q.exclude, token)
			}
			continue
		}
		if !seenInclude[token] {
			seenInclude[token] = true
			q.include = append(q.include, token)
		}
	}
	return q
}

// matches reports whether a file name satisfies every keyword in the query.
func (q *queryMatcher) matches(name string) bool {
	if q == nil || q.all {
		return true
	}
	normalized := normalizeQueryText(name)
	for _, word := range q.include {
		if !strings.Contains(normalized, word) {
			return false
		}
	}
	for _, word := range q.exclude {
		if strings.Contains(normalized, word) {
			return false
		}
	}
	return true
}

// filterResults keeps the results accepted by the matcher. It never reuses the
// input slice, because callers may still hold it.
func (q *queryMatcher) filterResults(results []SearchResult) []SearchResult {
	if q == nil || q.all || len(results) == 0 {
		return results
	}
	out := make([]SearchResult, 0, len(results))
	for _, r := range results {
		if q.matches(r.Name) {
			out = append(out, r)
		}
	}
	return out
}

// splitQueryTokens splits on whitespace but keeps double-quoted phrases as a
// single token, quotes included in the returned token.
func splitQueryTokens(query string) []string {
	var tokens []string
	var current strings.Builder
	quoted := false
	for _, r := range query {
		switch {
		case r == '"':
			quoted = !quoted
			current.WriteRune(r)
		case !quoted && (r == ' ' || r == '\t' || r == '\n' || r == '\r'):
			if current.Len() > 0 {
				tokens = append(tokens, current.String())
				current.Reset()
			}
		default:
			current.WriteRune(r)
		}
	}
	if current.Len() > 0 {
		tokens = append(tokens, current.String())
	}
	return tokens
}

var accentFolder = strings.NewReplacer(
	"á", "a", "à", "a", "ä", "a", "â", "a", "ã", "a", "å", "a",
	"é", "e", "è", "e", "ë", "e", "ê", "e",
	"í", "i", "ì", "i", "ï", "i", "î", "i",
	"ó", "o", "ò", "o", "ö", "o", "ô", "o", "õ", "o", "ø", "o",
	"ú", "u", "ù", "u", "ü", "u", "û", "u",
	"ñ", "n", "ç", "c",
)

// normalizeQueryText lowercases, folds accents and turns name separators into
// spaces so that "The.Show.S01" and "the show s01" compare equal.
func normalizeQueryText(value string) string {
	value = accentFolder.Replace(strings.ToLower(value))
	value = strings.Map(func(r rune) rune {
		switch r {
		case '.', '_', '-', '+', '/', '\\', '|', ':', ';', ',', '(', ')', '[', ']', '{', '}', '\'', '`', '"', '!', '?', '*', '&':
			return ' '
		}
		return r
	}, value)
	return strings.Join(strings.Fields(value), " ")
}

// looksLikeHash reports whether the query is a bare eD2k/BitTorrent hash
// instead of free text.
func looksLikeHash(query string) bool {
	query = strings.TrimSpace(query)
	if len(query) != 32 && len(query) != 40 {
		return false
	}
	for _, r := range query {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') {
			return false
		}
	}
	return true
}
