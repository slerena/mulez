package engine

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/wire"
)

// ServerConn is one TCP connection to an eD2k server.
type ServerConn struct {
	e      *Engine
	conn   net.Conn
	addr   string
	wmu    sync.Mutex
	closed atomic.Bool
}

func newServerConn(ctx context.Context, e *Engine, addr string) (*ServerConn, error) {
	d := net.Dialer{Timeout: 12 * time.Second, KeepAlive: 30 * time.Second}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("connect %s: %w", addr, err)
	}
	sc := &ServerConn{e: e, conn: c, addr: addr}
	if err := sc.sendLogin(); err != nil {
		c.Close()
		return nil, err
	}
	return sc, nil
}

func (s *ServerConn) sendLogin() error {
	flags := ed2k.CapZlib | ed2k.CapNewTags | ed2k.CapUnicode | ed2k.CapLargeFile
	version := (uint32(ed2k.SoftwareAMule) << 24) | 0x00010000 // 1.0
	lr := ed2k.LoginRequest{
		UserHash: s.e.cfg.UserHash,
		ClientID: 0,
		Port:     s.e.cfg.ListenPort,
		Tags: []wire.Tag{
			wire.NewTagString(ed2k.TagClientName, s.e.cfg.ClientName),
			wire.NewTagUint32(ed2k.TagClientVersion, 0x3C),
			wire.NewTagUint32(ed2k.TagClientFlags, flags),
			wire.NewTagUint32(ed2k.TagClientEMuleVer, version),
		},
	}
	payload, err := lr.Marshal()
	if err != nil {
		return err
	}
	return s.Send(ed2k.OpLoginRequest, payload)
}

// Send writes one packet to the server.
func (s *ServerConn) Send(opcode byte, payload []byte) error {
	if s.closed.Load() {
		return errors.New("server connection closed")
	}
	p := &wire.Packet{Protocol: wire.ProtocolED2K, Opcode: opcode, Payload: payload}
	raw, err := p.MarshalTCP()
	if err != nil {
		return err
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
	_, err = s.conn.Write(raw)
	return err
}

func (s *ServerConn) readLoop() {
	defer s.Close()
	for {
		s.conn.SetReadDeadline(time.Now().Add(5 * time.Minute))
		p, err := wire.ReadTCP(s.conn)
		if err != nil {
			if s.closed.Load() || errors.Is(err, net.ErrClosed) {
				return
			}
			if errors.Is(err, io.EOF) {
				s.e.onDisconnected(nil)
				return
			}
			s.e.log.Debug("server read failed", "addr", s.addr, "err", err)
			s.e.onDisconnected(err)
			return
		}
		if p.IsPacked() {
			u, err := p.Unpack(wire.MaxDecompressed, wire.ProtocolED2K)
			if err != nil {
				s.e.onDisconnected(fmt.Errorf("decompress server packet: %w", err))
				return
			}
			p = u
		}
		s.e.log.Debug("server packet", "opcode", fmt.Sprintf("0x%02X", p.Opcode), "bytes", len(p.Payload), "payload", hex.EncodeToString(p.Payload))
		if err := s.handle(p); err != nil {
			s.e.log.Warn("server packet error", "addr", s.addr, "opcode", fmt.Sprintf("0x%02X", p.Opcode), "err", err)
		}
	}
}

func (s *ServerConn) handle(p *wire.Packet) error {
	switch p.Opcode {
	case ed2k.OpIDChange:
		v, err := ed2k.ParseIDChange(p.Payload)
		if err != nil {
			return err
		}
		s.e.onIDChange(v.ClientID)
		return nil

	case ed2k.OpServerIdent:
		v, err := ed2k.ParseServerIdent(p.Payload)
		if err != nil {
			return err
		}
		s.e.onServerIdent(tagString(v.Tags, ed2k.TagServerName))
		return nil

	case ed2k.OpServerStatus:
		v, err := ed2k.ParseServerStatus(p.Payload)
		if err != nil {
			return err
		}
		s.e.onServerStatus(v.Users, v.Files)
		return nil

	case ed2k.OpSearchResult:
		v, err := ed2k.ParseSearchResponse(p.Payload)
		if err != nil {
			return err
		}
		results := make([]SearchResult, 0, len(v.Results))
		for _, r := range v.Results {
			results = append(results, searchResultFromED2K(r))
		}
		s.e.onSearchResults(results)
		return nil

	case ed2k.OpFoundSources:
		v, err := ed2k.ParseFoundSources(p.Payload)
		if err != nil {
			return err
		}
		s.e.log.Info("sources received", "hash", v.Hash.String(), "count", len(v.Sources))
		s.e.onFoundSources(v.Hash, v.Sources)
		return nil

	case ed2k.OpCallbackIncoming:
		v, err := ed2k.ParseCallbackIncoming(p.Payload)
		if err != nil {
			return err
		}
		s.e.log.Info("server callback requested", "ip", v.IP.String(), "port", v.Port)
		go s.e.handleCallbackUpload(v.IP, v.Port)
		return nil

	case ed2k.OpServerMessage:
		if len(p.Payload) >= 2 {
			n := int(binary.LittleEndian.Uint16(p.Payload[:2]))
			if n <= len(p.Payload)-2 {
				s.e.log.Info("server message", "text", string(p.Payload[2:2+n]))
			}
		}
		return nil

	case ed2k.OpServerList:
		v, err := ed2k.ParseServerList(p.Payload)
		if err != nil {
			return err
		}
		s.e.log.Debug("server list received", "count", len(v.Servers))
		return nil

	default:
		s.e.log.Debug("unhandled server opcode", "opcode", fmt.Sprintf("0x%02X", p.Opcode), "bytes", len(p.Payload))
		return nil
	}
}

func (s *ServerConn) Close() {
	if s.closed.Swap(true) {
		return
	}
	_ = s.conn.Close()
}

func (s *ServerConn) Addr() string { return s.addr }

func tagString(tags []wire.Tag, id byte) string {
	for _, t := range tags {
		if t.Name == "" && t.NameID == id {
			if t.Type == wire.TagString || (t.Type >= wire.TagStr1 && t.Type <= wire.TagStr16) {
				return t.Str
			}
		}
	}
	return ""
}

func searchResultFromED2K(r ed2k.SearchResult) SearchResult {
	size := tagUint(r.Tags, ed2k.TagFileSize)
	if hi := tagUint(r.Tags, ed2k.TagFileSizeHi); hi != 0 {
		size |= hi << 32
	}
	return SearchResult{
		Hash:     r.Hash.String(),
		Name:     tagString(r.Tags, ed2k.TagFileName),
		Size:     size,
		Type:     tagString(r.Tags, ed2k.TagFileType),
		ClientID: r.ClientID,
		Port:     r.Port,
	}
}

func peerUDPPort(tags []wire.Tag) uint16 {
	return uint16(tagUint(tags, ed2k.TagClientUDPPorts) & 0xFFFF)
}

func peerUDPVersion(tags []wire.Tag) uint8 {
	return uint8((tagUint(tags, ed2k.TagClientMisc1) >> 24) & 0x0F)
}

func tagUint(tags []wire.Tag, id byte) uint64 {
	for _, t := range tags {
		if t.Name == "" && t.NameID == id {
			switch t.Type {
			case wire.TagUint8, wire.TagUint16, wire.TagUint32, wire.TagUint64:
				return t.Uint
			}
		}
	}
	return 0
}
