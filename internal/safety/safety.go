// Package safety implements lightweight, evidence-based trust checks for files
// before and during download. It never blocks a transfer: it produces a report
// with a score, a verdict and the reasons behind it.
package safety

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Verdicts exposed to the web UI.
const (
	VerdictUnknown = "unknown"
	VerdictGenuine = "genuine"
	VerdictCaution = "caution"
	VerdictSuspect = "suspect"
	VerdictFake    = "fake"
)

// Reason is one piece of evidence contributing to the verdict. Points can be
// positive (risk) or negative (something in favour of the file).
type Reason struct {
	Text   string `json:"text"`
	Points int    `json:"points"`
	Source string `json:"source,omitempty"`
}

// Comment is a user comment/rating received from the eD2k network.
type Comment struct {
	Rating int    `json:"rating"`
	Label  string `json:"label,omitempty"`
	Text   string `json:"text,omitempty"`
}

// Check records the outcome of one external registry lookup.
type Check struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

// Report is the public trust report attached to downloads and search results.
type Report struct {
	Verdict   string    `json:"verdict"`
	Score     int       `json:"score"`
	Reasons   []Reason  `json:"reasons,omitempty"`
	Names     []string  `json:"names,omitempty"`
	Rating    int       `json:"rating,omitempty"`
	Comments  []Comment `json:"comments,omitempty"`
	Checks    []Check   `json:"checks,omitempty"`
	CheckedAt time.Time `json:"checked_at"`
}

// TorrentFile is one file inside torrent metadata.
type TorrentFile struct {
	Path string
	Size int64
}

// ED2KObservations is the evidence collected while downloading an eD2k file.
type ED2KObservations struct {
	Name     string
	Size     uint64
	Names    []string
	Ratings  map[int]int
	Comments []Comment
	Header   []byte
}

const (
	dangerExeScore     = 70
	doubleExtScore     = 85
	rloScore           = 60
	fakeRatingScore    = 80
	nameMismatchScore  = 50
	extMismatchScore   = 55
	headerExeScore     = 90
	headerMismatch     = 45
	headerUnknownScore = 30
)

var (
	doubleExtRe = regexp.MustCompile(`(?i)\.(mp4|mkv|avi|mov|wmv|flv|mpg|mpeg|webm|mp3|flac|wav|ogg|jpg|jpeg|png|gif|pdf|zip|rar|7z|iso|doc|docx|xls|xlsx)\.(exe|scr|bat|cmd|com|pif|vbs|vbe|js|jse|ps1|lnk|msi|hta|jar)$`)
	mediaTagRe  = regexp.MustCompile(`(?i)(1080p|720p|2160p|4k|bluray|bdrip|brrip|remux|webrip|hdtv|dvdrip|x264|x265|hevc|s\d{2}e\d{2}|temporada|season|pel[ií]cula|pelicula|movie|film|documental)`)
	highQualRe  = regexp.MustCompile(`(?i)(2160p|4k|1080p|bluray|bdrip|brrip|remux)`)
	midQualRe   = regexp.MustCompile(`(?i)(720p|hdtv|dvdrip|webrip|x264|x265|hevc)`)
	passwordRe  = regexp.MustCompile(`(?i)(password|contrase[nñ]a|clave).*\.(txt|url|html?)$`)
	crackRe     = regexp.MustCompile(`(?i)(crack|keygen|activador|activator|patch\s*fix|serial\s*key)`)
	heroRe      = regexp.MustCompile(`tsr-hero\s+tsr-(high|medium|low|none)`)
	levelRe     = regexp.MustCompile(`(?s)<p class="tsr-level">(.*?)</p>`)
	summaryRe   = regexp.MustCompile(`(?s)<p class="tsr-sum">(.*?)</p>`)
	tagsRe      = regexp.MustCompile(`(?s)<[^>]+>`)
	warnWords   = []string{"fake", "falso", "falsa", "porno", "porn", "no corresponde", "no es lo que dice", "virus", "malware", "corrupt", "contraseña", "password", "relleno", "spam"}
	videoExts   = map[string]bool{".avi": true, ".mp4": true, ".mkv": true, ".mov": true, ".wmv": true, ".flv": true, ".mpg": true, ".mpeg": true, ".webm": true, ".m4v": true, ".ts": true, ".vob": true, ".ogv": true, ".3gp": true, ".rmvb": true}
	audioExts   = map[string]bool{".mp3": true, ".flac": true, ".wav": true, ".ogg": true, ".m4a": true, ".aac": true, ".wma": true, ".opus": true}
	archiveExts = map[string]bool{".rar": true, ".zip": true, ".7z": true, ".tar": true, ".gz": true, ".iso": true}
	docExts     = map[string]bool{".pdf": true, ".epub": true, ".doc": true, ".docx": true, ".xls": true, ".xlsx": true}
	imageExts   = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".bmp": true, ".webp": true}
	dangerExts  = map[string]bool{".exe": true, ".scr": true, ".bat": true, ".cmd": true, ".com": true, ".pif": true, ".vbs": true, ".vbe": true, ".js": true, ".jse": true, ".ps1": true, ".lnk": true, ".msi": true, ".hta": true}
	mediaExts   = mergeSets(videoExts, audioExts)
	titleStop   = map[string]bool{"the": true, "and": true, "a": true, "an": true, "of": true, "de": true, "la": true, "el": true, "los": true, "las": true, "y": true, "un": true, "una": true, "for": true, "in": true, "to": true, "del": true, "con": true, "por": true, "para": true, "spanish": true, "english": true, "espanol": true, "español": true, "latino": true, "castellano": true, "subs": true, "sub": true, "subtitulos": true, "hdrip": true, "bdrip": true, "brrip": true, "dvdrip": true, "webrip": true, "web": true, "dl": true, "xvid": true, "divx": true, "x264": true, "x265": true, "h264": true, "h265": true, "hevc": true, "aac": true, "ac3": true, "mp3": true, "mkv": true, "avi": true, "mp4": true, "mpeg": true, "torrent": true, "1080p": true, "720p": true, "480p": true, "2160p": true, "4k": true, "complete": true, "temporada": true, "season": true, "capitulo": true, "episode": true, "bluray": true, "remux": true, "proper": true, "repack": true, "extended": true, "unrated": true, "dual": true}
)

