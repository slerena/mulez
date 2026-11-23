package ed2k

import (
	"net"
	"testing"

	"mulez/internal/hash"
)

func TestHighIDEndianness(t *testing.T) {
	ip := net.ParseIP("83.32.175.213")
	id := HighIDFromIP(ip)
	if id != 0xD5AF2053 {
		t.Fatalf("HighID de %s = 0x%08X, se esperaba 0xD5AF2053", ip, id)
	}
	if got := IPFromHighID(id).String(); got != "83.32.175.213" {
		t.Fatalf("IP de 0xD5AF2053 = %s", got)
	}
}

func TestFoundSourcesRoundTripIP(t *testing.T) {
	h := hash.Sum([]byte("sources"))
	want := net.ParseIP("83.32.175.213")
	raw := FoundSources{
		Hash: h, Sources: []Source{{ClientID: HighIDFromIP(want), Port: 12000}},
	}.Marshal()
	got, err := ParseFoundSources(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Sources) != 1 || IPFromHighID(got.Sources[0].ClientID).String() != want.String() {
		t.Fatalf("sources = %+v", got.Sources)
	}
}
