package engine

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
)

func TestParseNodesV2(t *testing.T) {
	data := make([]byte, 12+34)
	binary.LittleEndian.PutUint32(data[4:8], 2) // version
	binary.LittleEndian.PutUint32(data[8:12], 1)
	// nodes.dat stores IPv4 little-endian; this is 2.154.87.66.
	copy(data[12+16:12+20], []byte{0x42, 0x57, 0x9a, 0x02})
	binary.LittleEndian.PutUint16(data[12+20:12+22], 4672)
	binary.LittleEndian.PutUint16(data[12+22:12+24], 4662)
	data[12+24] = 8
	contacts, err := parseNodes(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(contacts) != 1 {
		t.Fatalf("contacts=%d", len(contacts))
	}
	if !contacts[0].IP.Equal(net.ParseIP("2.154.87.66")) {
		t.Fatalf("ip=%s", contacts[0].IP)
	}
	if contacts[0].UDPPort != 4672 || contacts[0].TCPPort != 4662 || contacts[0].Version != 8 {
		t.Fatalf("contact=%+v", contacts[0])
	}
}

func TestContactBytesRoundTrip(t *testing.T) {
	in := kadContact{
		IP:      net.ParseIP("2.154.87.66"),
		UDPPort: 4672,
		TCPPort: 4662,
		Version: 8,
	}
	copy(in.ID[:], bytes.Repeat([]byte{7}, 16))
	out, ok := contactFromBytes(contactBytes(in))
	if !ok {
		t.Fatal("not parsed")
	}
	if !out.IP.Equal(in.IP) || out.UDPPort != in.UDPPort || out.TCPPort != in.TCPPort || out.ID != in.ID {
		t.Fatalf("in=%+v out=%+v", in, out)
	}
}
