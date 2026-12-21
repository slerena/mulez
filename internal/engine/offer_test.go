package engine

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
	"time"

	"mulez/internal/ed2k"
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

func TestRequestPeerSourcesSendsSX1AndSX2(t *testing.T) {
	h := hash.Sum([]byte("sx-request"))
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	done := make(chan error, 1)
	go func() {
		requestPeerSources(client, h)
		done <- nil
	}()
	_ = server.SetReadDeadline(time.Now().Add(2 * time.Second))
	p1, err := wire.ReadTCP(server)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := wire.ReadTCP(server)
	if err != nil {
		t.Fatal(err)
	}
	<-done
	if p1.Protocol != wire.ProtocolEMule || p1.Opcode != ed2k.OpRequestSources || len(p1.Payload) != 16 {
		t.Fatalf("SX1 packet = %+v", p1)
	}
	if p2.Protocol != wire.ProtocolEMule || p2.Opcode != ed2k.OpRequestSources2 {
		t.Fatalf("SX2 packet = %+v", p2)
	}
	want := append([]byte{4, 0, 0}, h[:]...)
	if !bytes.Equal(p2.Payload, want) {
		t.Fatalf("SX2 payload = %x, want %x", p2.Payload, want)
	}
}

func TestHandleReaskAckV4Rank(t *testing.T) {
	e := New(Config{ClientName: "reask-v4", ListenPort: 4662, Logger: testLogger()})
	h := hash.Sum([]byte("reask-v4"))
	d := &Download{Hash: h, State: DownloadDownloading}
	e.downloads[h] = d
	addr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 5555}
	e.pendingReasks[addr.String()] = pendingReask{hash: h, udpVer: 4}
	p := &wire.Packet{Protocol: wire.ProtocolEMule, Opcode: ed2k.OpReaskAck, Payload: []byte{0, 0, 7, 0}}
	e.handleReaskAck(p, addr)
	d.mu.RLock()
	rank := d.QueueRank
	d.mu.RUnlock()
	if rank != 7 {
		t.Fatalf("rank = %d, want 7", rank)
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
	if body[0] != 4 {
		t.Fatalf("version = %d", body[0])
	}
	if count := binary.LittleEndian.Uint16(body[17:19]); count != 1 {
		t.Fatalf("count = %d, want 1 (source without user hash must be omitted)", count)
	}
	if len(body) != 19+29 {
		t.Fatalf("SX2 v4 body length = %d, want %d", len(body), 19+29)
	}
	var got hash.Hash
	copy(got[:], body[31:47])
	if got != user {
		t.Fatalf("user hash = %s, want %s", got, user)
	}
}
