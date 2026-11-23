package ed2k

import (
	"bytes"
	"net"
	"testing"

	"mulez/internal/wire"
)

func TestServerMetRoundTrip(t *testing.T) {
	in := []ServerMetEntry{
		{IP: net.ParseIP("192.0.2.10"), Port: 4661, Name: "server-test"},
		{IP: net.ParseIP("10.0.0.1"), Port: 5000, Name: "backup", Tags: []wire.Tag{wire.NewTagUint32(TagServerUsers, 42)}},
	}
	raw, err := MarshalServerMet(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := ParseServerMet(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != len(in) {
		t.Fatalf("len = %d", len(out))
	}
	for i := range in {
		if !out[i].IP.Equal(in[i].IP) || out[i].Port != in[i].Port || out[i].Name != in[i].Name {
			t.Fatalf("entry %d = %+v", i, out[i])
		}
	}
}

func TestServerMetInvalidVersion(t *testing.T) {
	if _, err := ParseServerMet(bytes.NewReader([]byte{0x00, 0, 0, 0, 0})); err == nil {
		t.Fatal("expected error")
	}
}

func TestServerMetTruncated(t *testing.T) {
	raw, err := MarshalServerMet([]ServerMetEntry{{IP: net.ParseIP("127.0.0.1"), Port: 4661, Name: "x"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, cut := range []int{0, 1, 4, len(raw) - 1} {
		if _, err := ParseServerMet(bytes.NewReader(raw[:cut])); err == nil {
			t.Fatalf("expected error for cut %d", cut)
		}
	}
}

func TestParseServerMetAcceptsLegacyVersion(t *testing.T) {
	raw, err := MarshalServerMet([]ServerMetEntry{{
		IP: net.ParseIP("1.2.3.4").To4(), Port: 4661, Name: "Legacy",
	}})
	if err != nil {
		t.Fatal(err)
	}
	raw[0] = 0x0E
	entries, err := ParseServerMet(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name != "Legacy" {
		t.Fatalf("entries = %+v", entries)
	}
}