func mergeSets(a, b map[string]bool) map[string]bool {
	out := make(map[string]bool, len(a)+len(b))
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

func newReport() *Report {
	return &Report{Verdict: VerdictUnknown}
}

func addReason(r *Report, source string, points int, text string) {
	if r == nil || strings.TrimSpace(text) == "" {
		return
	}
	r.Reasons = append(r.Reasons, Reason{Text: text, Points: points, Source: source})
}

func finalize(r *Report) *Report {
	if r == nil {
		return nil
	}
	seen := make(map[string]bool, len(r.Reasons))
	reasons := make([]Reason, 0, len(r.Reasons))
	score := 0
	positive := false
	for _, reason := range r.Reasons {
		key := reason.Source + "|" + reason.Text
		if seen[key] {
			continue
		}
		seen[key] = true
		reasons = append(reasons, reason)
		score += reason.Points
		if reason.Points < 0 {
			positive = true
		}
	}
	if score < 0 {
		score = 0
	}
	if score > 100 {
		score = 100
	}
	r.Reasons = reasons
	r.Score = score
	switch {
	case score >= 75:
		r.Verdict = VerdictFake
	case score >= 50:
		r.Verdict = VerdictSuspect
	case score >= 25:
		r.Verdict = VerdictCaution
	case positive:
		r.Verdict = VerdictGenuine
	default:
		r.Verdict = VerdictUnknown
	}
	r.CheckedAt = time.Now().UTC()
	return r
}

func extOf(name string) string {
	return strings.ToLower(path.Ext(strings.ReplaceAll(name, "\\", "/")))
}

func hasBadUnicode(name string) bool {
	return strings.ContainsAny(name, "\u202a\u202b\u202c\u202d\u202e\u200e\u200f\u200b\u200c\u200d\u2066\u2067\u2068\u2069")
}

func addNameReasons(r *Report, source, name string, size int64) {
	if strings.TrimSpace(name) == "" {
		return
	}
	ext := extOf(name)
	if doubleExtRe.MatchString(name) {
		addReason(r, source, doubleExtScore, fmt.Sprintf("Doble extensión sospechosa en el nombre: %s", name))
	}
	if hasBadUnicode(name) {
		addReason(r, source, rloScore, "El nombre contiene caracteres invisibles o de dirección invertida")
	}
	if dangerExts[ext] && mediaTagRe.MatchString(name) {
		addReason(r, source, 55, fmt.Sprintf("Es un ejecutable (%s) pero se anuncia con nombre de vídeo", ext))
	}
	if passwordRe.MatchString(name) {
		addReason(r, source, 25, fmt.Sprintf("Incluye un fichero de contraseña/instrucciones: %s", path.Base(name)))
	}
	if size > 0 {
		isMediaName := looksLikeMediaName(name, ext)
		if isMediaName {
			if size < 1<<20 {
				addReason(r, source, 25, fmt.Sprintf("Tamaño demasiado pequeño (%d KB) para un fichero de medios", size/1024))
			} else if highQualRe.MatchString(name) && size < 60<<20 {
				addReason(r, source, 35, fmt.Sprintf("Anuncia alta calidad pero solo ocupa %s", humanBytes(size)))
			} else if midQualRe.MatchString(name) && size < 15<<20 {
				addReason(r, source, 25, fmt.Sprintf("Anuncia calidad de vídeo pero solo ocupa %s", humanBytes(size)))
			}
		}
	}
}

func looksLikeMediaName(name, ext string) bool {
	if mediaExts[ext] {
		return true
	}
	if dangerExts[ext] || archiveExts[ext] || docExts[ext] || imageExts[ext] {
		return false
	}
	switch ext {
	case ".srt", ".sub", ".idx", ".sup", ".nfo", ".txt", ".url", ".html", ".htm", ".sfv", ".md5":
		return false
	}
	return mediaTagRe.MatchString(name)
}

func humanBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	f := float64(n)
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f %s", f, units[i])
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}

