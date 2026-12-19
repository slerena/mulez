package engine

import (
	"encoding/binary"
	"net"
	"sort"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/hash"
	"mulez/internal/wire"
)

// uploadTicket represents one peer waiting for (or holding) an upload slot.
type uploadTicket struct {
	conn     net.Conn
	ip       string
	user     hash.Hash
	hash     hash.Hash
	score    float64
	seq      uint64
	ready    chan struct{}
	canceled bool
	active   bool
}

func (e *Engine) uploadTicketScore(user hash.Hash, ip string, h hash.Hash) float64 {
	ratio := 1.0
	if e.credits != nil {
		ratio = e.credits.Ratio(user, ip)
	}
	fileFactor := 1.0
	if d := e.findDownload(h); d != nil {
		d.mu.RLock()
		switch normalizePriority(d.Priority) {
		case "high":
			fileFactor = 1.5
		case "low":
			fileFactor = 0.75
		}
		d.mu.RUnlock()
	}
	return ratio * fileFactor
}

func (e *Engine) uploadRankLocked(t *uploadTicket) uint16 {
	rank := uint16(1)
	for _, q := range e.uploadQueue {
		if q == t || q.canceled {
			continue
		}
		if q.score > t.score || (q.score == t.score && q.seq < t.seq) {
			rank++
		}
	}
	return rank
}

// acquireUploadTicket grants a slot immediately when possible. Otherwise it
// queues the peer ordered by credits and file priority and returns its rank.
func (e *Engine) acquireUploadTicket(c net.Conn, h hash.Hash, users ...hash.Hash) (*uploadTicket, uint16, bool) {
	var user hash.Hash
	if len(users) > 0 {
		user = users[0]
	}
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
	score := e.uploadTicketScore(user, ip, h)

	e.uploadQueueMu.Lock()
	defer e.uploadQueueMu.Unlock()
	e.uploadSeq++
	seq := e.uploadSeq
	if e.uploadActive < maxSlots && e.uploadByIP[ip] < perIP {
		e.uploadActive++
		e.uploadByIP[ip]++
		t := &uploadTicket{conn: c, ip: ip, user: user, hash: h, score: score, seq: seq, ready: make(chan struct{}), active: true}
		close(t.ready)
		return t, 0, true
	}
	if len(e.uploadQueue) >= 5000 {
		return nil, 0, false
	}
	t := &uploadTicket{conn: c, ip: ip, user: user, hash: h, score: score, seq: seq, ready: make(chan struct{})}
	e.uploadQueue = append(e.uploadQueue, t)
	return t, e.uploadRankLocked(t), false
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
	kept := e.uploadQueue[:0]
	for _, next := range e.uploadQueue {
		if !next.canceled {
			kept = append(kept, next)
		}
	}
	e.uploadQueue = kept
	bestIdx := -1
	for i, next := range e.uploadQueue {
		if e.uploadByIP[next.ip] >= perIP {
			continue
		}
		if bestIdx < 0 || next.score > e.uploadQueue[bestIdx].score ||
			(next.score == e.uploadQueue[bestIdx].score && next.seq < e.uploadQueue[bestIdx].seq) {
			bestIdx = i
		}
	}
	if bestIdx >= 0 {
		next := e.uploadQueue[bestIdx]
		e.uploadQueue = append(e.uploadQueue[:bestIdx], e.uploadQueue[bestIdx+1:]...)
		e.uploadActive++
		e.uploadByIP[next.ip]++
		next.active = true
		close(next.ready)
	}
	ordered := append([]*uploadTicket(nil), e.uploadQueue...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].score != ordered[j].score {
			return ordered[i].score > ordered[j].score
		}
		return ordered[i].seq < ordered[j].seq
	})
	for i, next := range ordered {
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
