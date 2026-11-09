// Package fakeserver provides a minimal eD2k server for local development.
// It is not a real server: it exists so the daemon and UI can be built without
// touching the live network.
package fakeserver

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/hash"
	"mulez/internal/wire"
)

// Config describes the fake server and the one file it advertises.
type Config struct {
	Addr         string // listen address, e.g. "127.0.0.1:4661"
	ServerName   string
	ClientID     uint32 // ID assigned at login; use < 0x01000000 for LowID
	PeerAddr     string // fake peer address, e.g. "127.0.0.1:4662"
	PeerClientID uint32 // source ID advertised for the peer
	FileName     string
	FileSize     uint64
	FileHash     hash.Hash
	PartHashes   []hash.Hash
	Logger       *slog.Logger

	// OnCallback is called when a client asks the server to notify a LowID
	// target. Tests use it to make the fake peer dial the requester back.
	OnCallback func(targetID uint32, requesterIP net.IP, requesterPort uint16)
}

// Server is a minimal eD2k TCP server.
type Server struct {
	cfg      Config
	log      *slog.Logger
	ln       net.Listener
	wg       sync.WaitGroup
	closed   atomic.Bool
	conns    map[net.Conn]struct{}
	connsMu  sync.Mutex
	logins   atomic.Uint64
	searches atomic.Uint64
	sources  atomic.Uint64
}

