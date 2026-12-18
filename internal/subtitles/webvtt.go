package subtitles

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	srtTimestampCommaRe = regexp.MustCompile(`(\d{1,2}:\d{2}:\d{2}),(\d{3})`)
	assOverrideRe       = regexp.MustCompile(`\{[^}]*\}`)
	assTimestampRe      = regexp.MustCompile(`^\s*(\d{1,2}):(\d{2}):(\d{2})[.:](\d{2,3})\s*$`)
)

// SubtitleVTT reads a subtitle inside the downloads root and returns WebVTT
// usable by the browser <track> element.
func (s *Service) SubtitleVTT(rel string) ([]byte, error) {
	abs, _, info, err := s.resolveFile(rel)
	if err != nil {
		return nil, err
	}
	if info.IsDir() || !isSubtitleFile(abs) {
		return nil, ErrNotSubtitle
	}
	if info.Size() > maxSubtitleSize {
		return nil, ErrNotSubtitle
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, err
	}
	data = normalizeSubtitleEncoding(data)
	switch strings.ToLower(filepath.Ext(abs)) {
	case ".vtt":
		return ensureWebVTT(data), nil
	case ".srt":
		return srtToVTT(data), nil
	case ".ass", ".ssa":
		return assToVTT(data), nil
	default:
		return nil, ErrNotSubtitle
	}
}

func ensureWebVTT(data []byte) []byte {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.TrimPrefix(text, "\ufeff")
	if !strings.HasPrefix(strings.TrimSpace(text), "WEBVTT") {
		text = "WEBVTT\n\n" + strings.TrimLeft(text, "\n")
	}
	return []byte(text)
}

func srtToVTT(data []byte) []byte {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.TrimPrefix(text, "\ufeff")
	text = strings.TrimLeft(text, "\n")
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines)+2)
	out = append(out, "WEBVTT", "")
	for _, line := range lines {
		if strings.Contains(line, "-->") {
			line = srtTimestampCommaRe.ReplaceAllString(line, "$1.$2")
		}
		out = append(out, line)
	}
	return []byte(strings.Join(out, "\n") + "\n")
}

func assToVTT(data []byte) []byte {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.TrimPrefix(text, "\ufeff")
	var cues []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(strings.ToLower(line), "dialogue:") {
			continue
		}
		rest := strings.TrimSpace(line[len("dialogue:"):])
		parts := strings.SplitN(rest, ",", 10)
		if len(parts) < 10 {
			continue
		}
		start, okStart := assTimeToVTT(parts[1])
		end, okEnd := assTimeToVTT(parts[2])
		if !okStart || !okEnd {
			continue
		}
		text := parts[9]
		text = assOverrideRe.ReplaceAllString(text, "")
		text = strings.ReplaceAll(text, `\N`, "\n")
		text = strings.ReplaceAll(text, `\n`, "\n")
		text = strings.ReplaceAll(text, `\h`, " ")
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		cues = append(cues, start+" --> "+end+"\n"+text)
	}
	if len(cues) == 0 {
		return []byte("WEBVTT\n\n")
	}
	return []byte("WEBVTT\n\n" + strings.Join(cues, "\n\n") + "\n")
}

func assTimeToVTT(value string) (string, bool) {
	m := assTimestampRe.FindStringSubmatch(value)
	if m == nil {
		return "", false
	}
	h, _ := strconv.Atoi(m[1])
	mi, _ := strconv.Atoi(m[2])
	sec, _ := strconv.Atoi(m[3])
	ms := m[4]
	if len(ms) == 2 {
		ms += "0"
	}
	return pad2(h) + ":" + pad2(mi) + ":" + pad2(sec) + "." + ms, true
}

func pad2(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}
