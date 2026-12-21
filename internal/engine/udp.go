package engine

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/hash"
	"mulez/internal/store"
	"mulez/internal/wire"
)

func (e *Engine) udpLoop(conn *net.UDPConn) {
	buf := make([]byte, 64*1024)
	for {
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			e.log.Debug("udp read failed", "err", err)
			continue
		}
		if n >= 16 && buf[0] != wire.ProtocolED2K && buf[0] != wire.ProtocolEMule && buf[0] != wire.ProtocolKad && buf[0] != wire.ProtocolKadPacked && buf[0] != wire.ProtocolPacked {
			if e.handleKadEncrypted(buf[:n], addr) {
				continue
			}
		}
		p, err := wire.ParseUDP(buf[:n])
		if err != nil {
			e.RecordEvent("protocol", "warn", "Datagrama UDP inválido", fmt.Sprintf("Desde: %s\nBytes: %d\nError: %v", addr.String(), n, err))
			continue
		}
		if len(p.Payload) == 0 {
			continue
		}
		switch p.Protocol {
		case wire.ProtocolEMule:
			e.handlePeerUDP(p, addr)
		case wire.ProtocolED2K:
			e.handleServerUDP(p, addr)
		case wire.ProtocolKad, wire.ProtocolKadPacked:
			e.handleKadDatagram(p, addr)
		}
	}
}

func (e *Engine) handlePeerUDP(p *wire.Packet, addr *net.UDPAddr) {
	switch p.Opcode {
	case ed2k.OpReaskFilePing:
		if len(p.Payload) < 16 {
			return
		}
		var h hash.Hash
		copy(h[:], p.Payload[:16])
		d := e.findCompleted(h)
		if d == nil {
			_ = e.sendUDP(addr, wire.ProtocolEMule, ed2k.OpFileNotFound, nil)
			return
		}
		// UDP reask v4 reply: complete-file part status (uint16 0) followed
		// by the queue rank (uint16 1).
		payload := []byte{0, 0, 1, 0}
		_ = e.sendUDP(addr, wire.ProtocolEMule, ed2k.OpReaskAck, payload)

	case ed2k.OpReaskAck:
		e.handleReaskAck(p, addr)

	case ed2k.OpFileNotFound, ed2k.OpQueueFull:
		e.mu.Lock()
		delete(e.pendingReasks, addr.String())
		e.mu.Unlock()
		e.log.Debug("peer UDP queue response", "opcode", fmt.Sprintf("0x%02X", p.Opcode), "from", addr.String())

	case ed2k.OpPortTest:
		_ = e.sendUDP(addr, wire.ProtocolEMule, ed2k.OpPortTest, nil)
	}
}

func (e *Engine) handleReaskAck(p *wire.Packet, addr *net.UDPAddr) {
	e.mu.Lock()
	pr, ok := e.pendingReasks[addr.String()]
	if ok {
		delete(e.pendingReasks, addr.String())
	}
	e.mu.Unlock()
	if !ok {
		return
	}
	d := e.findDownload(pr.hash)
	if d == nil || len(p.Payload) < 2 {
		return
	}
	rankOffset := 0
	if pr.udpVer > 3 {
		// UDP version 4 prepends the uploader's part status before the rank.
		parts := binary.LittleEndian.Uint16(p.Payload[:2])
		off := 2
		if parts > 0 {
			off += (int(parts) + 7) / 8
		}
		if off+2 <= len(p.Payload) {
			rankOffset = off
		}
	}
	if rankOffset+2 > len(p.Payload) {
		return
	}
	rank := binary.LittleEndian.Uint16(p.Payload[rankOffset : rankOffset+2])
	d.mu.Lock()
	d.QueueRank = rank
	if d.State != DownloadDownloading && d.State != DownloadComplete {
		d.State = DownloadQueuedPeer
	}
	d.mu.Unlock()
	e.emitDownloads()
}

func (e *Engine) sendReask(d *Download, peer string, udpPort uint16, udpVer uint8) {
	d.mu.RLock()
	h := d.Hash
	parts := append([]bool(nil), d.Parts...)
	d.mu.RUnlock()
	if peer == "" || udpPort == 0 {
		return
	}
	host, _, err := net.SplitHostPort(peer)
	if err != nil {
		return
	}
	dst, err := net.ResolveUDPAddr("udp4", net.JoinHostPort(host, fmt.Sprintf("%d", udpPort)))
	if err != nil {
		return
	}
	payload := buildReaskPayload(h, parts, udpVer)
	e.mu.Lock()
	if len(e.pendingReasks) > 4096 {
		e.pendingReasks = make(map[string]pendingReask)
	}
	e.pendingReasks[dst.String()] = pendingReask{hash: h, udpVer: udpVer}
	e.mu.Unlock()
	if err := e.sendUDP(dst, wire.ProtocolEMule, ed2k.OpReaskFilePing, payload); err != nil {
		e.log.Debug("reask send failed", "peer", dst.String(), "err", err)
		return
	}
	e.log.Debug("UDP reask sent", "hash", h.String(), "peer", dst.String())
}

