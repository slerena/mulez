package subtitles

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const maxSubtitleSize = 8 << 20

var subtitlePriority = map[string]int{".srt": 5, ".ass": 4, ".ssa": 3, ".vtt": 2, ".sub": 1}

// extractSubtitle unwraps a ZIP/GZIP download or a plain subtitle and returns
// its content and extension (without the dot).
func extractSubtitle(data []byte, fileName string) ([]byte, string, error) {
	if len(data) == 0 {
		return nil, "", errors.New("empty subtitle file")
	}
	if len(data) >= 4 && bytes.Equal(data[:4], []byte("PK\x03\x04")) {
		return extractSubtitleZip(data)
	}
	if len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, "", err
		}
		defer zr.Close()
		raw, err := io.ReadAll(io.LimitReader(zr, maxSubtitleSize+1))
		if err != nil {
			return nil, "", err
		}
		if len(raw) > maxSubtitleSize {
			return nil, "", errors.New("subtitle too large")
		}
		ext := subtitleExtFromName(zr.Name)
		if ext == "" {
			ext = detectSubtitleExt(raw, fileName)
		}
		return raw, ext, validateSubtitle(raw)
	}
	ext := detectSubtitleExt(data, fileName)
	return data, ext, validateSubtitle(data)
}

func extractSubtitleZip(data []byte) ([]byte, string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, "", err
	}
	var best []byte
	bestExt := ""
	bestPriority := 0
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || strings.Contains(f.Name, "__MACOSX") {
			continue
		}
		ext := subtitleExtFromName(f.Name)
		if ext == "" {
			continue
		}
		if f.UncompressedSize64 > uint64(maxSubtitleSize) {
			continue
		}
		if p := subtitlePriority["."+ext]; p <= bestPriority {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(rc, maxSubtitleSize+1))
		rc.Close()
		if err != nil || len(raw) == 0 || len(raw) > maxSubtitleSize {
			continue
		}
		best, bestExt, bestPriority = raw, ext, subtitlePriority["."+ext]
	}
	if len(best) == 0 {
		return nil, "", errors.New("the ZIP does not contain a supported subtitle")
	}
	return best, bestExt, validateSubtitle(best)
}

func subtitleExtFromName(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if _, ok := subtitlePriority[ext]; ok {
		return strings.TrimPrefix(ext, ".")
	}
	return ""
}

func detectSubtitleExt(data []byte, fileName string) string {
	if ext := subtitleExtFromName(fileName); ext != "" {
		return ext
	}
	head := bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	upper := strings.ToUpper(string(head))
	switch {
	case strings.HasPrefix(upper, "WEBVTT"):
		return "vtt"
	case strings.HasPrefix(upper, "[SCRIPT INFO]") || strings.Contains(upper, "\n[V4+ STYLES]"):
		return "ass"
	case strings.Contains(upper, "[V4 STYLES]"):
		return "ssa"
	default:
		return "srt"
	}
}

func validateSubtitle(data []byte) error {
	if len(data) == 0 {
		return errors.New("empty subtitle")
	}
	if len(data) > maxSubtitleSize {
		return errors.New("subtitle too large")
	}
	trim := bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	upper := strings.ToLower(string(trim[:min(len(trim), 256)]))
	if strings.HasPrefix(upper, "<!doctype html") || strings.HasPrefix(upper, "<html") {
		return errors.New("download is an HTML page, not a subtitle")
	}
	return nil
}

// normalizeSubtitleEncoding converts UTF-16/Windows-1252/Latin-1 subtitles to
// UTF-8 and strips the UTF-8 BOM.
func normalizeSubtitleEncoding(data []byte) []byte {
	if len(data) >= 3 && bytes.Equal(data[:3], []byte("\xef\xbb\xbf")) {
		return data[3:]
	}
	if len(data) >= 2 && data[0] == 0xff && data[1] == 0xfe {
		return decodeUTF16(data[2:], binary.LittleEndian)
	}
	if len(data) >= 2 && data[0] == 0xfe && data[1] == 0xff {
		return decodeUTF16(data[2:], binary.BigEndian)
	}
	if utf8.Valid(data) {
		return data
	}
	// Most legacy Spanish/European subtitles are Windows-1252.
	out := make([]rune, 0, len(data))
	for _, b := range data {
		out = append(out, cp1252Rune(b))
	}
	return []byte(string(out))
}

func decodeUTF16(data []byte, order binary.ByteOrder) []byte {
	n := len(data) / 2
	u := make([]uint16, n)
	for i := 0; i < n; i++ {
		u[i] = order.Uint16(data[i*2 : i*2+2])
	}
	return []byte(string(utf16.Decode(u)))
}

var cp1252Extra = map[byte]rune{
	0x80: '€', 0x82: '‚', 0x83: 'ƒ', 0x84: '„', 0x85: '…', 0x86: '†', 0x87: '‡',
	0x88: 'ˆ', 0x89: '‰', 0x8a: 'Š', 0x8b: '‹', 0x8c: 'Œ', 0x8e: 'Ž', 0x91: '‘',
	0x92: '’', 0x93: '“', 0x94: '”', 0x95: '•', 0x96: '–', 0x97: '—', 0x98: '˜',
	0x99: '™', 0x9a: 'š', 0x9b: '›', 0x9c: 'œ', 0x9e: 'ž', 0x9f: 'Ÿ',
}

func cp1252Rune(b byte) rune {
	if r, ok := cp1252Extra[b]; ok {
		return r
	}
	return rune(b)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".subtitle-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
