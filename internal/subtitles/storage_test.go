package subtitles

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestOpenSubtitlesHashStable(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "video.mkv")
	data := make([]byte, 200*1024)
	for i := range data {
		data[i] = byte(i * 31)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	h1, err := OpenSubtitlesHash(path)
	if err != nil {
		t.Fatal(err)
	}
	h2, _ := OpenSubtitlesHash(path)
	if h1 != h2 || len(h1) != 16 {
		t.Fatalf("hash inestable: %q %q", h1, h2)
	}
	data[len(data)-1] ^= 0xff
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	h3, _ := OpenSubtitlesHash(path)
	if h1 == h3 {
		t.Fatal("cambiar el final del fichero debería cambiar el hash")
	}
}

func TestExtractSubtitleZipAndEncoding(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("sub/Show.es.srt")
	if _, err := w.Write([]byte("1\r\n00:00:01,000 --> 00:00:02,000\r\nHola\r\n")); err != nil {
		t.Fatal(err)
	}
	zw.Close()

	data, ext, err := extractSubtitle(buf.Bytes(), "sub.zip")
	if err != nil {
		t.Fatal(err)
	}
	if ext != "srt" || !strings.Contains(string(data), "Hola") {
		t.Fatalf("ext=%q data=%q", ext, data)
	}

	// Windows-1252 "película" -> UTF-8
	cp := []byte{'p', 'e', 'l', 0xed, 'c', 'u', 'l', 'a'}
	if got := string(normalizeSubtitleEncoding(cp)); got != "película" {
		t.Fatalf("cp1252 = %q", got)
	}
	// UTF-16LE con BOM
	u := utf16.Encode([]rune("hola"))
	raw := []byte{0xff, 0xfe}
	for _, v := range u {
		var b [2]byte
		binary.LittleEndian.PutUint16(b[:], v)
		raw = append(raw, b[:]...)
	}
	if got := string(normalizeSubtitleEncoding(raw)); got != "hola" {
		t.Fatalf("utf16 = %q", got)
	}
}
