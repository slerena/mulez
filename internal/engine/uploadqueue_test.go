package engine

import (
	"net"
	"testing"

	"mulez/internal/hash"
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
