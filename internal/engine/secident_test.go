package engine

import (
	"context"
	"net"
	"testing"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/hash"
	"mulez/internal/identity"
	"mulez/internal/wire"
)

func TestSecureIdentHelloAdvertised(t *testing.T) {
	e := testServerEngine(t)
	if e.helloMiscOptions1() == 0 {
		t.Fatal("engine did not advertise secure identification")
	}
	version := secureIdentVersionFromTags(e.helloTags())
	if version == 0 {
		t.Fatalf("hello tags secure ident version = %d", version)
	}
	if secureIdentVersionFromTags(nil) != 0 {
		t.Fatal("empty tags should not advertise secure ident")
	}
}

func TestSUIPacketRoundTripPayloads(t *testing.T) {
	st := ed2k.SecIdentState{State: byte(2), Challenge: 0x11223344}
	parsed, err := ed2k.ParseSecIdentState(st.Marshal())
	if err != nil || parsed.State != 2 || parsed.Challenge != 0x11223344 {
		t.Fatalf("state = %+v err=%v", parsed, err)
	}
	key := []byte{1, 2, 3, 4}
	raw, err := (ed2k.PublicKey{Key: key}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	pk, err := ed2k.ParsePublicKey(raw)
	if err != nil || len(pk.Key) != 4 {
		t.Fatalf("public key = %+v err=%v", pk, err)
	}
	sig, err := (ed2k.Signature{Signature: key, IPKind: 20}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	ps, err := ed2k.ParseSignature(sig)
	if err != nil || ps.IPKind != 20 || len(ps.Signature) != 4 {
		t.Fatalf("signature = %+v err=%v", ps, err)
	}
}

func TestHandleSUIPacketAnswersState(t *testing.T) {
	e := testServerEngine(t)
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	sess := &suiSession{conn: server, peerUser: hash.Sum([]byte("u")), peerIP: "1.2.3.4", peerSupport: 3}
	e.suiMu.Lock()
	e.suiSessions[server] = sess
	e.suiMu.Unlock()

	done := make(chan struct{})
	go func() {
		defer close(done)
		// Read OP_PUBLICKEY sent in response to state 2.
		_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
		p, err := wire.ReadTCP(client)
		if err != nil {
			t.Errorf("read reply: %v", err)
			return
		}
		if p.Protocol != wire.ProtocolEMule || p.Opcode != ed2k.OpPublicKey {
			t.Errorf("reply proto=%x op=%x", p.Protocol, p.Opcode)
			return
		}
		if _, err := ed2k.ParsePublicKey(p.Payload); err != nil {
			t.Errorf("parse public key: %v", err)
		}
	}()
	payload := (ed2k.SecIdentState{State: byte(2), Challenge: 77}).Marshal()
	if !e.handleSUIPacket(server, &wire.Packet{Protocol: wire.ProtocolEMule, Opcode: ed2k.OpSecIdentState, Payload: payload}) {
		t.Fatal("state packet not handled")
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for SUI reply")
	}
}

func TestDownloadPriorityScheduling(t *testing.T) {
	e := testServerEngine(t)
	ctx := context.Background()
	h := hash.Sum([]byte("priority"))
	snap, err := e.AddDownloadNetwork(ctx, h, 200000, "priority.bin", e.cfg.DownloadDir, "eD2k")
	if err != nil {
		t.Fatal(err)
	}
	if snap.Priority != "normal" {
		t.Fatalf("default priority = %q", snap.Priority)
	}
	d := e.findDownload(h)
	d.mu.RLock()
	normalMax := e.maxWorkersFor(d)
	d.mu.RUnlock()
	snap, err = e.SetDownloadPriority(h, "Alta")
	if err != nil || snap.Priority != "high" {
		t.Fatalf("set high = %+v err=%v", snap, err)
	}
	d.mu.RLock()
	highMax := e.maxWorkersFor(d)
	d.mu.RUnlock()
	if highMax <= normalMax {
		t.Fatalf("high workers %d <= normal %d", highMax, normalMax)
	}
	if _, err := e.SetDownloadPriority(h, "low"); err != nil {
		t.Fatal(err)
	}
	d.mu.RLock()
	lowMax := e.maxWorkersFor(d)
	d.mu.RUnlock()
	if lowMax > normalMax {
		t.Fatalf("low workers %d > normal %d", lowMax, normalMax)
	}
}

func TestSUIHandshakeBetweenEngines(t *testing.T) {
	e1 := testServerEngine(t)
	e2 := testServerEngine(t)
	if e1.identityKey == nil || e2.identityKey == nil {
		t.Fatal("missing identity keys")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, _ := ln.Accept()
		accepted <- c
	}()
	c1, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	c2 := <-accepted
	defer c1.Close()
	defer c2.Close()
	u1 := hash.Sum([]byte("engine-1"))
	u2 := hash.Sum([]byte("engine-2"))
	e1.suiMu.Lock()
	e1.suiSessions[c1] = &suiSession{conn: c1, peerUser: u2, peerIP: "127.0.0.1", peerSupport: 3, challenge: 111}
	e1.suiMu.Unlock()
	e2.suiMu.Lock()
	e2.suiSessions[c2] = &suiSession{conn: c2, peerUser: u1, peerIP: "127.0.0.1", peerSupport: 3, challenge: 222}
	e2.suiMu.Unlock()
	pump := func(e *Engine, conn net.Conn) {
		for {
			p, err := readPacketTimeout(conn, 2*time.Second)
			if err != nil {
				return
			}
			e.handleSUIPacket(conn, p)
		}
	}
	go pump(e1, c1)
	go pump(e2, c2)
	if err := sendPeer(c1, wire.ProtocolEMule, ed2k.OpSecIdentState, (ed2k.SecIdentState{State: 2, Challenge: 111}).Marshal()); err != nil {
		t.Fatal(err)
	}
	if err := sendPeer(c2, wire.ProtocolEMule, ed2k.OpSecIdentState, (ed2k.SecIdentState{State: 2, Challenge: 222}).Marshal()); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if e1.credits.TrustOf(u2, "127.0.0.1") == identity.TrustIdentified &&
			e2.credits.TrustOf(u1, "127.0.0.1") == identity.TrustIdentified {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("SUI did not verify: e1=%v e2=%v", e1.credits.TrustOf(u2, "127.0.0.1"), e2.credits.TrustOf(u1, "127.0.0.1"))
}

func TestSecureIdentVersionFromClassicCompactTag(t *testing.T) {
	tags := []wire.Tag{{Type: wire.TagUint32, Name: string([]byte{ed2k.TagClientMisc1}), Uint: uint64(3 << 16)}}
	if got := secureIdentVersionFromTags(tags); got != 3 {
		t.Fatalf("secure ident version = %d", got)
	}
}

func TestHelloAdvertisesUDPReaskV4(t *testing.T) {
	e := testServerEngine(t)
	tags := e.helloTags()
	if got := peerUDPVersion(tags); got != 4 {
		t.Fatalf("hello UDP reask version = %d, want 4", got)
	}
	if got := peerUDPPort(tags); got != e.cfg.UDPPort {
		t.Fatalf("hello UDP port = %d, want %d", got, e.cfg.UDPPort)
	}
}

func TestSendHelloAdvertisesSUIAndUDPPort(t *testing.T) {
	e := testServerEngine(t)
	e.cfg.UDPPort = 12003
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	done := make(chan error, 1)
	go func() { done <- e.sendHello(server) }()
	_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
	p, err := wire.ReadTCP(client)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if p.Opcode != ed2k.OpHello {
		t.Fatalf("opcode=%#x", p.Opcode)
	}
	hello, err := ed2k.ParseHello(p.Payload)
	if err != nil {
		t.Fatal(err)
	}
	if secureIdentVersionFromTags(hello.Tags) == 0 {
		t.Fatal("outgoing hello does not advertise SUI")
	}
	if got := tagUint(hello.Tags, ed2k.TagClientUDPPorts); got != 12003 {
		t.Fatalf("UDP port tag = %d", got)
	}
}

func TestCreditsSnapshotAndFriend(t *testing.T) {
	e := testServerEngine(t)
	peer := hash.Sum([]byte("credit-peer"))
	e.credits.SetFriend(peer, true, time.Now())
	key, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	e.credits.OnIdentified(peer, "1.2.3.4", key.PublicKey(), time.Now())
	e.credits.OnTransferred(peer, "1.2.3.4", 0, 4_000_000)
	seen := e.Credits()
	if seen.PublicKeyFingerprint == "" {
		t.Fatal("missing local SUI fingerprint")
	}
	if len(seen.Peers) != 1 || !seen.Peers[0].Friend || !seen.Peers[0].Identified || seen.Peers[0].QueueFactor <= 10 {
		t.Fatalf("credits snapshot = %+v", seen)
	}
	if err := e.SetCreditFriend(peer, false); err != nil {
		t.Fatal(err)
	}
	if e.Credits().FriendCount != 0 {
		t.Fatal("friend was not removed")
	}
}
