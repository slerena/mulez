// Package subtitles discovers and downloads subtitles for downloaded videos.
package subtitles

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Versioned errors returned by the service.
var (
	ErrNoAPIKey      = errors.New("OpenSubtitles API key is not configured; add it in Settings")
	ErrVideoNotFound = errors.New("video not found")
	ErrNotVideo      = errors.New("file is not a supported video")
	ErrOutsideRoot   = errors.New("path is outside the downloads folder")
	ErrNoProvider    = errors.New("subtitle provider is not available")
	ErrFileNotFound  = errors.New("file not found")
	ErrNotSubtitle   = errors.New("file is not a supported subtitle")
)

// ProviderError is an HTTP/API error from a subtitle provider.
type ProviderError struct {
	Provider string
	Status   int
	Message  string
}

func (e *ProviderError) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("%s: %s (HTTP %d)", e.Provider, e.Message, e.Status)
	}
	return e.Provider + ": " + e.Message
}

// ConflictError is returned when the target subtitle already exists.
type ConflictError struct {
	Path string
}

func (e *ConflictError) Error() string {
	return "subtitle already exists: " + e.Path
}

// MediaInfo is the title data extracted from a video file name.
type MediaInfo struct {
	Title   string `json:"title,omitempty"`
	Year    int    `json:"year,omitempty"`
	Season  int    `json:"season,omitempty"`
	Episode int    `json:"episode,omitempty"`
	Release string `json:"release,omitempty"`
}

// SubtitleFile is an existing subtitle next to a video.
type SubtitleFile struct {
	Path     string `json:"path"`
	Language string `json:"language"`
	Format   string `json:"format"`
	Forced   bool   `json:"forced,omitempty"`
}

// Video is one video found in the downloads library.
type Video struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified,omitempty"`
	MediaInfo
	Subtitles []SubtitleFile `json:"subtitles"`
	Existing  []string       `json:"existing_languages"`
	Missing   []string       `json:"missing_languages"`
}

// Library is the subtitle dashboard.
type Library struct {
	Videos           []Video  `json:"videos"`
	Total            int      `json:"total"`
	Missing          int      `json:"missing"`
	Languages        []string `json:"languages"`
	APIKeyConfigured bool     `json:"api_key_configured"`
	Auto             bool     `json:"auto"`
}

// Candidate is one subtitle offered by a provider.
type Candidate struct {
	Provider        string `json:"provider"`
	FileID          int64  `json:"file_id"`
	Language        string `json:"language"`
	Release         string `json:"release,omitempty"`
	MovieName       string `json:"movie_name,omitempty"`
	FileName        string `json:"file_name,omitempty"`
	Downloads       int    `json:"downloads"`
	HearingImpaired bool   `json:"hearing_impaired,omitempty"`
	HashMatch       bool   `json:"hash_match,omitempty"`
	AITranslated    bool   `json:"ai_translated,omitempty"`
	Score           int    `json:"score"`
}

// SearchResult is a search response for one video.
type SearchResult struct {
	Video      Video       `json:"video"`
	Languages  []string    `json:"languages"`
	Hash       string      `json:"hash,omitempty"`
	Candidates []Candidate `json:"candidates"`
}

// SavedSubtitle is a subtitle written next to its video.
type SavedSubtitle struct {
	Video    string `json:"video"`
	Path     string `json:"path"`
	Language string `json:"language"`
	Format   string `json:"format"`
	Bytes    int    `json:"bytes"`
	Provider string `json:"provider"`
}

// PlaybackSubtitleResult is returned when preparing subtitles for the player.
type PlaybackSubtitleResult struct {
	Video      Video           `json:"video"`
	Downloaded []SavedSubtitle `json:"downloaded"`
	Error      string          `json:"error,omitempty"`
}

// Query is the metadata sent to a subtitle provider.
type Query struct {
	Title     string
	Year      int
	Season    int
	Episode   int
	Hash      string
	Size      int64
	Languages []string
	Filename  string
}

// ProviderDownload is the raw subtitle returned by a provider.
type ProviderDownload struct {
	Data     []byte
	FileName string
}

// Provider is implemented by subtitle services.
type Provider interface {
	Name() string
	Search(ctx context.Context, q Query) ([]Candidate, error)
	Download(ctx context.Context, fileID int64) (ProviderDownload, error)
}

var languageRe = regexp.MustCompile(`^[a-z]{2,3}(-[a-z0-9]{2,4})?$`)

var languageAliases = map[string]string{
	"spa": "es", "esp": "es", "es": "es",
	"eng": "en", "en": "en",
	"fra": "fr", "fre": "fr", "fr": "fr",
	"deu": "de", "ger": "de", "de": "de",
	"ita": "it", "it": "it",
	"por": "pt", "pt": "pt",
	"rus": "ru", "ru": "ru",
	"jpn": "ja", "ja": "ja",
	"zho": "zh", "chi": "zh", "zh": "zh",
	"ara": "ar", "ar": "ar",
	"nld": "nl", "dut": "nl", "nl": "nl",
	"pol": "pl", "pl": "pl",
	"swe": "sv", "sv": "sv",
	"nor": "no", "no": "no",
	"dan": "da", "da": "da",
	"fin": "fi", "fi": "fi",
	"ces": "cs", "cze": "cs", "cs": "cs",
	"ell": "el", "gre": "el", "el": "el",
	"heb": "he", "he": "he",
	"hun": "hu", "hu": "hu",
	"ron": "ro", "rum": "ro", "ro": "ro",
	"tur": "tr", "tr": "tr",
	"ukr": "uk", "uk": "uk",
	"cat": "ca", "ca": "ca",
	"glg": "gl", "gl": "gl",
	"eus": "eu", "eu": "eu",
	"bul": "bg", "bg": "bg",
	"hrv": "hr", "srp": "sr", "slk": "sk", "slv": "sl",
	"lit": "lt", "lav": "lv", "est": "et",
	"fas": "fa", "hin": "hi", "ben": "bn", "vie": "vi",
	"tha": "th", "ind": "id", "msa": "ms", "kor": "ko",
	"lat": "es-419",
}

// NormalizeLanguage returns a lower-case ISO code, mapping common 3-letter
// legacy codes (spa, eng, ...) to the 2-letter code OpenSubtitles uses.
func NormalizeLanguage(code string) (string, bool) {
	code = strings.ToLower(strings.TrimSpace(code))
	code = strings.ReplaceAll(code, "_", "-")
	if mapped, ok := languageAliases[code]; ok {
		code = mapped
	}
	if !languageRe.MatchString(code) {
		return "", false
	}
	return code, true
}

// NormalizeLanguages normalizes and de-duplicates a language list.
func NormalizeLanguages(input []string) ([]string, error) {
	out := make([]string, 0, len(input))
	seen := map[string]bool{}
	for _, raw := range input {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		code, ok := NormalizeLanguage(raw)
		if !ok {
			return nil, fmt.Errorf("invalid subtitle language %q", raw)
		}
		if seen[code] {
			continue
		}
		seen[code] = true
		out = append(out, code)
	}
	if len(out) == 0 {
		return nil, errors.New("at least one subtitle language is required")
	}
	return out, nil
}

func languageMatches(candidate, requested string) bool {
	c := strings.ToLower(strings.TrimSpace(candidate))
	r := strings.ToLower(strings.TrimSpace(requested))
	if c == r {
		return true
	}
	if mapped, ok := languageAliases[c]; ok && mapped == r {
		return true
	}
	if mapped, ok := languageAliases[r]; ok && mapped == c {
		return true
	}
	return strings.HasPrefix(c, r+"-") || strings.HasPrefix(r, c+"-")
}
