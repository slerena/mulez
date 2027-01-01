package engine

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"net"
	"testing"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/hash"
	"mulez/internal/wire"
)

func TestReadPartChunkHandlesCompressedPart(t *testing.T) {
	e := testServerEngine(t)
	h := hash.Sum([]byte("live-compressed"))
	payloadData := bytes.Repeat([]byte("MuleZ compressed part data "), 1000)

	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	if _, err := zw.Write(payloadData); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	cp := ed2k.CompressedPart{Hash: h, Start: 4096, Size: uint32(zbuf.Len()), Data: zbuf.Bytes()}
	body, err := cp.Marshal()
	if err != nil {
		t.Fatal(err)
	}

	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	go func() {
		defer server.Close()
		// Control packet that must be skipped, followed by the compressed part.
		ctrl, _ := (&wire.Packet{Protocol: wire.ProtocolEMule, Opcode: ed2k.OpEmuleInfoAnswer, Payload: []byte{0x3C, 0x01, 0, 0, 0, 0}}).MarshalTCP()
		_, _ = server.Write(ctrl)
		pkt, _ := (&wire.Packet{Protocol: wire.ProtocolEMule, Opcode: ed2k.OpCompressedPart, Payload: body}).MarshalTCP()
		_, _ = server.Write(pkt)
	}()

	_ = client.SetReadDeadline(time.Now().Add(3 * time.Second))
	sp, err := e.readPartChunk(client, &Download{Hash: h}, make(map[uint32]*compressedBuffer))
	if err != nil {
		t.Fatal(err)
	}
	if sp.Start != 4096 || sp.End != 4096+uint32(len(payloadData))-1 || !bytes.Equal(sp.Data, payloadData) {
		t.Fatalf("part start=%d end=%d len=%d", sp.Start, sp.End, len(sp.Data))
	}
}

func TestReadPartChunkReassemblesSplitCompressedPart(t *testing.T) {
	e := testServerEngine(t)
	h := hash.Sum([]byte("split-compressed"))
	payloadData := bytes.Repeat([]byte("split compressed mulez data "), 2000)
	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	if _, err := zw.Write(payloadData); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	packed := zbuf.Bytes()
	mid := len(packed) / 2
	first := packed[:mid]
	second := packed[mid:]
	cp1 := ed2k.CompressedPart{Hash: h, Start: 1000, Size: uint32(len(packed)), Data: first}
	cp2 := ed2k.CompressedPart{Hash: h, Start: 1000, Size: uint32(len(packed)), Data: second}
	// Deliberately build the packets manually because CompressedPart.Marshal
	// enforces Size == len(Data), while wire chunks carry the full size.
	build := func(cp ed2k.CompressedPart) []byte {
		body := make([]byte, 0, 16+8+len(cp.Data))
		body = append(body, cp.Hash[:]...)
		var tmp [4]byte
		binary.LittleEndian.PutUint32(tmp[:], cp.Start)
		body = append(body, tmp[:]...)
		binary.LittleEndian.PutUint32(tmp[:], cp.Size)
		body = append(body, tmp[:]...)
		body = append(body, cp.Data...)
		return body
	}

	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	go func() {
		defer server.Close()
		for _, body := range [][]byte{build(cp1), build(cp2)} {
			pkt, _ := (&wire.Packet{Protocol: wire.ProtocolEMule, Opcode: ed2k.OpCompressedPart, Payload: body}).MarshalTCP()
			_, _ = server.Write(pkt)
		}
	}()
	_ = client.SetReadDeadline(time.Now().Add(3 * time.Second))
	sp, err := e.readPartChunk(client, &Download{Hash: h}, make(map[uint32]*compressedBuffer))
	if err != nil {
		t.Fatal(err)
	}
	if sp.Start != 1000 || sp.End != 1000+uint32(len(payloadData))-1 || !bytes.Equal(sp.Data, payloadData) {
		t.Fatalf("part start=%d end=%d len=%d", sp.Start, sp.End, len(sp.Data))
	}
}