func New(cfg Config) (*Server, error) {
	if cfg.Addr == "" {
		cfg.Addr = "127.0.0.1:4661"
	}
	if cfg.ServerName == "" {
		cfg.ServerName = "MuleZ fake server"
	}
	if cfg.PeerAddr == "" {
		return nil, errors.New("fakeserver: PeerAddr is required")
	}
	if cfg.ClientID == 0 {
		cfg.ClientID = ed2k.HighIDFromIP(net.ParseIP("127.0.0.1"))
	}
	if cfg.PeerClientID == 0 {
		cfg.PeerClientID = ed2k.HighIDFromIP(net.ParseIP("127.0.0.1"))
	}
	if cfg.FileName == "" {
		cfg.FileName = "fake-file.bin"
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Server{cfg: cfg, log: cfg.Logger, conns: make(map[net.Conn]struct{})}, nil
}

// Start begins listening. It returns the actual address (useful with :0).
func (s *Server) Start() (net.Addr, error) {
	ln, err := net.Listen("tcp", s.cfg.Addr)
	if err != nil {
		return nil, err
	}
	s.ln = ln
	s.wg.Add(1)
	go s.acceptLoop()
	s.log.Info("fake eD2k server listening", "addr", ln.Addr().String(), "client_id", fmt.Sprintf("0x%08X", s.cfg.ClientID))
	return ln.Addr(), nil
}

func (s *Server) Addr() net.Addr {
	if s.ln == nil {
		return nil
	}
	return s.ln.Addr()
}

func (s *Server) Close() error {
	if s.closed.Swap(true) {
		return nil
	}
	var err error
	if s.ln != nil {
		err = s.ln.Close()
	}
	s.connsMu.Lock()
	for c := range s.conns {
		_ = c.Close()
	}
	s.connsMu.Unlock()
	s.wg.Wait()
	return err
}

func (s *Server) Stats() (logins, searches, sources uint64) {
	return s.logins.Load(), s.searches.Load(), s.sources.Load()
}

func (s *Server) acceptLoop() {
	defer s.wg.Done()
	for {
		c, err := s.ln.Accept()
		if err != nil {
			if s.closed.Load() {
				return
			}
			s.log.Warn("fake server accept failed", "err", err)
			continue
		}
		s.connsMu.Lock()
		if s.closed.Load() {
			s.connsMu.Unlock()
			_ = c.Close()
			return
		}
		s.conns[c] = struct{}{}
		s.wg.Add(1)
		s.connsMu.Unlock()
		go func() {
			defer s.wg.Done()
			defer s.track(c, false)
			defer c.Close()
			s.handle(c)
		}()
	}
}

func (s *Server) track(c net.Conn, add bool) {
	s.connsMu.Lock()
	defer s.connsMu.Unlock()
	if add {
		s.conns[c] = struct{}{}
	} else {
		delete(s.conns, c)
	}
}

func (s *Server) handle(c net.Conn) {
	peer := c.RemoteAddr().String()
	loginPort := uint16(0)
	s.log.Debug("fake server: client connected", "peer", peer)
	for {
		c.SetReadDeadline(time.Now().Add(2 * time.Minute))
		p, err := wire.ReadTCP(c)
		if err != nil {
			s.log.Debug("fake server: connection closed", "peer", peer, "err", err)
			return
		}
		if p.IsPacked() {
			u, err := p.Unpack(wire.MaxDecompressed, wire.ProtocolED2K)
			if err != nil {
				s.log.Warn("fake server: bad compressed packet", "peer", peer, "err", err)
				return
			}
			p = u
		}
		if p.Opcode == ed2k.OpLoginRequest {
			if lr, err := ed2k.ParseLoginRequest(p.Payload); err == nil {
				loginPort = lr.Port
			}
		}
		if err := s.dispatch(c, p, loginPort); err != nil {
			s.log.Warn("fake server: dispatch failed", "peer", peer, "opcode", fmt.Sprintf("0x%02X", p.Opcode), "err", err)
			return
		}
	}
}

func (s *Server) dispatch(c net.Conn, p *wire.Packet, loginPort uint16) error {
	switch p.Opcode {
	case ed2k.OpLoginRequest:
		lr, err := ed2k.ParseLoginRequest(p.Payload)
		if err != nil {
			return err
		}
		s.logins.Add(1)
		loginPort = lr.Port
		s.log.Info("fake server: login", "peer", c.RemoteAddr().String(), "port", lr.Port, "client_id", fmt.Sprintf("0x%08X", s.cfg.ClientID))
		if err := s.send(c, ed2k.OpIDChange, ed2k.IDChange{
			ClientID: s.cfg.ClientID,
			TCPFlags: ed2k.CapZlib | ed2k.CapNewTags | ed2k.CapUnicode | ed2k.CapLargeFile,
		}.Marshal()); err != nil {
			return err
		}
		return s.sendIdent(c)

	case ed2k.OpGetServerList:
		return s.send(c, ed2k.OpServerList, ed2k.ServerList{Servers: []ed2k.ServerAddr{{
			IP:   net.ParseIP("127.0.0.1"),
			Port: 4661,
		}}}.Marshal())

	case ed2k.OpSearchRequest:
		s.searches.Add(1)
		return s.sendSearchResult(c)

	case ed2k.OpGetSources:
		gs, err := ed2k.ParseGetSources(p.Payload)
		if err != nil {
			return err
		}
		s.sources.Add(1)
		s.log.Debug("fake server: sources requested", "hash", gs.Hash.String(), "size", gs.Size)
		peerHost, peerPort, err := net.SplitHostPort(s.cfg.PeerAddr)
		if err != nil {
			return err
		}
		_ = peerHost
		port, err := strconv.Atoi(peerPort)
		if err != nil || port <= 0 || port > 65535 {
			return fmt.Errorf("fakeserver: bad peer port %q", peerPort)
		}
		return s.send(c, ed2k.OpFoundSources, ed2k.FoundSources{
			Hash: gs.Hash,
			Sources: []ed2k.Source{{
				ClientID: s.cfg.PeerClientID,
				Port:     uint16(port),
			}},
		}.Marshal())

	case ed2k.OpCallbackRequest:
		cr, err := ed2k.ParseCallbackRequest(p.Payload)
		if err != nil {
			return err
		}
		requesterIP := net.IPv4zero
		if tcp, ok := c.RemoteAddr().(*net.TCPAddr); ok {
			requesterIP = tcp.IP
		}
		s.log.Info("fake server: callback requested", "target", fmt.Sprintf("0x%08X", cr.ClientID), "requester", requesterIP.String(), "port", loginPort)
		if s.cfg.OnCallback != nil {
			go s.cfg.OnCallback(cr.ClientID, requesterIP, loginPort)
		}
		return nil

	case ed2k.OpOfferFiles:
		s.log.Debug("fake server: offer files", "peer", c.RemoteAddr().String(), "bytes", len(p.Payload))
		return nil

	case ed2k.OpDisconnect:
		return nil

	default:
		s.log.Debug("fake server: ignored opcode", "opcode", fmt.Sprintf("0x%02X", p.Opcode), "bytes", len(p.Payload))
		return nil
	}
}

func (s *Server) sendIdent(c net.Conn) error {
	payload, err := ed2k.ServerIdent{
		IP:   net.ParseIP("127.0.0.1"),
		Port: 4661,
		Tags: []wire.Tag{
			wire.NewTagString(ed2k.TagServerName, s.cfg.ServerName),
			wire.NewTagString(ed2k.TagServerDesc, "Local development server"),
			wire.NewTagString(ed2k.TagServerVer, "MuleZ fake 0.1"),
		},
	}.Marshal()
	if err != nil {
		return err
	}
	if err := s.send(c, ed2k.OpServerIdent, payload); err != nil {
		return err
	}
	return s.send(c, ed2k.OpServerStatus, ed2k.ServerStatus{Users: 1, Files: 1}.Marshal())
}

func (s *Server) sendSearchResult(c net.Conn) error {
	peerHost, peerPort, err := net.SplitHostPort(s.cfg.PeerAddr)
	if err != nil {
		return err
	}
	_ = peerHost
	port, err := strconv.Atoi(peerPort)
	if err != nil || port <= 0 || port > 65535 {
		return fmt.Errorf("fakeserver: bad peer port %q", peerPort)
	}
	tags := []wire.Tag{
		wire.NewTagString(ed2k.TagFileName, s.cfg.FileName),
		wire.NewTagUint32(ed2k.TagFileSize, uint32(s.cfg.FileSize)),
		wire.NewTagString(ed2k.TagFileType, "Pro"),
		wire.NewTagUint32(ed2k.TagFileSources, 3),
	}
	if s.cfg.FileSize > 0xFFFFFFFF {
		tags = append(tags, wire.NewTagUint32(ed2k.TagFileSizeHi, uint32(s.cfg.FileSize>>32)))
	}
	payload, err := ed2k.SearchResponse{Results: []ed2k.SearchResult{{
		Hash:     s.cfg.FileHash,
		ClientID: s.cfg.PeerClientID,
		Port:     uint16(port),
		Tags:     tags,
	}}}.Marshal()
	if err != nil {
		return err
	}
	return s.send(c, ed2k.OpSearchResult, payload)
}

func (s *Server) send(c net.Conn, opcode byte, payload []byte) error {
	p := &wire.Packet{Protocol: wire.ProtocolED2K, Opcode: opcode, Payload: payload}
	raw, err := p.MarshalTCP()
	if err != nil {
		return err
	}
	c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, err = c.Write(raw)
	return err
}