// AnalyzeName runs the generic name/size heuristics on a search result or a
// file before any metadata is available.
func AnalyzeName(name string, size int64) *Report {
	r := newReport()
	addNameReasons(r, "local", name, size)
	return finalize(r)
}

// AnalyzeTorrent runs local heuristics over torrent metadata (file list).
func AnalyzeTorrent(name string, files []TorrentFile) *Report {
	r := newReport()
	var total int64
	mediaCount, exeCount, textOnly := 0, 0, 0
	exampleExe := ""
	crackFound := false
	for _, f := range files {
		if f.Size > 0 {
			total += f.Size
		}
		p := f.Path
		if p == "" {
			p = name
		}
		base := path.Base(strings.ReplaceAll(p, "\\", "/"))
		ext := extOf(base)
		if dangerExts[ext] {
			exeCount++
			if exampleExe == "" {
				exampleExe = base
			}
		}
		if mediaExts[ext] {
			mediaCount++
		}
		if ext == ".txt" || ext == ".url" || ext == ".html" || ext == ".htm" {
			textOnly++
		} else {
			textOnly = -1
		}
		if crackRe.MatchString(base) {
			crackFound = true
		}
		if doubleExtRe.MatchString(base) {
			addReason(r, "local", doubleExtScore, fmt.Sprintf("Doble extensión sospechosa en el nombre: %s", base))
		}
		if hasBadUnicode(base) {
			addReason(r, "local", rloScore, "Un nombre del torrent contiene caracteres invisibles o de dirección invertida")
		}
		if passwordRe.MatchString(base) {
			addReason(r, "local", 25, fmt.Sprintf("Incluye un fichero de contraseña/instrucciones: %s", base))
		}
		if f.Size > 0 && looksLikeMediaName(base, ext) {
			if f.Size < 1<<20 && mediaExts[ext] {
				addReason(r, "local", 25, fmt.Sprintf("%s ocupa solo %d KB", base, f.Size/1024))
			} else if highQualRe.MatchString(base) && f.Size < 60<<20 {
				addReason(r, "local", 35, fmt.Sprintf("%s anuncia alta calidad pero solo ocupa %s", base, humanBytes(f.Size)))
			} else if midQualRe.MatchString(base) && f.Size < 15<<20 {
				addReason(r, "local", 25, fmt.Sprintf("%s anuncia calidad de vídeo pero solo ocupa %s", base, humanBytes(f.Size)))
			}
		}
	}
	addNameReasons(r, "local", name, total)
	if exeCount > 0 && mediaCount > 0 {
		addReason(r, "local", dangerExeScore, fmt.Sprintf("Contiene %d ejecutable(s) dentro de un torrent de medios (ej. %s)", exeCount, exampleExe))
	} else if exeCount > 0 {
		addReason(r, "local", 25, fmt.Sprintf("Contiene ejecutables que no se pueden verificar (ej. %s)", exampleExe))
	}
	if crackFound && exeCount > 0 {
		addReason(r, "local", 25, "Incluye cracks/keygens junto a ejecutables (riesgo de malware)")
	}
	if len(files) > 0 && textOnly > 0 && mediaTagRe.MatchString(name) {
		addReason(r, "local", 40, "El torrent solo contiene textos/enlaces aunque se anuncia como vídeo")
	}
	return finalize(r)
}

