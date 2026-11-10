package engine

import (
	"encoding/binary"
	"net"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/hash"
	"mulez/internal/wire"
)

// uploadTicket represents one peer waiting for (or holding) an upload slot.
type uploadTicket struct {
	conn     net.Conn
	ip       string
	hash     hash.Hash
	ready    chan struct{}
	canceled bool
	active   bool
}

// acquireUploadTicket grants a slot immediately when possible. Otherwise it
// appends the peer to a FIFO queue and returns its 1-based rank.
func (e *Engine) acquireUploadTicket(c net.Conn, h hash.Hash) (*uploadTicket, uint16, bool) {
	e.mu.RLock()
	maxSlots := e.cfg.MaxUploadSlots
	perIP := e.cfg.MaxUploadsPerIP
	e.mu.RUnlock()
	if maxSlots < 1 {
		maxSlots = 8
	}
	if perIP < 1 {
		perIP = 2
	}
	ip := remoteIP(c)

	e.uploadQueueMu.Lock()
	defer e.uploadQueueMu.Unlock()
	if e.uploadActive < maxSlots && e.uploadByIP[ip] < perIP {
		e.uploadActive++
		e.uploadByIP[ip]++
		t := &uploadTicket{conn: c, ip: ip, hash: h, ready: make(chan struct{}), active: true}
		close(t.ready)
		return t, 0, true
	}
	t := &uploadTicket{conn: c, ip: ip, hash: h, ready: make(chan struct{})}
	e.uploadQueue = append(e.uploadQueue, t)
	return t, uint16(len(e.uploadQueue)), false
}

// waitUploadTicket blocks until the queue grants the slot. A bounded wait
// prevents a dead peer from occupying a queue position forever.
func (e *Engine) waitUploadTicket(t *uploadTicket) bool {
	for {
		if t == nil {
			return false
		}
		select {
		case <-t.ready:
			e.uploadQueueMu.Lock()
			canceled := t.canceled
			e.uploadQueueMu.Unlock()
			return !canceled
		case <-time.After(10 * time.Minute):
			e.cancelUploadTicket(t)
			return false
		}
	}
}

func (e *Engine) releaseUploadTicket(t *uploadTicket) {
	if t == nil {
		return
	}
	type rankUpdate struct {
		conn net.Conn
		rank uint16
	}
	var updates []rankUpdate

	e.uploadQueueMu.Lock()
	if !t.active {
		e.uploadQueueMu.Unlock()
		return
	}
	if t.active {
		t.active = false
		if e.uploadActive > 0 {
			e.uploadActive--
		}
		if e.uploadByIP[t.ip] <= 1 {
			delete(e.uploadByIP, t.ip)
		} else {
			e.uploadByIP[t.ip]--
		}
	}
	e.mu.RLock()
	perIP := e.cfg.MaxUploadsPerIP
	e.mu.RUnlock()
	if perIP < 1 {
		perIP = 2
	}
	for i, next := range e.uploadQueue {
		if next.canceled {
			e.uploadQueue = append(e.uploadQueue[:i], e.uploadQueue[i+1:]...)
			continue
		}
		if e.uploadByIP[next.ip] >= perIP {
			continue
		}
		e.uploadQueue = append(e.uploadQueue[:i], e.uploadQueue[i+1:]...)
		e.uploadActive++
		e.uploadByIP[next.ip]++
		next.active = true
		close(next.ready)
		break
	}
	for i, next := range e.uploadQueue {
		updates = append(updates, rankUpdate{conn: next.conn, rank: uint16(i + 1)})
	}
	e.uploadQueueMu.Unlock()

	for _, u := range updates {
		u := u
		go func() {
			var rank [2]byte
			binary.LittleEndian.PutUint16(rank[:], u.rank)
			_ = sendPeer(u.conn, wire.ProtocolEMule, ed2k.OpQueueRanking, rank[:])
		}()
	}
}

// cancelUploadTicket removes a waiter or releases an active slot.
func (e *Engine) cancelUploadTicket(t *uploadTicket) {
	if t == nil {
		return
	}
	e.uploadQueueMu.Lock()
	if t.active {
		e.uploadQueueMu.Unlock()
		e.releaseUploadTicket(t)
		return
	}
	if t.canceled {
		e.uploadQueueMu.Unlock()
		return
	}
	t.canceled = true
	for i, queued := range e.uploadQueue {
		if queued == t {
			e.uploadQueue = append(e.uploadQueue[:i], e.uploadQueue[i+1:]...)
			break
		}
	}
	close(t.ready)
	e.uploadQueueMu.Unlock()
}

// cancelUploadWaiters drops queued peers, optionally only for one file.
func (e *Engine) cancelUploadWaiters(match func(hash.Hash) bool) {
	e.uploadQueueMu.Lock()
	kept := e.uploadQueue[:0]
	for _, t := range e.uploadQueue {
		if match != nil && !match(t.hash) {
			kept = append(kept, t)
			continue
		}
		t.canceled = true
		close(t.ready)
	}
	e.uploadQueue = kept
	e.uploadQueueMu.Unlock()
}
