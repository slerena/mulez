package link

import (
	"strings"
	"testing"

	ed2khash "mulez/internal/hash"
)

const (
	h1 = "31D6CFE0D16AE931B73C59D7E0C089C0"
	h2 = "A448017AAF21D8525FC10AE87AA6729D"
)

func TestParseFile(t *testing.T) {
	raw := "ed2k://|file|example.bin|12345|" + h1 + "|/"
	l, err := ParseFile(raw)
	if err != nil {
		t.Fatal(err)
	}
	if l.Name != "example.bin" || l.Size != 12345 || l.Hash.String() != h1 {
		t.Fatalf("got %#v", l)
	}
	if l.String() != raw {
		t.Fatalf("round trip: %q", l.String())
	}
}

func TestParsePercentEncodedPipes(t *testing.T) {
	raw := "ed2k://%7Cfile%7Cexample.bin%7C12345%7C" + h1 + "%7C/"
	l, err := ParseFile(raw)
	if err != nil {
		t.Fatal(err)
	}
	if l.Name != "example.bin" || l.Size != 12345 {
		t.Fatalf("got %#v", l)
	}
}

func TestParseCaseInsensitive(t *testing.T) {
	raw := "ED2K://|FILE|example.bin|12345|" + strings.ToLower(h1) + "|/"
	l, err := ParseFile(raw)
	if err != nil {
		t.Fatal(err)
	}
	if l.Hash.String() != h1 {
		t.Fatalf("hash = %s", l.Hash)
	}
}

func TestParseExtras(t *testing.T) {
	raw := "ed2k://|file|example.bin|12345|" + h1 +
		"|sources,1.2.3.4:4661:0,5.6.7.8:4662:128:" + h2 +
		"|p=" + h1 + ":" + h2 +
		"|h=ABCDEFGHIJKLMNOPQRSTUVWXYZ234567|/"
	l, err := ParseFile(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Sources) != 2 {
		t.Fatalf("sources = %d", len(l.Sources))
	}
	if l.Sources[0].Addr != "1.2.3.4" || l.Sources[0].Port != 4661 {
		t.Fatalf("source 0 = %#v", l.Sources[0])
	}
	if l.Sources[1].CryptOptions != 128 || l.Sources[1].UserHash != h2 {
		t.Fatalf("source 1 = %#v", l.Sources[1])
	}
	if len(l.PartHashes) != 2 {
		t.Fatalf("part hashes = %d", len(l.PartHashes))
	}
	if l.AICHHash != "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567" {
		t.Fatalf("aich = %q", l.AICHHash)
	}
}

func TestParseInvalid(t *testing.T) {
	cases := []string{
		"",
		"http://example.com",
		"ed2k://|file|name|0|" + h1 + "|/",
		"ed2k://|file|name|123|nothex|/",
		"ed2k://|server|not-an-ip|4661|/",
		"ed2k://|server|1.2.3.4|0|/",
	}
	for _, raw := range cases {
		if _, err := Parse(raw); err == nil {
			t.Fatalf("expected error for %q", raw)
		}
	}
}

func TestServerLinks(t *testing.T) {
	l, err := Parse("ed2k://|server|1.2.3.4|4661|/")
	if err != nil {
		t.Fatal(err)
	}
	s, ok := l.(*ServerLink)
	if !ok || s.IP != "1.2.3.4" || s.Port != 4661 {
		t.Fatalf("got %#v", l)
	}
	if s.String() != "ed2k://|server|1.2.3.4|4661|/" {
		t.Fatalf("round trip: %q", s.String())
	}

	l, err = Parse("ed2k://|serverlist|https://example.com/server.met|/")
	if err != nil {
		t.Fatal(err)
	}
	sl, ok := l.(*ServerListLink)
	if !ok || sl.URL != "https://example.com/server.met" {
		t.Fatalf("got %#v", l)
	}
}

func TestSanitizeName(t *testing.T) {
	cases := map[string]string{
		"../etc/passwd": ".._etc_passwd",
		"a\\b":          "a_b",
		"a|b":           "a_b",
		"  name  ":      "name",
		"CON":           "_CON",
		"nul.txt":       "_nul.txt",
		"nor|mal.mkv":   "nor_mal.mkv",
	}
	for in, want := range cases {
		if got := SanitizeName(in); got != want {
			t.Fatalf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestFileLinkHashType(t *testing.T) {
	var want ed2khash.Hash
	if _, err := ed2khash.Parse(h1); err != nil {
		t.Fatal(err)
	}
	l, err := ParseFile("ed2k://|file|x|1|" + h1 + "|/")
	if err != nil {
		t.Fatal(err)
	}
	if l.Hash == want {
		t.Fatal("hash should not be zero")
	}
}

func FuzzParseLink(f *testing.F) {
	f.Add("ed2k://|file|example.bin|1|" + h1 + "|/")
	f.Add("ed2k://|server|1.2.3.4|4661|/")
	f.Fuzz(func(t *testing.T, s string) {
		l, err := Parse(s)
		if err != nil {
			return
		}
		if _, err := Parse(l.String()); err != nil {
			t.Fatalf("round trip failed: %v (%q)", err, l.String())
		}
	})
}
