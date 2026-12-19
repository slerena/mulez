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

func TestUploadQueueReservesSlotForFriend(t *testing.T) {
	e := New(Config{ClientName: "queue-friend-test", ListenPort: 4662, MaxUploadSlots: 1, MaxUploadsPerIP: 10, Logger: testLogger()})
	e.credits = identity.NewLedger(nil)
	normal := hash.Sum([]byte("normal-peer"))
	friend := hash.Sum([]byte("friend-peer"))
	e.credits.SetFriend(friend, true, time.Now())
	a1, b1 := net.Pipe()
	a2, b2 := net.Pipe()
	defer a1.Close()
	defer b1.Close()
	defer a2.Close()
	defer b2.Close()
	h := hash.Sum([]byte("queue-friend"))
	first, _, immediate := e.acquireUploadTicket(a1, h, normal)
	if !immediate {
		t.Fatal("first normal slot should be immediate")
	}
	friendTicket, rank, immediate := e.acquireUploadTicket(a2, h, friend)
	if !immediate || rank != 0 {
		t.Fatalf("friend should use reserved slot: immediate=%v rank=%d", immediate, rank)
	}
	_ = b1
	_ = b2
	e.releaseUploadTicket(first)
	e.releaseUploadTicket(friendTicket)
}

func TestPowerShareBoost(t *testing.T) {
	e := New(Config{ClientName: "queue-power-test", ListenPort: 4662, MaxUploadSlots: 1, MaxUploadsPerIP: 10, Logger: testLogger()})
	e.powerShareEnabled.Store(true)
	rare := &Download{State: DownloadComplete, Sources: []string{"1.2.3.4:1", "1.2.3.5:1"}, Parts: make([]bool, 30)}
	common := &Download{State: DownloadComplete, Sources: make([]string, 30), Parts: make([]bool, 3)}
	rare.mu.Lock()
	rareFactor := powerShareFactorLocked(rare)
	rare.mu.Unlock()
	common.mu.Lock()
	commonFactor := powerShareFactorLocked(common)
	common.mu.Unlock()
	if rareFactor <= commonFactor || rareFactor > 2 {
		t.Fatalf("rare factor=%v common factor=%v", rareFactor, commonFactor)
	}
	u := hash.Sum([]byte("power-user"))
	e.credits = identity.NewLedger(nil)
	rareHash := hash.Sum([]byte("rare-file"))
	commonHash := hash.Sum([]byte("common-file"))
	e.downloads = map[hash.Hash]*Download{rareHash: rare, commonHash: common}
	rareScore, _ := e.uploadTicketScore(u, "1.2.3.4", rareHash)
	commonScore, _ := e.uploadTicketScore(u, "1.2.3.4", commonHash)
	if rareScore <= commonScore {
		t.Fatalf("PowerShare score rare=%v common=%v", rareScore, commonScore)
	}
}

func TestUploadTicketSliceYieldsToQueue(t *testing.T) {
	old := uploadSlotSlice
	uploadSlotSlice = 10 * time.Millisecond
	defer func() { uploadSlotSlice = old }()
	e := New(Config{ClientName: "queue-slice-test", ListenPort: 4662, MaxUploadSlots: 1, MaxUploadsPerIP: 10, Logger: testLogger()})
	a1, b1 := net.Pipe()
	a2, b2 := net.Pipe()
	defer a1.Close()
	defer b1.Close()
	defer a2.Close()
	defer b2.Close()
	h := hash.Sum([]byte("queue-slice"))
	first, _, immediate := e.acquireUploadTicket(a1, h)
	if !immediate {
		t.Fatal("first slot should be immediate")
	}
	second, _, immediate := e.acquireUploadTicket(a2, h)
	if immediate {
		t.Fatal("second ticket must wait")
	}
	if e.uploadTicketExpired(first) {
		t.Fatal("ticket expired before its slice")
	}
	time.Sleep(20 * time.Millisecond)
	if !e.uploadTicketExpired(first) {
		t.Fatal("active ticket did not expire with a waiter queued")
	}
	e.releaseUploadTicket(first)
	if !e.waitUploadTicket(second) {
		t.Fatal("queued peer was not promoted")
	}
	if e.uploadTicketExpired(second) {
		t.Fatal("freshly promoted ticket should not be expired")
	}
	e.releaseUploadTicket(second)
}
