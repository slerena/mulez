package engine

import (
	"net"
	"testing"
	"time"

	"mulez/internal/hash"
	"mulez/internal/identity"
)

func TestUploadQueueRanksAndPromotes(t *testing.T) {
	e := New(Config{ClientName: "queue-test", ListenPort: 4662, MaxUploadSlots: 1, MaxUploadsPerIP: 2, Logger: testLogger()})
	a1, b1 := net.Pipe()
	a2, b2 := net.Pipe()
	defer a1.Close()
	defer b1.Close()
	defer a2.Close()
	defer b2.Close()
	h := hash.Sum([]byte("queue"))

	first, _, immediate := e.acquireUploadTicket(a1, h)
	if !immediate {
		t.Fatal("first slot should be immediate")
	}
	second, rank, immediate := e.acquireUploadTicket(a2, h)
	if immediate || rank != 1 {
		t.Fatalf("second ticket immediate=%v rank=%d", immediate, rank)
	}

	e.releaseUploadTicket(first)
	if !e.waitUploadTicket(second) {
		t.Fatal("second ticket was not promoted")
	}
	e.releaseUploadTicket(second)
}

func TestUploadQueueHonoursPerIPLimit(t *testing.T) {
	e := New(Config{ClientName: "queue-ip-test", ListenPort: 4662, MaxUploadSlots: 4, MaxUploadsPerIP: 1, Logger: testLogger()})
	a1, b1 := net.Pipe()
	a2, b2 := net.Pipe()
	defer a1.Close()
	defer b1.Close()
	defer a2.Close()
	defer b2.Close()
	h := hash.Sum([]byte("queue-ip"))

	first, _, immediate := e.acquireUploadTicket(a1, h)
	if !immediate {
		t.Fatal("first slot should be immediate")
	}
	second, rank, immediate := e.acquireUploadTicket(a2, h)
	if immediate || rank != 1 {
		t.Fatalf("per-IP limit not applied: immediate=%v rank=%d", immediate, rank)
	}
	e.releaseUploadTicket(first)
	if !e.waitUploadTicket(second) {
		t.Fatal("second ticket was not promoted after slot release")
	}
	e.releaseUploadTicket(second)
}

func TestUploadQueuePrefersHigherCredits(t *testing.T) {
	e := New(Config{ClientName: "queue-credit-test", ListenPort: 4662, MaxUploadSlots: 1, MaxUploadsPerIP: 10, Logger: testLogger()})
	e.credits = identity.NewLedger(nil)
	good := hash.Sum([]byte("good-peer"))
	bad := hash.Sum([]byte("bad-peer"))
	e.credits.OnHello(good, time.Now())
	e.credits.OnHello(bad, time.Now())
	e.credits.OnTransferred(good, "pipe", 0, 20_000_000)
	a1, b1 := net.Pipe()
	a2, b2 := net.Pipe()
	a3, b3 := net.Pipe()
	defer a1.Close()
	defer b1.Close()
	defer a2.Close()
	defer b2.Close()
	defer a3.Close()
	defer b3.Close()
	h := hash.Sum([]byte("queue-credit"))
	first, _, immediate := e.acquireUploadTicket(a1, h, bad)
	if !immediate {
		t.Fatal("first slot should be immediate")
	}
	_ = b1
	low, _, blocked := e.acquireUploadTicket(a2, h, bad)
	if blocked {
		t.Fatal("low peer should wait")
	}
	high, _, blocked := e.acquireUploadTicket(a3, h, good)
	if blocked {
		t.Fatal("high peer should wait")
	}
	_ = b2
	_ = b3
	e.releaseUploadTicket(first)
	if !e.waitUploadTicket(high) {
		t.Fatal("peer with better credits should be promoted first")
	}
	e.releaseUploadTicket(high)
	if !e.waitUploadTicket(low) {
		t.Fatal("remaining peer was not promoted")
	}
	e.releaseUploadTicket(low)
}