// AnalyzeED2K builds the report from everything observed for an eD2k download.
func AnalyzeED2K(obs ED2KObservations) *Report {
	r := newReport()
	size := uint64ToInt64(obs.Size)
	addNameReasons(r, "local", obs.Name, size)

	// Distinct filenames announced by sources for the same hash.
	unique := make([]string, 0, 8)
	seen := map[string]bool{}
	addName := func(n string) {
		n = strings.TrimSpace(n)
		if n == "" {
			return
		}
		key := strings.ToLower(n)
		if seen[key] {
			return
		}
		seen[key] = true
		if len(unique) < 12 {
			unique = append(unique, n)
		}
	}
	addName(obs.Name)
	for _, n := range obs.Names {
		addName(n)
	}
	r.Names = append([]string(nil), unique...)

	extMismatchAdded, nameMismatchAdded := false, false
	similarPairs := 0
	for i := 0; i < len(unique); i++ {
		for j := i + 1; j < len(unique); j++ {
			a, b := unique[i], unique[j]
			ea, eb := extClass(a), extClass(b)
			if ea != "" && eb != "" && ea != eb && (ea == "media" || eb == "media" || ea == "ejecutable" || eb == "ejecutable") {
				if !extMismatchAdded {
					addReason(r, "ed2k", extMismatchScore, fmt.Sprintf("El mismo hash aparece con tipos distintos: %s y %s", a, b))
					extMismatchAdded = true
				}
				continue
			}
			ta, tb := titleTokens(a), titleTokens(b)
			if len(ta) >= 2 && len(tb) >= 2 && len(ta)+len(tb) > 0 {
				sim := jaccard(ta, tb)
				if sim < 0.4 {
					if !nameMismatchAdded {
						addReason(r, "ed2k", nameMismatchScore, fmt.Sprintf("El mismo hash aparece con nombres muy distintos: %s / %s", a, b))
						nameMismatchAdded = true
					}
				} else if sim >= 0.75 {
					similarPairs++
				}
			}
		}
	}
	if similarPairs > 0 && !extMismatchAdded && !nameMismatchAdded {
		addReason(r, "ed2k", -5, fmt.Sprintf("%d fuentes coinciden en el nombre del fichero", similarPairs+1))
	}

	// eMule ratings: 1 = Fake, 2 = Poor, 3 = Fair, 4 = Good, 5 = Excellent.
	if len(obs.Ratings) > 0 {
		sum, count, worst := 0, 0, 0
		for rating, n := range obs.Ratings {
			if rating <= 0 || n <= 0 {
				continue
			}
			sum += rating * n
			count += n
			if worst == 0 || rating < worst {
				worst = rating
			}
		}
		if count > 0 {
			r.Rating = int(float64(sum)/float64(count) + 0.5)
			if n := obs.Ratings[1]; n > 0 {
				addReason(r, "comments", fakeRatingScore, fmt.Sprintf("Usuarios de eMule califican el fichero como Fake (%d voto(s))", n))
			} else if n := obs.Ratings[2]; n > 0 {
				addReason(r, "comments", 20, fmt.Sprintf("Usuarios de eMule le dan una valoración Poor (%d voto(s))", n))
			}
			if n := obs.Ratings[5]; n > 0 {
				addReason(r, "comments", -20, fmt.Sprintf("Usuarios de eMule le dan una valoración Excellent (%d voto(s))", n))
			} else if n := obs.Ratings[4]; n > 0 {
				addReason(r, "comments", -10, fmt.Sprintf("Usuarios de eMule le dan una valoración Good (%d voto(s))", n))
			}
		}
	}

	// Comments from other eMule peers.
	if len(obs.Comments) > 0 {
		seenComments := map[string]bool{}
		warned := false
		for _, c := range obs.Comments {
			text := strings.TrimSpace(c.Text)
			if text == "" && c.Rating == 0 {
				continue
			}
			key := fmt.Sprintf("%d|%s", c.Rating, strings.ToLower(text))
			if seenComments[key] {
				continue
			}
			seenComments[key] = true
			if len(r.Comments) < 20 {
				r.Comments = append(r.Comments, c)
			}
			if !warned {
				lower := strings.ToLower(text)
				for _, w := range warnWords {
					if strings.Contains(lower, w) {
						short := text
						if len([]rune(short)) > 120 {
							short = string([]rune(short)[:120]) + "…"
						}
						addReason(r, "comments", 35, fmt.Sprintf("Un comentario de usuarios advierte: «%s»", short))
						warned = true
						break
					}
				}
			}
		}
	}

	if len(obs.Header) > 0 {
		addHeaderReasons(r, obs.Name, obs.Header)
	}
	return finalize(r)
}

func uint64ToInt64(v uint64) int64 {
	if v > 1<<63-1 {
		return 1<<63 - 1
	}
	return int64(v)
}

func extClass(name string) string {
	ext := extOf(name)
	switch {
	case dangerExts[ext]:
		return "ejecutable"
	case mediaExts[ext]:
		return "media"
	case archiveExts[ext]:
		return "archivo"
	case docExts[ext]:
		return "documento"
	case imageExts[ext]:
		return "imagen"
	default:
		return ""
	}
}

func titleTokens(name string) map[string]bool {
	name = strings.ToLower(strings.TrimSpace(path.Base(strings.ReplaceAll(name, "\\", "/"))))
	name = strings.TrimSuffix(name, path.Ext(name))
	var b strings.Builder
	for _, r := range name {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			b.WriteByte(' ')
		}
	}
	raw := strings.Fields(b.String())
	out := map[string]bool{}
	for _, tok := range raw {
		tok = stripAccents(tok)
		if len([]rune(tok)) < 2 || titleStop[tok] || allDigits(tok) {
			continue
		}
		out[tok] = true
	}
	if len(out) == 0 {
		for _, tok := range raw {
			if len(tok) >= 2 && !titleStop[tok] {
				out[stripAccents(tok)] = true
			}
		}
	}
	return out
}

