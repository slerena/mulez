package subtitles

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSRTToVTT(t *testing.T) {
	out := string(srtToVTT([]byte("\xef\xbb\xbf1\r\n00:00:01,000 --> 00:00:02,500\r\nHola <i>mundo</i>\r\n\r\n2\r\n00:00:03,000 --> 00:00:04,000\r\nAdiós\r\n")))
	if !strings.HasPrefix(out, "WEBVTT\n\n") {
		t.Fatalf("missing WEBVTT header: %q", out)
	}
	if !strings.Contains(out, "00:00:01.000 --> 00:00:02.500") {
		t.Fatalf("timestamps not converted: %q", out)
	}
	if strings.Contains(out, "\r") || !strings.Contains(out, "Adiós") {
		t.Fatalf("unexpected output: %q", out)
	}
}

func TestASSToVTT(t *testing.T) {
	ass := "[Script Info]\nTitle: x\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\nDialogue: 0,0:00:01.20,0:00:03.50,Default,,0,0,0,,{\\i1}Hola\\Nmundo\n"
	out := string(assToVTT([]byte(ass)))
	if !strings.Contains(out, "00:00:01.200 --> 00:00:03.500") {
		t.Fatalf("ass time conversion failed: %q", out)
	}
	if !strings.Contains(out, "Hola\nmundo") || strings.Contains(out, `{\i1}`) {
		t.Fatalf("ass text conversion failed: %q", out)
	}
}

func TestSubtitleVTTResolvesAndConverts(t *testing.T) {
	svc, _, _ := testService(t)
	// Rewrite the existing Spanish subtitle as UTF-16LE to check encoding normalization.
	text := "1\n00:00:01,000 --> 00:00:02,000\nHola\n"
	u := []uint16{0xfeff}
	for _, r := range text {
		u = append(u, uint16(r))
	}
	raw := make([]byte, len(u)*2)
	for i, v := range u {
		binary.LittleEndian.PutUint16(raw[i*2:], v)
	}
	if err := os.WriteFile(filepath.Join(svc.root, "Show.S01E02.1080p.WEB-DL.es.srt"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	vtt, err := svc.SubtitleVTT("Show.S01E02.1080p.WEB-DL.es.srt")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(vtt), "WEBVTT") || !strings.Contains(string(vtt), "Hola") {
		t.Fatalf("vtt = %q", vtt)
	}
	if _, err := svc.SubtitleVTT("../escape.srt"); err != ErrOutsideRoot {
		t.Fatalf("traversal err = %v", err)
	}
	if _, err := svc.SubtitleVTT("Show.S01E02.1080p.WEB-DL.mkv"); err != ErrNotSubtitle {
		t.Fatalf("non-subtitle err = %v", err)
	}
	if _, err := svc.SubtitleVTT("missing.srt"); err != ErrFileNotFound {
		t.Fatalf("missing err = %v", err)
	}
}
