package engine

import (
	"bytes"
	"net"
	"testing"

	"mulez/internal/ed2k"
	"mulez/internal/wire"
)

func TestKadContactIPByteOrder(t *testing.T) {
	ip := net.ParseIP("83.32.175.213")
	c := kadContact{IP: ip, UDPPort: 12003, TCPPort: 12000, Version: 8}
	raw := contactBytes(c)
	// Kad stores IPv4 little-endian, unlike eD2k server packets.
	if got := raw[16:20]; !bytes.Equal(got, []byte{213, 175, 32, 83}) {
		t.Fatalf("contact IP bytes = %v", got)
	}
	back, ok := contactFromBytes(raw)
	if !ok || !back.IP.Equal(ip) {
		t.Fatalf("contact round-trip = %+v ok=%v", back, ok)
	}
}

func TestKadSourceIPTag(t *testing.T) {
	tag := wire.NewTagUint32(kadTagSourceIP, 0xD5AF2053)
	ip := ipFromKadTag(tag)
	if !ip.Equal(net.ParseIP("83.32.175.213")) {
		t.Fatalf("Kad source IP = %s", ip)
	}
	if got := ed2k.HighIDFromIP(ip); got != 0xD5AF2053 {
		t.Fatalf("HighID = 0x%08X", got)
	}
}