func stripAccents(s string) string {
	repl := strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n", "ç", "c")
	return repl.Replace(s)
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func jaccard(a, b map[string]bool) float64 {
	inter, union := 0, 0
	for k := range a {
		union++
		if b[k] {
			inter++
		}
	}
	for k := range b {
		if !a[k] {
			union++
		}
	}
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

// headerKind inspects the first bytes of a file and returns a format class.
func headerKind(data []byte) (kind, class string) {
	if len(data) == 0 {
		return "", ""
	}
	allZero := true
	for _, b := range data {
		if b != 0 {
			allZero = false
			break
		}
	}
	if allZero {
		return "empty", "empty"
	}
	prefix := func(p string) bool {
		return len(data) >= len(p) && string(data[:len(p)]) == p
	}
	switch {
	case prefix("MZ"):
		return "exe", "ejecutable"
	case prefix("\x7fELF"):
		return "elf", "ejecutable"
	case len(data) >= 12 && string(data[:4]) == "RIFF":
		switch string(data[8:12]) {
		case "AVI ":
			return "avi", "media"
		case "WAVE":
			return "wav", "media"
		case "WEBP":
			return "webp", "imagen"
		}
	case len(data) >= 12 && string(data[4:8]) == "ftyp":
		return "mp4", "media"
	case len(data) >= 4 && data[0] == 0x1A && data[1] == 0x45 && data[2] == 0xDF && data[3] == 0xA3:
		return "matroska", "media"
	case len(data) >= 8 && data[0] == 0x30 && data[1] == 0x26 && data[2] == 0xB2 && data[3] == 0x75:
		return "asf", "media"
	case len(data) >= 4 && data[0] == 'F' && data[1] == 'L' && data[2] == 'V' && data[3] == 0x01:
		return "flv", "media"
	case len(data) >= 4 && data[0] == 0 && data[1] == 0 && data[2] == 1 && (data[3] == 0xBA || data[3] == 0xB3):
		return "mpeg", "media"
	case prefix("ID3"):
		return "mp3", "media"
	case len(data) >= 2 && data[0] == 0xFF && (data[1] == 0xFB || data[1] == 0xF3 || data[1] == 0xF2 || data[1] == 0xFA):
		return "mp3", "media"
	case prefix("OggS"):
		return "ogg", "media"
	case prefix("fLaC"):
		return "flac", "media"
	case prefix("Rar!\x1A\x07"):
		return "rar", "archivo"
	case prefix("PK\x03\x04") || prefix("PK\x05\x06"):
		return "zip", "archivo"
	case prefix("7z\xBC\xAF\x27\x1C"):
		return "7z", "archivo"
	case prefix("%PDF-"):
		return "pdf", "documento"
	case len(data) >= 8 && data[0] == 0x89 && data[1] == 'P' && data[2] == 'N' && data[3] == 'G':
		return "png", "imagen"
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return "jpeg", "imagen"
	case prefix("GIF8"):
		return "gif", "imagen"
	}
	return "", ""
}

func addHeaderReasons(r *Report, name string, header []byte) {
	if len(header) == 0 {
		return
	}
	ext := extOf(name)
	kind, class := headerKind(header)
	if kind == "empty" {
		addReason(r, "header", 55, "El inicio del fichero está vacío o relleno de ceros (posible fake)")
		return
	}
	kindLabel := map[string]string{
		"avi": "AVI", "mp4": "MP4/MOV", "matroska": "MKV/WebM", "asf": "WMV/ASF", "flv": "FLV",
		"mpeg": "MPEG", "mp3": "MP3", "ogg": "OGG", "flac": "FLAC", "wav": "WAV",
		"rar": "RAR", "zip": "ZIP", "7z": "7z", "pdf": "PDF", "png": "PNG", "jpeg": "JPEG", "gif": "GIF",
		"exe": "ejecutable Windows (MZ)", "elf": "ejecutable ELF",
	}[kind]
	if kindLabel == "" {
		kindLabel = kind
	}
	claimed := extClass(name)
	if class == "ejecutable" && claimed != "ejecutable" {
		addReason(r, "header", headerExeScore, fmt.Sprintf("Los primeros bytes son de %s pero el fichero se llama %s", kindLabel, extOrName(ext)))
		return
	}
	confident := videoExts[ext] || audioExts[ext] || archiveExts[ext] || docExts[ext] || imageExts[ext]
	if claimed == "" || claimed == "ejecutable" {
		if class == "ejecutable" && dangerExts[ext] {
			return
		}
		return
	}
	if class == "ejecutable" {
		addReason(r, "header", headerExeScore, fmt.Sprintf("El fichero dice ser %s pero su contenido es un %s", extOrName(ext), kindLabel))
		return
	}
	if class == "" {
		if confident {
			addReason(r, "header", headerUnknownScore, fmt.Sprintf("Los primeros bytes no reconocen el formato %s", extOrName(ext)))
		}
		return
	}
	if class == claimed {
		// Same family, only possibly a different extension.
		if (claimed == "media" && !headerKindMatchesExt(kind, ext)) || (claimed == "archivo" && !archiveKindMatchesExt(kind, ext)) {
			addReason(r, "header", 8, fmt.Sprintf("Solo la extensión es incorrecta: el contenido es %s y el nombre %s", kindLabel, extOrName(ext)))
		}
		return
	}
	addReason(r, "header", headerMismatch, fmt.Sprintf("El contenido (%s) no coincide con la extensión %s", kindLabel, extOrName(ext)))
}

func extOrName(ext string) string {
	if ext == "" {
		return "(sin extensión)"
	}
	return ext
}

func headerKindMatchesExt(kind, ext string) bool {
	switch kind {
	case "avi":
		return ext == ".avi"
	case "mp4":
		return ext == ".mp4" || ext == ".m4v" || ext == ".mov" || ext == ".3gp"
	case "matroska":
		return ext == ".mkv" || ext == ".webm"
	case "asf":
		return ext == ".wmv" || ext == ".wma"
	case "flv":
		return ext == ".flv"
	case "mpeg":
		return ext == ".mpg" || ext == ".mpeg" || ext == ".ts" || ext == ".vob"
	case "mp3":
		return ext == ".mp3"
	case "ogg":
		return ext == ".ogg" || ext == ".ogv" || ext == ".opus"
	case "flac":
		return ext == ".flac"
	case "wav":
		return ext == ".wav"
	}
	return false
}

func archiveKindMatchesExt(kind, ext string) bool {
	switch kind {
	case "rar":
		return ext == ".rar"
	case "zip":
		return ext == ".zip"
	case "7z":
		return ext == ".7z"
	}
	return false
}

// Merge combines two reports (for example local metadata analysis and remote
// registry checks) into a fresh report.
func Merge(a, b *Report) *Report {
	if a == nil && b == nil {
		return nil
	}
	r := newReport()
	appendReport := func(src *Report) {
		if src == nil {
			return
		}
		r.Reasons = append(r.Reasons, src.Reasons...)
		r.Comments = append(r.Comments, src.Comments...)
		r.Checks = append(r.Checks, src.Checks...)
		if src.Rating != 0 && r.Rating == 0 {
			r.Rating = src.Rating
		}
		for _, n := range src.Names {
			found := false
			for _, have := range r.Names {
				if strings.EqualFold(have, n) {
					found = true
					break
				}
			}
			if !found && len(r.Names) < 12 {
				r.Names = append(r.Names, n)
			}
		}
	}
	appendReport(a)
	appendReport(b)
	return finalize(r)
}

func ratingLabel(rating int) string {
	switch rating {
	case 1:
		return "Fake"
	case 2:
		return "Poor"
	case 3:
		return "Fair"
	case 4:
		return "Good"
	case 5:
		return "Excellent"
	default:
		return "Sin valorar"
	}
}

// RatingLabel returns the eMule label for a rating value.
func RatingLabel(rating int) string { return ratingLabel(rating) }

// Service performs cached external registry lookups.
type Service struct {
	client *http.Client

	mu    sync.Mutex
	cache map[string]cacheEntry
}

type cacheEntry struct {
	report  *Report
	expires time.Time
}

const (
	lookupTimeout = 8 * time.Second
	lookupTTL     = 45 * time.Minute
	lookupErrTTL  = 10 * time.Minute
)

// NewService creates a safety lookup service with a shared HTTP client.
func NewService() *Service {
	return &Service{
		client: &http.Client{Timeout: 6 * time.Second},
		cache:  make(map[string]cacheEntry),
	}
}

func (s *Service) cached(key string) (*Report, bool) {
	if s == nil {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.cache[key]
	if !ok || time.Now().After(entry.expires) {
		if ok {
			delete(s.cache, key)
		}
		return nil, false
	}
	return cloneReport(entry.report), true
}

func (s *Service) store(key string, report *Report, ttl time.Duration) {
	if s == nil || report == nil {
		return
	}
	s.mu.Lock()
	s.cache[key] = cacheEntry{report: cloneReport(report), expires: time.Now().Add(ttl)}
	s.mu.Unlock()
}

func cloneReport(in *Report) *Report {
	if in == nil {
		return nil
	}
	out := *in
	out.Reasons = append([]Reason(nil), in.Reasons...)
	out.Names = append([]string(nil), in.Names...)
	out.Comments = append([]Comment(nil), in.Comments...)
	out.Checks = append([]Check(nil), in.Checks...)
	return &out
}

// LookupTorrent checks an infohash against public registries.
func (s *Service) LookupTorrent(ctx context.Context, hash string) *Report {
	hash = strings.ToLower(strings.TrimSpace(hash))
	if len(hash) != 40 || !isHex(hash) {
		r := newReport()
		addReason(r, "remote", 0, "Info-hash inválido")
		return finalize(r)
	}
	key := "torrent:" + hash
	if rep, ok := s.cached(key); ok {
		return rep
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()

	type outcome struct {
		reasons []Reason
		checks  []Check
		ok      bool
	}
	results := make(chan outcome, 3)
	var wg sync.WaitGroup
	run := func(fn func(context.Context, string, *http.Client) ([]Reason, Check, bool)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reasons, check, ok := fn(ctx, hash, s.client)
			results <- outcome{reasons: reasons, checks: []Check{check}, ok: ok}
		}()
	}
	run(veriplusCheck)
	run(torrentclawCheck)
	run(torsentinelCheck)
	go func() { wg.Wait(); close(results) }()

	r := newReport()
	anyOK := false
	for out := range results {
		r.Reasons = append(r.Reasons, out.reasons...)
		r.Checks = append(r.Checks, out.checks...)
		if out.ok {
			anyOK = true
		}
	}
	finalize(r)
	ttl := lookupTTL
	if !anyOK {
		ttl = lookupErrTTL
	}
	s.store(key, r, ttl)
	return cloneReport(r)
}

// LookupED2K performs the best-effort ContentDB lookup for an eD2k hash.
func (s *Service) LookupED2K(ctx context.Context, hash string) *Report {
	hash = strings.ToLower(strings.TrimSpace(hash))
	if len(hash) != 32 || !isHex(hash) {
		r := newReport()
		addReason(r, "remote", 0, "Hash eD2k inválido")
		return finalize(r)
	}
	key := "ed2k:" + hash
	if rep, ok := s.cached(key); ok {
		return rep
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	r := newReport()
	check := contentDBCheck(ctx, hash, s.client)
	r.Checks = append(r.Checks, check)
	finalize(r)
	ttl := lookupTTL
	if check.Status == "error" || check.Status == "unavailable" {
		ttl = lookupErrTTL
	}
	s.store(key, r, ttl)
	return cloneReport(r)
}

func newRequest(ctx context.Context, rawURL string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "MuleZ/1.0 (trust check)")
	req.Header.Set("Accept", "application/json, text/html;q=0.9, */*;q=0.5")
	return req, nil
}

func fetchLimited(ctx context.Context, client *http.Client, rawURL string, limit int64) (int, []byte, error) {
	req, err := newRequest(ctx, rawURL)
	if err != nil {
		return 0, nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, body, nil
}

func veriplusCheck(ctx context.Context, hash string, client *http.Client) ([]Reason, Check, bool) {
	check := Check{Name: "VeriPLUS"}
	var reasons []Reason
	code, body, err := fetchLimited(ctx, client, "https://veriplus.org/api/v1/quick/"+url.PathEscape(hash), 256<<10)
	if err != nil {
		check.Status = "error"
		check.Detail = err.Error()
		return nil, check, false
	}
	if code < 200 || code >= 300 {
		check.Status = "error"
		check.Detail = fmt.Sprintf("HTTP %d", code)
		return nil, check, false
	}
	var out struct {
		Verdict        string `json:"verdict"`
		Word           string `json:"word"`
		ShortText      string `json:"short_text"`
		CertificateURL string `json:"certificate_url"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		check.Status = "error"
		check.Detail = "respuesta inválida"
		return nil, check, false
	}
	verdict := strings.ToLower(out.Verdict)
	check.Status = verdict
	detail := strings.TrimSpace(out.ShortText)
	if detail == "" {
		detail = strings.TrimSpace(out.Word)
	}
	check.Detail = detail
	switch verdict {
	case "verified":
		reasons = append(reasons, Reason{Text: "VeriPLUS: torrent verificado" + suffixColon(detail), Points: -15, Source: "VeriPLUS"})
	case "fake":
		reasons = append(reasons, Reason{Text: "VeriPLUS: marcado como fake" + suffixColon(detail), Points: 85, Source: "VeriPLUS"})
	case "malware":
		reasons = append(reasons, Reason{Text: "VeriPLUS: marcado como malware" + suffixColon(detail), Points: 90, Source: "VeriPLUS"})
	case "spam":
		reasons = append(reasons, Reason{Text: "VeriPLUS: marcado como spam" + suffixColon(detail), Points: 55, Source: "VeriPLUS"})
	case "broken":
		reasons = append(reasons, Reason{Text: "VeriPLUS: marcado como roto" + suffixColon(detail), Points: 40, Source: "VeriPLUS"})
	case "abuse":
		reasons = append(reasons, Reason{Text: "VeriPLUS: retirado por contenido abusivo/ilegal" + suffixColon(detail), Points: 85, Source: "VeriPLUS"})
	}
	return reasons, check, true
}

func suffixColon(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	return ": " + s
}

func torrentclawCheck(ctx context.Context, hash string, client *http.Client) ([]Reason, Check, bool) {
	check := Check{Name: "TorrentClaw"}
	code, body, err := fetchLimited(ctx, client, "https://torrentclaw.com/api/v1/hash-check/"+url.PathEscape(hash[:5]), 512<<10)
	if err != nil {
		check.Status = "error"
		check.Detail = err.Error()
		return nil, check, false
	}
	if code < 200 || code >= 300 {
		check.Status = "error"
		check.Detail = fmt.Sprintf("HTTP %d", code)
		return nil, check, false
	}
	var out struct {
		Matches []map[string]any `json:"matches"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		check.Status = "error"
		check.Detail = "respuesta inválida"
		return nil, check, false
	}
	check.Status = "clear"
	for _, m := range out.Matches {
		ih := firstString(m, "infoHash", "info_hash", "hash")
		if !strings.EqualFold(ih, hash) {
			continue
		}
		status := strings.ToLower(firstString(m, "status"))
		detail := firstString(m, "reason", "label", "name", "summary", "message")
		points := 80
		word := "marcado como peligroso"
		switch status {
		case "dangerous":
			points = 85
			word = "marcado como peligroso"
		case "suspicious":
			points = 55
			word = "marcado como sospechoso"
		}
		if detail == "" {
			detail = "torrent peligroso o programa disfrazado de vídeo"
		}
		check.Status = status
		if check.Status == "" {
			check.Status = "match"
		}
		check.Detail = detail
		return []Reason{{Text: "TorrentClaw: " + word + ": " + detail, Points: points, Source: "TorrentClaw"}}, check, true
	}
	return nil, check, true
}

func torsentinelCheck(ctx context.Context, hash string, client *http.Client) ([]Reason, Check, bool) {
	check := Check{Name: "TorSentinel"}
	code, body, err := fetchLimited(ctx, client, "https://torsentinel.com/torrent-safety-check/result.php?hash="+url.QueryEscape(hash), 2<<20)
	if err != nil {
		check.Status = "error"
		check.Detail = err.Error()
		return nil, check, false
	}
	if code < 200 || code >= 300 {
		check.Status = "error"
		check.Detail = fmt.Sprintf("HTTP %d", code)
		return nil, check, false
	}
	page := string(body)
	match := heroRe.FindStringSubmatch(page)
	if len(match) < 2 || match[1] == "none" {
		check.Status = "unknown"
		check.Detail = "sin resultado guardado"
		return nil, check, true
	}
	level := match[1]
	detail := cleanHTML(firstMatch(levelRe, page))
	if detail == "" {
		detail = cleanHTML(firstMatch(summaryRe, page))
	}
	check.Status = level
	check.Detail = detail
	switch level {
	case "high":
		return []Reason{{Text: "TorSentinel: riesgo alto" + suffixColon(detail), Points: 80, Source: "TorSentinel"}}, check, true
	case "medium":
		return []Reason{{Text: "TorSentinel: riesgo medio" + suffixColon(detail), Points: 55, Source: "TorSentinel"}}, check, true
	case "low":
		return []Reason{{Text: "TorSentinel: riesgo bajo" + suffixColon(detail), Points: -5, Source: "TorSentinel"}}, check, true
	}
	return nil, check, true
}

func contentDBCheck(ctx context.Context, hash string, client *http.Client) Check {
	check := Check{Name: "eMule ContentDB"}
	rawURL := "https://contentdb.emule-project.net/search.php?search_option=simple&req=" + url.QueryEscape(hash)
	code, body, err := fetchLimited(ctx, client, rawURL, 512<<10)
	if err != nil {
		check.Status = "unavailable"
		check.Detail = "no disponible ahora mismo (servicio caído o certificado caducado)"
		return check
	}
	if code < 200 || code >= 300 {
		check.Status = "unavailable"
		check.Detail = fmt.Sprintf("no disponible (HTTP %d)", code)
		return check
	}
	page := strings.ToLower(string(body))
	if strings.Contains(page, strings.ToLower(hash)) {
		check.Status = "found"
		check.Detail = "hash encontrado en ContentDB"
	} else {
		check.Status = "not-found"
		check.Detail = "sin resultados en ContentDB"
	}
	return check
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func firstMatch(re *regexp.Regexp, s string) string {
	m := re.FindStringSubmatch(s)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

func cleanHTML(s string) string {
	s = tagsRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.Join(strings.Fields(s), " ")
}

func isHex(s string) bool {
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
