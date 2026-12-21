package engine

import (
	"bytes"
	"crypto/md5"
	"crypto/rc4"
	"encoding/binary"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mulez/internal/hash"
	"mulez/internal/wire"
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

func testNodesFile(t *testing.T, ip [4]byte) []byte {
	t.Helper()
	data := make([]byte, 12+34)
	binary.LittleEndian.PutUint32(data[4:8], 2)
	binary.LittleEndian.PutUint32(data[8:12], 1)
	data[12+16], data[12+17], data[12+18], data[12+19] = ip[3], ip[2], ip[1], ip[0]
	binary.LittleEndian.PutUint16(data[12+20:12+22], 4672)
	binary.LittleEndian.PutUint16(data[12+22:12+24], 4662)
	data[12+24] = 8
	return data
}

func TestLoadNodesRefreshesStaleFile(t *testing.T) {
	fresh := testNodesFile(t, [4]byte{2, 154, 87, 66})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(fresh)
	}))
	defer srv.Close()
	oldURL := nodesURL
	nodesURL = srv.URL
	defer func() { nodesURL = oldURL }()

	dir := t.TempDir()
	path := filepath.Join(dir, "nodes.dat")
	if err := os.WriteFile(path, testNodesFile(t, [4]byte{1, 2, 3, 4}), 0o644); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-72 * time.Hour)
	if err := os.Chtimes(path, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	e := New(Config{ClientName: "nodes-refresh", ListenPort: 4662, Logger: testLogger()})
	k := &kadNode{e: e, id: hash.Sum([]byte("self")), contacts: make(map[string]kadContact), nodesPath: path}
	if err := k.loadNodes(false); err != nil {
		t.Fatal(err)
	}
	k.mu.RLock()
	foundFresh := false
	for _, c := range k.contacts {
		if c.IP.Equal(net.ParseIP("2.154.87.66")) {
			foundFresh = true
		}
		if c.IP.Equal(net.ParseIP("1.2.3.4")) {
			t.Fatal("stale local contact survived after refresh")
		}
	}
	k.mu.RUnlock()
	if !foundFresh {
		t.Fatal("fresh nodes.dat contact was not loaded")
	}
	info, err := os.Stat(path)
	if err != nil || time.Since(info.ModTime()) > time.Hour {
		t.Fatalf("nodes.dat was not refreshed on disk: %v", err)
	}
}

