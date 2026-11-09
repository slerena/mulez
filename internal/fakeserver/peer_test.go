package fakeserver

import (
	"bytes"
	"log/slog"
	"net"
	"testing"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/hash"
	"mulez/internal/wire"
)

func TestPeerServesFile(t *testing.T) {
	data := testData(300_000)
	fileHash, parts, err := hash.File(bytes.NewReader(data), uint64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	peer, err := NewPeer(PeerConfig{
		Addr:       "127.0.0.1:0",
		ServerAddr: "127.0.0.1:4661",
		FileName:   "test.bin",
		FileHash:   fileHash,
		PartHashes: parts,
		Data:       data,
		Logger:     slog.Default(),
	})
	if err != nil {
		t.Fatal(err)
	}
	addr, err := peer.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()

	conn, err := net.Dial("tcp", addr.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	hello, err := ed2k.Hello{
		UserHash: hash.Sum([]byte("tester")),
		ClientID: ed2k.HighIDFromIP(net.ParseIP("127.0.0.1")),
		Port:     12000,
		Tags:     []wire.Tag{wire.NewTagString(ed2k.TagClientName, "tester")},
	}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	sendTest(t, conn, wire.ProtocolED2K, ed2k.OpHello, hello)
	answer := readTest(t, conn)
	if answer.Opcode != ed2k.OpHelloAnswer {
		t.Fatalf("opcode = 0x%02X", answer.Opcode)
	}
	ha, err := ed2k.ParseHelloAnswer(answer.Payload)
	if err != nil {
		t.Fatal(err)
	}
	if ha.ClientID != ed2k.HighIDFromIP(net.ParseIP("127.0.0.1")) {
		t.Fatalf("client id = 0x%08X", ha.ClientID)
	}
	// The fake peer also sends an eMule info answer; ignore it.
	_ = readTest(t, conn)

	fileReq := make([]byte, 16)
	copy(fileReq, fileHash[:])
	sendTest(t, conn, wire.ProtocolED2K, ed2k.OpRequestFilename, fileReq)
	fa, err := ed2k.ParseFileAnswer(readTest(t, conn).Payload)
	if err != nil {
		t.Fatal(err)
	}
	if fa.Name != "test.bin" || int(fa.Size) != len(data) {
		t.Fatalf("file answer = %#v", fa)
	}

	sendTest(t, conn, wire.ProtocolED2K, ed2k.OpSetReqFileID, fileReq)
	fs, err := ed2k.ParseFileStatus(readTest(t, conn).Payload)
	if err != nil {
		t.Fatal(err)
	}
	if fs.Parts != 0 {
		t.Fatalf("parts = %d", fs.Parts)
	}

	sendTest(t, conn, wire.ProtocolED2K, ed2k.OpHashSetRequest, fileReq)
	hs, err := ed2k.ParseHashSet(readTest(t, conn).Payload)
	if err != nil {
		t.Fatal(err)
	}
	if len(hs.Hashes) != 0 {
		t.Fatalf("single-part hashset = %d", len(hs.Hashes))
	}

	sendTest(t, conn, wire.ProtocolED2K, ed2k.OpStartUploadReq, fileReq)
	if got := readTest(t, conn); got.Opcode != ed2k.OpAcceptUploadReq {
		t.Fatalf("opcode = 0x%02X", got.Opcode)
	}

	req := ed2k.RequestParts{
		Hash:   fileHash,
		Starts: [3]uint32{0, 0, 0},
		Ends:   [3]uint32{99, 0, 0},
	}
	sendTest(t, conn, wire.ProtocolED2K, ed2k.OpRequestParts, req.Marshal())
	sp, err := ed2k.ParseSendingPart(readTest(t, conn).Payload)
	if err != nil {
		t.Fatal(err)
	}
	if sp.Start != 0 || sp.End != 99 || !bytes.Equal(sp.Data, data[:100]) {
		t.Fatalf("block = %d-%d len %d", sp.Start, sp.End, len(sp.Data))
	}
}

func testData(n int) []byte {
	data := make([]byte, n)
	for i := range data {
		data[i] = byte(i*37 + i>>8 + 11)
	}
	return data
}

func sendTest(t *testing.T, conn net.Conn, protocol, opcode byte, payload []byte) {
	t.Helper()
	raw, err := (&wire.Packet{Protocol: protocol, Opcode: opcode, Payload: payload}).MarshalTCP()
	if err != nil {
		t.Fatal(err)
	}
	conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Write(raw); err != nil {
		t.Fatal(err)
	}
}

func readTest(t *testing.T, conn net.Conn) *wire.Packet {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	p, err := wire.ReadTCP(conn)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