func buildReaskPayload(h hash.Hash, parts []bool, udpVer uint8) []byte {
	var b bytes.Buffer
	b.Write(h[:])
	if udpVer > 3 {
		writeU16(&b, uint16(len(parts)))
		bits := make([]byte, (len(parts)+7)/8)
		for i, ok := range parts {
			if ok {
				bits[i/8] |= 1 << uint(i%8)
			}
		}
		b.Write(bits)
	}
	if udpVer > 2 {
		writeU16(&b, 0) // complete sources count
	}
	return b.Bytes()
}

func (e *Engine) sendUDP(addr *net.UDPAddr, protocol, opcode byte, payload []byte) error {
	p := &wire.Packet{Protocol: protocol, Opcode: opcode, Payload: payload}
	raw, err := p.MarshalUDP()
	if err != nil {
		return err
	}
	return e.sendUDPRaw(addr, raw)
}

func (e *Engine) sendUDPRaw(addr *net.UDPAddr, raw []byte) error {
	e.mu.RLock()
	conn := e.udpConn
	e.mu.RUnlock()
	if conn == nil {
		return errors.New("udp socket is not available")
	}
	conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := conn.WriteToUDP(raw, addr)
	return err
}

func writeU16(b *bytes.Buffer, v uint16) {
	var tmp [2]byte
	binary.LittleEndian.PutUint16(tmp[:], v)
	b.Write(tmp[:])
}

func (e *Engine) handleServerUDP(p *wire.Packet, addr *net.UDPAddr) {
	switch p.Opcode {
	case ed2k.OpGlobSearchRes:
		r, err := ed2k.ParseSearchResultOne(p.Payload)
		if err != nil {
			e.log.Debug("bad UDP search result", "from", addr.String(), "err", err)
			return
		}
		e.onSearchResultsFor(e.currentED2KSearchID(), []SearchResult{searchResultFromED2K(*r)})
	case ed2k.OpGlobFoundSource:
		f, err := ed2k.ParseFoundSources(p.Payload)
		if err != nil {
			e.log.Debug("bad UDP sources", "from", addr.String(), "err", err)
			return
		}
		e.onFoundSources(f.Hash, f.Sources)
	default:
		e.log.Debug("server UDP packet", "opcode", fmt.Sprintf("0x%02X", p.Opcode), "from", addr.String())
	}
}

// Servers returns the known servers.
func (e *Engine) Servers() []store.ServerState {
	e.mu.RLock()
	connected := e.status.ServerAddr
	out := make([]store.ServerState, 0, len(e.knownServers))
	for _, srv := range e.knownServers {
		// OP_SERVERLIST only carries IP:port. Keep those entries hidden until
		// a probe identifies them, unless they are the server we are on.
		if srv.Name == "" && srv.Addr != connected {
			continue
		}
		out = append(out, srv)
	}
	e.mu.RUnlock()
	for i := range out {
		out[i].CountryCode = e.countryCode(out[i].Addr)
		if out[i].PingMS == 0 {
			e.pingServer(out[i].Addr)
		}
	}
	return out
}

func (e *Engine) sendGlobalSearch(query string) {
	payload, err := ed2k.BuildSearchRequest(query)
	if err != nil {
		return
	}
	for _, srv := range e.udpTargets() {
		if err := e.sendUDP(srv, wire.ProtocolED2K, ed2k.OpGlobSearchReq, payload); err != nil {
			e.log.Debug("UDP search send failed", "server", srv.String(), "err", err)
		}
	}
}

func (e *Engine) sendGlobalSources(h hash.Hash, size uint64) {
	payload := ed2k.GetSources{Hash: h, Size: size, HasSize: size > 0}.Marshal()
	for _, srv := range e.udpTargets() {
		if err := e.sendUDP(srv, wire.ProtocolED2K, ed2k.OpGlobGetSources2, payload); err != nil {
			e.log.Debug("UDP sources send failed", "server", srv.String(), "err", err)
		}
	}
}

func (e *Engine) udpTargets() []*net.UDPAddr {
	e.mu.RLock()
	servers := append([]store.ServerState(nil), e.knownServers...)
	connected := e.status.ServerAddr
	e.mu.RUnlock()
	var out []*net.UDPAddr
	for _, s := range servers {
		if s.Addr == "" || s.Addr == connected || s.Name == "" {
			continue
		}
		host, portStr, err := net.SplitHostPort(s.Addr)
		if err != nil {
			continue
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port <= 0 || port+4 > 65535 {
			continue
		}
		addr, err := net.ResolveUDPAddr("udp4", net.JoinHostPort(host, strconv.Itoa(port+4)))
		if err == nil {
			out = append(out, addr)
		}
	}
	return out
}