func TestKadSnapshotKeepsLastSeenAndDropsStale(t *testing.T) {
	k := &kadNode{id: hash.Sum([]byte("self")), contacts: make(map[string]kadContact)}
	fresh := kadContact{
		ID: hash.Sum([]byte("fresh")), IP: net.ParseIP("2.154.87.66"),
		UDPPort: 4672, TCPPort: 4662, Version: 8, LastSeen: time.Now().Add(-time.Hour),
	}
	stale := kadContact{
		ID: hash.Sum([]byte("stale")), IP: net.ParseIP("2.154.87.67"),
		UDPPort: 4672, TCPPort: 4662, Version: 8, LastSeen: time.Now().Add(-72 * time.Hour),
	}
	k.addContact(fresh)
	k.addContact(stale)
	snap := k.snapshotContacts()
	if len(snap) != 1 || snap[0].IP != "2.154.87.66" || snap[0].LastSeen.IsZero() {
		t.Fatalf("snapshot = %+v", snap)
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

func TestKadObfuscatedPacketRoundTrip(t *testing.T) {
	target := hash.Sum([]byte("kad-target"))
	wanted := []byte{0xE4, kadSearchKey, 1, 2, 3, 4}
	raw, err := buildKadObfuscated(target, kadSearchKey, wanted[2:], 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if raw[0]&0x03 != 0 {
		t.Fatalf("unexpected key marker: %02x", raw[0])
	}
	keyData := make([]byte, 18)
	copy(keyData[:16], target[:])
	copy(keyData[16:], raw[1:3])
	sum := md5.Sum(keyData)
	cipher, err := rc4.NewCipher(sum[:])
	if err != nil {
		t.Fatal(err)
	}
	header := make([]byte, 13)
	cipher.XORKeyStream(header, raw[3:16])
	if binary.LittleEndian.Uint32(header[0:4]) != 0x395F2EC1 {
		t.Fatalf("bad magic: %x", header[0:4])
	}
	if header[4] != 0 {
		t.Fatalf("bad padding: %d", header[4])
	}
	body := make([]byte, len(raw)-16)
	cipher.XORKeyStream(body, raw[16:])
	if !bytes.Equal(body, wanted) {
		t.Fatalf("body = %x, want %x", body, wanted)
	}
	if body[0] != wire.ProtocolKad || body[1] != kadSearchKey {
		t.Fatalf("bad header: %x", body[:2])
	}
}

func TestKadWireHash(t *testing.T) {
	got := kadWireHash(hash.Sum([]byte("music")))
	want := [16]byte{0xde, 0x3f, 0x05, 0x92, 0x94, 0xee, 0xfd, 0x2d, 0xac, 0x19, 0x9a, 0x80, 0x09, 0x44, 0xc9, 0x5a}
	if got != want {
		t.Fatalf("wire hash = %x, want %x", got, want)
	}
	if kadWireHash(got) != hash.Sum([]byte("music")) {
		t.Fatal("hash conversion is not reversible")
	}
}

func TestKadBucketCap(t *testing.T) {
	k := &kadNode{id: hash.Hash{}, contacts: make(map[string]kadContact)}
	for i := 0; i < kadBucketSize+5; i++ {
		var id hash.Hash
		id[0] = 0x80 // first differing bit => bucket 0
		id[15] = byte(i + 1)
		k.addContact(kadContact{
			ID: id, IP: net.IPv4(10, 0, byte(i/255), byte(i%255+1)),
			UDPPort: uint16(4000 + i), TCPPort: uint16(4000 + i), Version: 8,
		})
	}
	if len(k.contacts) > kadBucketSize {
		t.Fatalf("bucket grew to %d, cap is %d", len(k.contacts), kadBucketSize)
	}
	if len(k.contacts) != kadBucketSize {
		t.Fatalf("contacts = %d, want %d", len(k.contacts), kadBucketSize)
	}
}

func TestKadSourceIPEndian(t *testing.T) {
	// TAG_SOURCEIP for 192.0.2.10: network-order value as carried in a
	// little-endian Kad tag.
	tag := wire.NewTagUint32(0, 0x0A0200C0)
	got := ipFromKadTag(tag)
	want := net.ParseIP("192.0.2.10")
	if !got.Equal(want) {
		t.Fatalf("ip = %s, want %s", got, want)
	}
}

func TestDecryptKadObfuscated(t *testing.T) {
	id := hash.Sum([]byte("our-kad-id"))
	payload := []byte{1, 2, 3, 4}
	raw, err := buildKadObfuscated(id, kadPing, payload, 0, 12345)
	if err != nil {
		t.Fatal(err)
	}
	p, senderKey, _, ok := decryptKadObfuscated(raw, id, 0)
	if !ok {
		t.Fatal("could not decrypt")
	}
	if senderKey != 12345 || p.Opcode != kadPing || !bytes.Equal(p.Payload, payload) {
		t.Fatalf("got op=%#x key=%d payload=%x", p.Opcode, senderKey, p.Payload)
	}
}

func TestKadVerifyKeyStable(t *testing.T) {
	ip := net.ParseIP("192.0.2.10")
	a := kadVerifyKey(12345, ip)
	b := kadVerifyKey(12345, ip)
	c := kadVerifyKey(12345, net.ParseIP("192.0.2.11"))
	if a == 0 || a != b || a == c {
		t.Fatalf("keys a=%d b=%d c=%d", a, b, c)
	}
}

func TestKadDistanceUsesInternalOrder(t *testing.T) {
	// File hash 4BB8... and node 4BB0... are close in Kad internal order.
	target := kadWireHash(hash.Sum([]byte("x")))
	// overwrite with the known pair in wire form
	target = kadWireHash([16]byte{0x4B, 0xB8, 0x7A, 0xA8, 0xE0, 0x3C, 0x08, 0xB3, 0xB5, 0x63, 0x8F, 0x9B, 0x42, 0x9A, 0x86, 0xD2})
	near := kadWireHash([16]byte{0x4B, 0xB0, 0xCE, 0xDB, 0x46, 0x82, 0x4E, 0x6B, 0x4D, 0x0C, 0x7A, 0xB2, 0xEA, 0x4E, 0x11, 0xAA})
	far := kadWireHash([16]byte{0xFF, 0x00, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	if !kadDistanceLess(near, far, target) {
		t.Fatal("near contact should sort before far contact")
	}
}

func TestKadSourceResponseParser(t *testing.T) {
	file := hash.Sum([]byte("source-target"))
	target := kadWireHash(file)
	user := hash.Sum([]byte("source-user"))
	srcIP := net.ParseIP("192.0.2.10")
	tags := []wire.Tag{
		wire.NewTagUint8(0xFF, 1),
		wire.NewTagUint32(0xFE, 0x0A0200C0), // network-order IP, as Kad sends it
		wire.NewTagUint16(0xFD, 4662),
		wire.NewTagUint16(0xFC, 4672),
	}
	var body bytes.Buffer
	body.Write(target[:])
	var count [2]byte
	binary.LittleEndian.PutUint16(count[:], 1)
	body.Write(count[:])
	body.Write(user[:])
	body.WriteByte(byte(len(tags)))
	for _, tag := range tags {
		raw, err := tag.MarshalKad()
		if err != nil {
			t.Fatal(err)
		}
		body.Write(raw)
	}
	var payload bytes.Buffer
	payload.Write(make([]byte, 16)) // sender ID
	payload.Write(body.Bytes())

	e := New(Config{ClientName: "source-parser", ListenPort: 4662, Logger: testLogger()})
	d := &Download{Hash: file, Size: 100, Sources: []string{}, State: DownloadQueued}
	e.downloads[file] = d
	e.downloadOrder = []hash.Hash{file}
	k := &kadNode{e: e, id: hash.Sum([]byte("self")), searches: map[hash.Hash]kadSearch{
		target: {kind: kadKindSource, size: 100, sent: map[string]bool{}},
	}}
	k.handleSearchRes(payload.Bytes(), true)
	d.mu.RLock()
	defer d.mu.RUnlock()
	if len(d.Sources) != 1 || d.Sources[0] != net.JoinHostPort(srcIP.String(), "4662") {
		t.Fatalf("sources = %v", d.Sources)
	}
}

func TestSourceSearchUsesKindNotOpcode(t *testing.T) {
	if kadKindSource == kadSearchSource {
		t.Fatal("source search must use the search kind enum, not the wire opcode")
	}
}
