package wire

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

func TestTCPRoundTrip(t *testing.T) {
	p := &Packet{Protocol: ProtocolED2K, Opcode: 0x01, Payload: []byte("hello")}
	raw, err := p.MarshalTCP()
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != TCPHeaderSize+len(p.Payload) {
		t.Fatalf("len = %d", len(raw))
	}
	if got := binary.LittleEndian.Uint32(raw[1:5]); got != uint32(len(p.Payload)+1) {
		t.Fatalf("size field = %d", got)
	}
	got, err := ParseTCP(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Protocol != p.Protocol || got.Opcode != p.Opcode || !bytes.Equal(got.Payload, p.Payload) {
		t.Fatalf("got %#v", got)
	}

	got, err = ReadTCP(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Payload, p.Payload) {
		t.Fatalf("ReadTCP payload = %q", got.Payload)
	}
}

func TestUDPRoundTrip(t *testing.T) {
	p := &Packet{Protocol: ProtocolED2K, Opcode: 0x96, Payload: []byte{1, 2, 3}}
	raw, err := p.MarshalUDP()
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseUDP(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Protocol != p.Protocol || got.Opcode != p.Opcode || !bytes.Equal(got.Payload, p.Payload) {
		t.Fatalf("got %#v", got)
	}
}

func TestParseTCPRejectsBadSizes(t *testing.T) {
	cases := [][]byte{
		{ProtocolED2K},
		{ProtocolED2K, 0, 0, 0, 0, 0x01},
		{ProtocolED2K, 0xFF, 0xFF, 0xFF, 0xFF, 0x01},
	}
	for _, raw := range cases {
		if _, err := ParseTCP(raw); err == nil {
			t.Fatalf("expected error for %x", raw)
		}
	}
}

func TestCompressRoundTrip(t *testing.T) {
	payload := bytes.Repeat([]byte("eD2k "), 2000)
	p := &Packet{Protocol: ProtocolEMule, Opcode: 0x46, Payload: payload}
	c, err := p.Compress()
	if err != nil {
		t.Fatal(err)
	}
	if c.Protocol != ProtocolPacked {
		t.Fatalf("compressed protocol = %#x, payload %d -> %d", c.Protocol, len(payload), len(c.Payload))
	}
	u, err := c.Unpack(MaxDecompressed, ProtocolEMule)
	if err != nil {
		t.Fatal(err)
	}
	if u.Protocol != ProtocolEMule || u.Opcode != p.Opcode || !bytes.Equal(u.Payload, payload) {
		t.Fatalf("unpacked = %#v", u)
	}
}

func TestCompressKeepsSmallPacket(t *testing.T) {
	p := &Packet{Protocol: ProtocolED2K, Opcode: 0x01, Payload: []byte{1}}
	c, err := p.Compress()
	if err != nil {
		t.Fatal(err)
	}
	if c.Protocol != ProtocolED2K {
		t.Fatalf("small packet should not be compressed, got %#x", c.Protocol)
	}
}

func TestUnpackNotPacked(t *testing.T) {
	p := &Packet{Protocol: ProtocolED2K, Opcode: 1}
	if _, err := p.Unpack(MaxDecompressed, ProtocolED2K); !errors.Is(err, ErrNotPacked) {
		t.Fatalf("err = %v", err)
	}
}

func TestKadCompressProtocol(t *testing.T) {
	p := &Packet{Protocol: ProtocolKad, Opcode: 0x21, Payload: bytes.Repeat([]byte("k"), 5000)}
	c, err := p.Compress()
	if err != nil {
		t.Fatal(err)
	}
	if c.Protocol != ProtocolKadPacked {
		t.Fatalf("protocol = %#x", c.Protocol)
	}
	u, err := c.Unpack(MaxDecompressed, ProtocolKad)
	if err != nil {
		t.Fatal(err)
	}
	if u.Protocol != ProtocolKad {
		t.Fatalf("protocol = %#x", u.Protocol)
	}
}

func FuzzParseTCP(f *testing.F) {
	f.Add([]byte{ProtocolED2K, 2, 0, 0, 0, 0x01})
	f.Add([]byte{ProtocolKad, 1, 0, 0, 0, 0x21})
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := ParseTCP(b)
		if err != nil {
			return
		}
		raw, err := p.MarshalTCP()
		if err != nil {
			return
		}
		if _, err := ParseTCP(raw); err != nil {
			t.Fatalf("round trip failed: %v", err)
		}
	})
}
