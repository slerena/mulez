package engine

import (
	"bytes"
	"encoding/binary"
	"net"
	"strconv"

	"mulez/internal/ed2k"
	"mulez/internal/hash"
)

// buildSourceExchangeAnswer builds an OP_ANSWERSOURCES/SOURCES2 payload from
// the sources known for a download. SX1 entries are 12 bytes; SX2 entries add
// the source user hash.
func (e *Engine) buildSourceExchangeAnswer(h hash.Hash, sx2 bool) ([]byte, bool) {
	d := e.findDownload(h)
	if d == nil {
		return nil, false
	}
	d.mu.RLock()
	addrs := append([]string(nil), d.Sources...)
	d.mu.RUnlock()

	type source struct {
		id   uint32
		port uint16
		hash hash.Hash
	}
	seen := make(map[string]bool)
	sources := make([]source, 0, len(addrs))
	for _, addr := range addrs {
		if seen[addr] {
			continue
		}
		seen[addr] = true
		host, portStr, err := net.SplitHostPort(addr)
		if err != nil {
			continue
		}
		ip := net.ParseIP(host).To4()
		if ip == nil {
			continue
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port <= 0 || port > 65535 || port == 53 {
			continue
		}
		id := ed2k.HighIDFromIP(ip)
		if ed2k.IsLowID(id) {
			continue
		}
		userHash := e.peerHash(addr)
		if sx2 && userHash.IsZero() {
			continue
		}
		sources = append(sources, source{id: id, port: uint16(port), hash: userHash})
		if len(sources) >= 100 {
			break
		}
	}
	if len(sources) == 0 {
		return nil, false
	}

	var b bytes.Buffer
	if sx2 {
		b.WriteByte(4) // SourceExchange2 version (with crypt options byte)
		b.Write(h[:])
		writeU16(&b, uint16(len(sources)))
	} else {
		b.Write(h[:])
		writeU16(&b, uint16(len(sources)))
	}
	for _, s := range sources {
		var tmp [4]byte
		binary.LittleEndian.PutUint32(tmp[:], s.id)
		b.Write(tmp[:])
		writeU16(&b, s.port)
		writeU32(&b, 0) // server IP, unknown
		writeU16(&b, 0) // server port, unknown
		if sx2 {
			b.Write(s.hash[:])
			b.WriteByte(0) // crypt options: plain only
		}
	}
	return b.Bytes(), true
}

// handleSourceExchangeAnswer consumes sources volunteered by a peer.
func (e *Engine) handleSourceExchangeAnswer(payload []byte, sx2 bool) {
	if len(payload) < 18 {
		return
	}
	var h hash.Hash
	off := 16
	version := byte(0)
	if sx2 {
		if len(payload) < 19 {
			return
		}
		version = payload[0]
		copy(h[:], payload[1:17])
		off = 19
	} else {
		copy(h[:], payload[:16])
	}
	if len(payload) < off+2 {
		return
	}
	count := int(binary.LittleEndian.Uint16(payload[off : off+2]))
	off += 2
	entrySize := 12
	if sx2 {
		entrySize = 28
		if version >= 4 {
			entrySize = 29
		}
	}
	d := e.findDownload(h)
	if d == nil {
		return
	}
	accepted := 0
	for i := 0; i < count && off+entrySize <= len(payload); i++ {
		entry := payload[off : off+entrySize]
		off += entrySize
		id := binary.LittleEndian.Uint32(entry[:4])
		port := binary.LittleEndian.Uint16(entry[4:6])
		if ed2k.IsLowID(id) || port == 0 || port == 53 {
			continue
		}
		ip := ed2k.IPFromHighID(id)
		if !validPeerIP(ip) {
			continue
		}
		addr := net.JoinHostPort(ip.String(), strconv.Itoa(int(port)))
		if sx2 && entrySize >= 28 {
			var userHash hash.Hash
			copy(userHash[:], entry[12:28])
			e.rememberPeerHash(addr, userHash)
		}
		accepted++
		e.startDownload(d, addr)
	}
	if accepted > 0 {
		e.log.Debug("source exchange sources received", "hash", h.String(), "count", accepted)
	}
}

func writeU32(b *bytes.Buffer, v uint32) {
	var tmp [4]byte
	binary.LittleEndian.PutUint32(tmp[:], v)
	b.Write(tmp[:])
}
