package engine

import (
	"bytes"
	"compress/zlib"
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
	sp, err := e.readPartChunk(client, h)
	if err != nil {
		t.Fatal(err)
	}
	if sp.Start != 4096 || sp.End != 4096+uint32(len(payloadData))-1 || !bytes.Equal(sp.Data, payloadData) {
		t.Fatalf("part start=%d end=%d len=%d", sp.Start, sp.End, len(sp.Data))
	}
}
