// Package wire implements the eD2k/Kad packet framing.
package wire

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Protocol bytes used by eD2k and Kad.
const (
	ProtocolED2K       byte = 0xE3
	ProtocolEMule      byte = 0xC5
	ProtocolPacked     byte = 0xD4
	ProtocolKad        byte = 0xE4
	ProtocolKadPacked  byte = 0xE5
	ProtocolED2Kv2     byte = 0xF4
	ProtocolED2Kv2Pack byte = 0xF5
)

const (
	// TCPHeaderSize is the fixed header: protocol (1) + size (4) + opcode (1).
	TCPHeaderSize = 6
	// MaxPacketPayload is the largest payload we accept from the network.
	// aMule uses a similar ceiling; anything larger is a protocol error.
	MaxPacketPayload = 2 << 20
	// MaxDecompressed limits zlib expansion.
	MaxDecompressed = 8 << 20
)

var (
	ErrShortPacket    = errors.New("wire: packet too short")
	ErrPacketTooLarge = errors.New("wire: packet too large")
	ErrBadSize        = errors.New("wire: invalid packet size")
	ErrNotPacked      = errors.New("wire: packet is not compressed")
	ErrBadProtocol    = errors.New("wire: unknown protocol")
)

// Packet is a decoded eD2k/Kad packet. Payload never includes the opcode.
type Packet struct {
	Protocol byte
	Opcode   byte
	Payload  []byte
}

// MarshalTCP encodes a packet with the eD2k TCP header.
func (p *Packet) MarshalTCP() ([]byte, error) {
	if len(p.Payload)+1 > MaxPacketPayload {
		return nil, ErrPacketTooLarge
	}
	out := make([]byte, TCPHeaderSize+len(p.Payload))
	out[0] = p.Protocol
	binary.LittleEndian.PutUint32(out[1:5], uint32(len(p.Payload)+1))
	out[5] = p.Opcode
	copy(out[TCPHeaderSize:], p.Payload)
	return out, nil
}

// ParseTCP decodes a complete TCP packet from b.
func ParseTCP(b []byte) (*Packet, error) {
	if len(b) < TCPHeaderSize {
		return nil, ErrShortPacket
	}
	size := binary.LittleEndian.Uint32(b[1:5])
	if size < 1 || size > MaxPacketPayload {
		return nil, fmt.Errorf("%w: %d", ErrBadSize, size)
	}
	if uint64(len(b)) != uint64(TCPHeaderSize)+uint64(size)-1 {
		return nil, fmt.Errorf("%w: header says %d, got %d", ErrBadSize, size, len(b)-TCPHeaderSize+1)
	}
	payload := make([]byte, size-1)
	copy(payload, b[TCPHeaderSize:])
	return &Packet{Protocol: b[0], Opcode: b[5], Payload: payload}, nil
}

// ReadTCP reads one framed packet from r.
func ReadTCP(r io.Reader) (*Packet, error) {
	var header [TCPHeaderSize]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	size := binary.LittleEndian.Uint32(header[1:5])
	if size < 1 || size > MaxPacketPayload {
		return nil, fmt.Errorf("%w: %d", ErrBadSize, size)
	}
	payload := make([]byte, size-1)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, err
	}
	return &Packet{Protocol: header[0], Opcode: header[5], Payload: payload}, nil
}

// MarshalUDP encodes a packet with the eD2k UDP header.
func (p *Packet) MarshalUDP() ([]byte, error) {
	if len(p.Payload)+2 > MaxPacketPayload {
		return nil, ErrPacketTooLarge
	}
	out := make([]byte, 2+len(p.Payload))
	out[0] = p.Protocol
	out[1] = p.Opcode
	copy(out[2:], p.Payload)
	return out, nil
}

// ParseUDP decodes a complete UDP datagram.
func ParseUDP(b []byte) (*Packet, error) {
	if len(b) < 2 {
		return nil, ErrShortPacket
	}
	payload := make([]byte, len(b)-2)
	copy(payload, b[2:])
	return &Packet{Protocol: b[0], Opcode: b[1], Payload: payload}, nil
}

// Compress returns a compressed copy when zlib makes the packet smaller.
// It follows aMule: the header opcode is preserved and only the payload is
// compressed, with the protocol byte changed to 0xD4 (eD2k) or 0xE5 (Kad).
func (p *Packet) Compress() (*Packet, error) {
	if p.IsPacked() {
		return p, nil
	}
	var buf bytes.Buffer
	zw, err := zlib.NewWriterLevel(&buf, zlib.BestSpeed)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(p.Payload); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	if buf.Len() >= len(p.Payload) {
		return p, nil
	}
	proto := ProtocolPacked
	if p.Protocol == ProtocolKad {
		proto = ProtocolKadPacked
	}
	return &Packet{Protocol: proto, Opcode: p.Opcode, Payload: buf.Bytes()}, nil
}

// IsPacked reports whether the packet uses a compressed protocol byte.
func (p *Packet) IsPacked() bool {
	return p.Protocol == ProtocolPacked || p.Protocol == ProtocolKadPacked ||
		p.Protocol == ProtocolED2Kv2Pack
}

// Unpack decompresses a packed packet and assigns the given protocol byte
// (e.g. ProtocolED2K for server traffic, ProtocolEMule for client traffic,
// ProtocolKad for Kad). It never allocates more than max bytes.
func (p *Packet) Unpack(max int, protocol byte) (*Packet, error) {
	if !p.IsPacked() {
		return nil, ErrNotPacked
	}
	if max <= 0 || max > MaxDecompressed {
		max = MaxDecompressed
	}
	zr, err := zlib.NewReader(bytes.NewReader(p.Payload))
	if err != nil {
		return nil, err
	}
	defer zr.Close()

	out, err := io.ReadAll(io.LimitReader(zr, int64(max)+1))
	if err != nil {
		return nil, err
	}
	if len(out) > max {
		return nil, ErrPacketTooLarge
	}
	return &Packet{Protocol: protocol, Opcode: p.Opcode, Payload: out}, nil
}
