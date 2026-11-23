package engine

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"

	"mulez/internal/hash"
	"mulez/internal/wire"
)

func TestOfferFilesPacket(t *testing.T) {
	e := New(Config{ClientName: "offer-test", ListenPort: 4662, Logger: testLogger()})
	h := hash.Sum([]byte("offered"))
	e.downloads[h] = &Download{Hash: h, Name: "offered.bin", Size: 1234, State: DownloadComplete, Path: "/tmp/offered.bin"}
	e.downloadOrder = append(e.downloadOrder, h)
	e.status.ClientID = 0x01020304

	serverSide, clientSide := net.Pipe()
	defer serverSide.Close()
	defer clientSide.Close()
	sc := &ServerConn{e: e, conn: serverSide}
	errCh := make(chan error, 1)
	go func() { errCh <- sc.OfferFiles() }()
	p, err := wire.ReadTCP(clientSide)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
	if p.Opcode != 0x15 {
		t.Fatalf("opcode = %#x", p.Opcode)
	}
	if len(p.Payload) < 4+16+4+2+4 {
		t.Fatalf("short payload: %d", len(p.Payload))
	}
	if count := binary.LittleEndian.Uint32(p.Payload[:4]); count != 1 {
		t.Fatalf("count = %d", count)
	}
	var got hash.Hash
	copy(got[:], p.Payload[4:20])
	if got != h {
		t.Fatalf("hash = %s", got)
	}
	if id := binary.LittleEndian.Uint32(p.Payload[20:24]); id != e.status.ClientID {
		t.Fatalf("client id = %#x", id)
	}
	if port := binary.LittleEndian.Uint16(p.Payload[24:26]); port != 4662 {
		t.Fatalf("port = %d", port)
	}
}

func TestSourceExchangeAnswer(t *testing.T) {
	e := New(Config{ClientName: "sx-test", ListenPort: 4662, Logger: testLogger()})
	h := hash.Sum([]byte("sx"))
	e.downloads[h] = &Download{Hash: h, Sources: []string{"1.2.3.4:5000"}}
	defer func() {
		e.mu.Lock()
		delete(e.downloads, h)
		e.mu.Unlock()
	}()
	body, ok := e.buildSourceExchangeAnswer(h, false)
	if !ok {
		t.Fatal("no answer")
	}
	if count := binary.LittleEndian.Uint16(body[16:18]); count != 1 {
		t.Fatalf("count = %d", count)
	}
	if ip := body[18:22]; !bytes.Equal(ip, []byte{1, 2, 3, 4}) {
		t.Fatalf("source ip bytes = %v", ip)
	}
	if port := binary.LittleEndian.Uint16(body[22:24]); port != 5000 {
		t.Fatalf("source port = %d", port)
	}
}

func TestSourceExchange2UsesKnownUserHash(t *testing.T) {
	e := New(Config{ClientName: "sx2-test", ListenPort: 4662, Logger: testLogger()})
	h := hash.Sum([]byte("sx2"))
	user := hash.Sum([]byte("peer-user"))
	e.downloads[h] = &Download{Hash: h, Sources: []string{"1.2.3.4:5000", "5.6.7.8:6000"}}
	e.rememberPeerHash("1.2.3.4:5000", user)
	defer func() {
		e.mu.Lock()
		delete(e.downloads, h)
		e.mu.Unlock()
	}()
	body, ok := e.buildSourceExchangeAnswer(h, true)
	if !ok {
		t.Fatal("no SX2 answer")
	}
	if body[0] != 2 {
		t.Fatalf("version = %d", body[0])
	}
	if count := binary.LittleEndian.Uint16(body[17:19]); count != 1 {
		t.Fatalf("count = %d, want 1 (source without user hash must be omitted)", count)
	}
	var got hash.Hash
	copy(got[:], body[31:47])
	if got != user {
		t.Fatalf("user hash = %s, want %s", got, user)
	}
}
