package ed2k

import (
	"net"
	"testing"

	"mulez/internal/hash"
)

func TestFoundSourcesRawIPv4(t *testing.T) {
	h := hash.Sum([]byte("sources"))
	payload := append([]byte{}, h[:]...)
	payload = append(payload, 2)
	// 2.154.87.66:53619 and 85.59.187.174:4662
	payload = append(payload, 2, 154, 87, 66, 0x73, 0xd1)
	payload = append(payload, 85, 59, 187, 174, 0x36, 0x12)
	got, err := ParseFoundSources(payload)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Sources) != 2 {
		t.Fatalf("sources = %d", len(got.Sources))
	}
	if ip := IPFromHighID(got.Sources[0].ClientID); !ip.Equal(net.ParseIP("2.154.87.66")) {
		t.Fatalf("source 0 IP = %s", ip)
	}
	if got.Sources[0].Port != 53619 {
		t.Fatalf("source 0 port = %d", got.Sources[0].Port)
	}
	if ip := IPFromHighID(got.Sources[1].ClientID); !ip.Equal(net.ParseIP("85.59.187.174")) {
		t.Fatalf("source 1 IP = %s", ip)
	}
}
