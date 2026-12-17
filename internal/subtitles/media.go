package subtitles

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	seasonEpisodeRe = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])(?:s|season[\s._-]*)(\d{1,2})[\s._\-]*(?:e|ep|episode[\s._-]*)(\d{1,3})(?:[\s._\-\]\)]|$)`)
	altEpisodeRe    = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])(\d{1,2})x(\d{1,3})(?:[\s._\-\]\)]|$)`)
	yearRe          = regexp.MustCompile(`(?:^|[\s._\-\[\(])((?:19|20)\d{2})(?:[\s._\-\]\)]|$)`)
	leadingTagRe    = regexp.MustCompile(`(?i)^\s*\[[^\]]*(?:kad|torrent|emule|www\.|com)[^\]]*\]\s*`)
)

var videoExtensions = map[string]bool{
	".mkv": true, ".mp4": true, ".m4v": true, ".avi": true, ".mov": true,
	".webm": true, ".ts": true, ".m2ts": true, ".mpg": true, ".mpeg": true,
	".wmv": true, ".flv": true,
}

var subtitleExtensions = map[string]bool{
	".srt": true, ".ass": true, ".ssa": true, ".vtt": true, ".sub": true,
}

var qualityTags = map[string]bool{
	"1080p": true, "720p": true, "480p": true, "2160p": true, "4k": true,
	"bluray": true, "blu-ray": true, "brrip": true, "bdrip": true, "webrip": true,
	"web": true, "web-dl": true, "webdl": true, "hdrip": true, "dvdrip": true,
	"xvid": true, "divx": true, "x264": true, "x265": true, "h264": true, "h265": true,
	"hevc": true, "aac": true, "ac3": true, "dts": true, "mp3": true, "proper": true,
	"repack": true, "extended": true, "remux": true, "hdr": true, "10bit": true,
	"multi": true, "dual": true, "spanish": true, "espanol": true, "english": true,
	"castellano": true, "latino": true, "subs": true, "sub": true, "complete": true,
	"season": true, "temporada": true,
}

func isVideoFile(name string) bool {
	return videoExtensions[strings.ToLower(filepath.Ext(name))]
}

func isSubtitleFile(name string) bool {
	return subtitleExtensions[strings.ToLower(filepath.Ext(name))]
}

// ParseMediaName extracts a probable title, year and season/episode from a
// release-style filename.
func ParseMediaName(filename string) MediaInfo {
	base := strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename))
	base = strings.TrimSpace(leadingTagRe.ReplaceAllString(base, ""))
	info := MediaInfo{Release: base}

	seasonLoc := seasonEpisodeRe.FindStringSubmatchIndex(base)
	var season, episode int
	var cut int
	if seasonLoc != nil {
		season, _ = strconv.Atoi(base[seasonLoc[2]:seasonLoc[3]])
		episode, _ = strconv.Atoi(base[seasonLoc[4]:seasonLoc[5]])
		cut = seasonLoc[0]
	} else if alt := altEpisodeRe.FindStringSubmatchIndex(base); alt != nil {
		season, _ = strconv.Atoi(base[alt[2]:alt[3]])
		episode, _ = strconv.Atoi(base[alt[4]:alt[5]])
		cut = alt[0]
	}

	if yearLoc := yearRe.FindStringSubmatchIndex(base); yearLoc != nil {
		if y, err := strconv.Atoi(base[yearLoc[2]:yearLoc[3]]); err == nil {
			info.Year = y
		}
		if seasonLoc == nil && altEpisodeRe.FindStringSubmatchIndex(base) == nil {
			cut = yearLoc[0]
		} else if yearLoc[0] < cut {
			// Show (2020) S01E02: keep the year out of the title query.
			cut = yearLoc[0]
		}
	}
	if season > 0 && episode > 0 {
		info.Season = season
		info.Episode = episode
	}

	titlePart := base
	if cut > 0 {
		titlePart = base[:cut]
	}
	titlePart = strings.TrimSpace(leadingTagRe.ReplaceAllString(titlePart, ""))
	tokens := splitNameTokens(titlePart)
	kept := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		lower := strings.ToLower(tok)
		if qualityTags[lower] {
			break
		}
		kept = append(kept, tok)
		if len(kept) >= 12 {
			break
		}
	}
	title := strings.TrimSpace(strings.Join(kept, " "))
	title = strings.Trim(title, " -._()[]")
	if title == "" {
		title = strings.TrimSpace(strings.NewReplacer(".", " ", "_", " ").Replace(base))
	}
	info.Title = title
	return info
}

func splitNameTokens(s string) []string {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		switch r {
		case '.', '_', '-', '(', ')', '[', ']', '{', '}', '+', '|':
			return true
		}
		return false
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

func tokenizeForScore(s string) map[string]bool {
	out := map[string]bool{}
	for _, tok := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		switch r {
		case '.', '_', '-', ' ', '(', ')', '[', ']', '{', '}', '+', '|', ',', ';', ':':
			return true
		}
		return false
	}) {
		if len(tok) > 1 && !qualityTags[tok] {
			out[tok] = true
		}
	}
	return out
}
