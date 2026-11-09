package hash

import (
	"bytes"
	"crypto/rand"
	"testing"

	"golang.org/x/crypto/md4"
)

func TestKnownVectors(t *testing.T) {
	cases := []struct {
		data string
		want string
	}{
		{"", "31D6CFE0D16AE931B73C59D7E0C089C0"},
		{"abc", "A448017AAF21D8525FC10AE87AA6729D"},
	}
	for _, c := range cases {
		h, parts, err := File(bytes.NewReader([]byte(c.data)), uint64(len(c.data)))
		if err != nil {
			t.Fatal(err)
		}
		if h.String() != c.want {
			t.Fatalf("%q: got %s want %s", c.data, h, c.want)
		}
		if len(c.data) == 0 && len(parts) != 0 {
			t.Fatalf("empty file parts = %d", len(parts))
		}
	}
}

func TestSinglePart(t *testing.T) {
	data := make([]byte, 1000)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	want := sumMD4(data)
	h, parts, err := File(bytes.NewReader(data), uint64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(h[:], want) {
		t.Fatalf("got %x want %x", h, want)
	}
	if len(parts) != 1 || !parts[0].Equal(h) {
		t.Fatalf("parts = %v", parts)
	}
	if Set(parts) != nil {
		t.Fatal("single-part hashset must be empty")
	}
}

func TestMultiPart(t *testing.T) {
	size := PartSize + 12345
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i * 31)
	}
	part1 := sumMD4(data[:PartSize])
	part2 := sumMD4(data[PartSize:])
	cat := append(append([]byte{}, part1...), part2...)
	want := sumMD4(cat)

	h, parts, err := File(bytes.NewReader(data), uint64(size))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(h[:], want) {
		t.Fatalf("got %x want %x", h, want)
	}
	if len(parts) != 2 {
		t.Fatalf("parts = %d", len(parts))
	}
	if !bytes.Equal(parts[0][:], part1) || !bytes.Equal(parts[1][:], part2) {
		t.Fatalf("part hashes mismatch")
	}
	if got := Set(parts); len(got) != 2 {
		t.Fatalf("set len = %d", len(got))
	}
}

func TestFileAtMatchesFile(t *testing.T) {
	data := make([]byte, PartSize+1)
	for i := range data {
		data[i] = byte(i)
	}
	h1, p1, err := File(bytes.NewReader(data), uint64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	h2, p2, err := FileAt(bytes.NewReader(data), uint64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if !h1.Equal(h2) || len(p1) != len(p2) {
		t.Fatalf("FileAt mismatch")
	}
	for i := range p1 {
		if !p1[i].Equal(p2[i]) {
			t.Fatalf("part %d mismatch", i)
		}
	}
}

func TestParseString(t *testing.T) {
	h := Sum([]byte("abc"))
	got, err := Parse(h.String())
	if err != nil {
		t.Fatal(err)
	}
	if !got.Equal(h) {
		t.Fatalf("got %x want %x", got, h)
	}
	if _, err := Parse("xyz"); err == nil {
		t.Fatal("expected error")
	}
}

func sumMD4(b []byte) []byte {
	h := md4.New()
	h.Write(b)
	return h.Sum(nil)
}
