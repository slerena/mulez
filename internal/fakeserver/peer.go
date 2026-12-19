package fakeserver

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/hash"
	"mulez/internal/wire"
)

// PeerConfig describes the one file the fake peer serves.
type PeerConfig struct {
	Addr       string
	ClientID   uint32
	ServerAddr string
	FileName   string
	FileHash   hash.Hash
	UserHash   hash.Hash
	PartHashes []hash.Hash
	Data       []byte
	UDPPort    uint16
	QueueRank  uint16
	QueueDelay time.Duration
	Barrier    <-chan struct{}
	Logger     *slog.Logger
}

// Peer is a minimal eD2k client that serves one complete file.
type Peer struct {
	cfg     PeerConfig
	log     *slog.Logger
	ln      net.Listener
	wg      sync.WaitGroup
	closed  atomic.Bool
	conns   map[net.Conn]struct{}
	connsMu sync.Mutex
	blocks  atomic.Uint64
}

func NewPeer(cfg PeerConfig) (*Peer, error) {
	if cfg.Addr == "" {
		cfg.Addr = "127.0.0.1:4662"
	}
	if cfg.ClientID == 0 {
		cfg.ClientID = ed2k.HighIDFromIP(net.ParseIP("127.0.0.1"))
	}
	if cfg.FileName == "" {
		cfg.FileName = "fake-file.bin"
	}
	if len(cfg.Data) == 0 {
		return nil, errors.New("fakeserver: peer Data is required")
	}
	if cfg.FileHash.IsZero() {
		return nil, errors.New("fakeserver: peer FileHash is required")
	}
	if cfg.UserHash.IsZero() {
		cfg.UserHash = hash.Sum([]byte("MuleZ fake peer"))
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Peer{cfg: cfg, log: cfg.Logger, conns: make(map[net.Conn]struct{})}, nil
}

func (p *Peer) Start() (net.Addr, error) {
	ln, err := net.Listen("tcp", p.cfg.Addr)
	if err != nil {
		return nil, err
	}
	p.ln = ln
	p.wg.Add(1)
	go p.acceptLoop()
	p.log.Info("fake eD2k peer listening", "addr", ln.Addr().String(), "file", p.cfg.FileName, "size", len(p.cfg.Data))
	return ln.Addr(), nil
}

func (p *Peer) Addr() net.Addr {
	if p.ln == nil {
		return nil
	}
	return p.ln.Addr()
}

// ServeOutgoing dials a peer and serves the file over that connection. It is
// used to emulate a LowID callback: the fake server tells this peer to call
// the requester back.
func (p *Peer) ServeOutgoing(addr string) error {
	conn, err := net.DialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := p.sendHello(conn); err != nil {
		return err
	}
	if err := p.waitHelloAnswer(conn); err != nil {
		return err
	}
	return p.serveConn(conn)
}

func (p *Peer) sendHello(c net.Conn) error {
	port := 0
	if tcp, ok := p.ln.Addr().(*net.TCPAddr); ok {
		port = tcp.Port
	}
	serverHost, serverPortStr, _ := net.SplitHostPort(p.cfg.ServerAddr)
	serverPort := 0
	if serverPortStr != "" {
		fmt.Sscanf(serverPortStr, "%d", &serverPort)
	}
	payload, err := ed2k.Hello{
		UserHash:   p.cfg.UserHash,
		ClientID:   p.cfg.ClientID,
		Port:       uint16(port),
		ServerIP:   net.ParseIP(serverHost),
		ServerPort: uint16(serverPort),
		Tags: []wire.Tag{
			wire.NewTagString(ed2k.TagClientName, "MuleZ fake peer"),
			wire.NewTagUint32(ed2k.TagClientVersion, 0x3C),
			wire.NewTagUint32(ed2k.TagClientUDPPorts, uint32(p.cfg.UDPPort)),
			wire.NewTagUint32(ed2k.TagClientMisc1, 0x04000000),
			wire.NewTagUint32(ed2k.TagClientMisc2, 0),
			wire.NewTagUint32(ed2k.TagClientEMuleVer, (uint32(ed2k.SoftwareEMule)<<24)|0x00010000),
		},
	}.Marshal()
	if err != nil {
		return err
	}
	return p.send(c, wire.ProtocolED2K, ed2k.OpHello, payload)
}

func (p *Peer) waitHelloAnswer(c net.Conn) error {
	for {
		c.SetReadDeadline(time.Now().Add(30 * time.Second))
		packet, err := wire.ReadTCP(c)
		if err != nil {
			return err
		}
		if packet.IsPacked() {
			u, err := packet.Unpack(wire.MaxDecompressed, wire.ProtocolED2K)
			if err != nil {
				return err
			}
			packet = u
		}
		if packet.Opcode == ed2k.OpHelloAnswer {
			return nil
		}
	}
}

func (p *Peer) serveConn(c net.Conn) error {
	for {
		c.SetReadDeadline(time.Now().Add(2 * time.Minute))
		packet, err := wire.ReadTCP(c)
		if err != nil {
			return err
		}
		if packet.IsPacked() {
			u, err := packet.Unpack(wire.MaxDecompressed, wire.ProtocolEMule)
			if err != nil {
				return err
			}
			packet = u
		}
		if err := p.dispatch(c, packet); err != nil {
			return err
		}
	}
}

func (p *Peer) Close() error {
	if p.closed.Swap(true) {
		return nil
	}
	var err error
	if p.ln != nil {
		err = p.ln.Close()
	}
	p.connsMu.Lock()
	for c := range p.conns {
		c.Close()
	}
	p.connsMu.Unlock()
	p.wg.Wait()
	return err
}

func (p *Peer) BlocksServed() uint64 { return p.blocks.Load() }

func (p *Peer) acceptLoop() {
	defer p.wg.Done()
	for {
		c, err := p.ln.Accept()
		if err != nil {
			if p.closed.Load() {
				return
			}
			p.log.Warn("fake peer accept failed", "err", err)
			continue
		}
		p.track(c, true)
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			defer p.track(c, false)
			defer c.Close()
			p.handle(c)
		}()
	}
}

func (p *Peer) track(c net.Conn, add bool) {
	p.connsMu.Lock()
	defer p.connsMu.Unlock()
	if add {
		p.conns[c] = struct{}{}
	} else {
		delete(p.conns, c)
	}
}

func (p *Peer) handle(c net.Conn) {
	peer := c.RemoteAddr().String()
	p.log.Debug("fake peer: client connected", "peer", peer)
	for {
		c.SetReadDeadline(time.Now().Add(2 * time.Minute))
		packet, err := wire.ReadTCP(c)
		if err != nil {
			p.log.Debug("fake peer: connection closed", "peer", peer, "err", err)
			return
		}
		if packet.IsPacked() {
			u, err := packet.Unpack(wire.MaxDecompressed, wire.ProtocolEMule)
			if err != nil {
				p.log.Warn("fake peer: bad compressed packet", "peer", peer, "err", err)
				return
			}
			packet = u
		}
		if err := p.dispatch(c, packet); err != nil {
			p.log.Warn("fake peer: dispatch failed", "peer", peer, "opcode", fmt.Sprintf("0x%02X", packet.Opcode), "err", err)
			return
		}
	}
}

func (p *Peer) dispatch(c net.Conn, packet *wire.Packet) error {
	if packet.Protocol == wire.ProtocolEMule {
		switch packet.Opcode {
		case ed2k.OpEmuleInfo:
			return nil
		default:
			p.log.Debug("fake peer: ignored eMule opcode", "opcode", fmt.Sprintf("0x%02X", packet.Opcode), "bytes", len(packet.Payload))
			return nil
		}
	}
	switch packet.Opcode {
	case ed2k.OpHello:
		if _, err := ed2k.ParseHello(packet.Payload); err != nil {
			return err
		}
		if err := p.sendHelloAnswer(c); err != nil {
			return err
		}
		return p.send(c, wire.ProtocolEMule, ed2k.OpEmuleInfoAnswer, []byte{0x3C, 0x01, 0, 0, 0, 0})

	case ed2k.OpRequestFilename:
		hashBytes, err := parseHashPrefix(packet.Payload)
		if err != nil {
			return err
		}
		payload, err := ed2k.FileAnswer{
			Hash: hashBytes,
			Size: uint32(len(p.cfg.Data)),
			Name: p.cfg.FileName,
		}.Marshal()
		if err != nil {
			return err
		}
		return p.send(c, wire.ProtocolED2K, ed2k.OpReqFilenameAnswer, payload)

	case ed2k.OpSetReqFileID:
		hashBytes, err := parseHashPrefix(packet.Payload)
		if err != nil {
			return err
		}
		// 0 parts means we have the complete file.
		return p.send(c, wire.ProtocolED2K, ed2k.OpFileStatus, ed2k.FileStatus{Hash: hashBytes}.Marshal())

	case ed2k.OpHashSetRequest:
		hashBytes, err := parseHashPrefix(packet.Payload)
		if err != nil {
			return err
		}
		// A single-part file carries no part hashes.
		var hashes []hash.Hash
		if len(p.cfg.PartHashes) > 1 {
			hashes = p.cfg.PartHashes
		}
		return p.send(c, wire.ProtocolED2K, ed2k.OpHashSetAnswer, ed2k.HashSet{Hash: hashBytes, Hashes: hashes}.Marshal())

	case ed2k.OpStartUploadReq:
		if p.cfg.Barrier != nil {
			<-p.cfg.Barrier
		}
		if p.cfg.QueueRank > 0 {
			payload := ed2k.QueueRanking{Rank: p.cfg.QueueRank}.Marshal()
			if err := p.send(c, wire.ProtocolEMule, ed2k.OpQueueRanking, payload); err != nil {
				return err
			}
			if p.cfg.QueueDelay > 0 {
				time.Sleep(p.cfg.QueueDelay)
			}
		}
		return p.send(c, wire.ProtocolED2K, ed2k.OpAcceptUploadReq, nil)

	case ed2k.OpRequestParts:
		req, err := ed2k.ParseRequestParts(packet.Payload)
		if err != nil {
			return err
		}
		for i := 0; i < 3; i++ {
			if !req.Has(i) {
				continue
			}
			start, end := req.Starts[i], req.Ends[i]
			if end < start {
				continue
			}
			if int(end) >= len(p.cfg.Data) {
				return fmt.Errorf("requested range %d-%d beyond file size %d", start, end, len(p.cfg.Data))
			}
			data := p.cfg.Data[start : end+1]
			payload, err := ed2k.SendingPart{Hash: req.Hash, Start: start, End: end, Data: data}.Marshal()
			if err != nil {
				return err
			}
			if err := p.send(c, wire.ProtocolED2K, ed2k.OpSendingPart, payload); err != nil {
				return err
			}
			p.blocks.Add(1)
		}
		return nil

	case ed2k.OpCancelTransfer:
		return nil

	default:
		p.log.Debug("fake peer: ignored opcode", "opcode", fmt.Sprintf("0x%02X", packet.Opcode), "bytes", len(packet.Payload))
		return nil
	}
}

func (p *Peer) sendHelloAnswer(c net.Conn) error {
	_, serverPort, _ := net.SplitHostPort(p.cfg.ServerAddr)
	serverTCPPort := 0
	if serverPort != "" {
		fmt.Sscanf(serverPort, "%d", &serverTCPPort)
	}
	if serverTCPPort == 0 {
		serverTCPPort = 4661
	}
	peerPort := 0
	if tcp, ok := p.ln.Addr().(*net.TCPAddr); ok {
		peerPort = tcp.Port
	}
	payload, err := ed2k.HelloAnswer{
		UserHash: p.cfg.UserHash,
		ClientID: p.cfg.ClientID,
		Port:     uint16(peerPort),
		Tags: []wire.Tag{
			wire.NewTagString(ed2k.TagClientName, "MuleZ fake peer"),
			wire.NewTagUint32(ed2k.TagClientVersion, 0x3C),
			wire.NewTagUint32(ed2k.TagClientUDPPorts, uint32(p.cfg.UDPPort)),
			wire.NewTagUint32(ed2k.TagClientMisc1, 0x04000000),
			wire.NewTagUint32(ed2k.TagClientMisc2, 0),
			wire.NewTagUint32(ed2k.TagClientEMuleVer, (uint32(ed2k.SoftwareEMule)<<24)|0x00010000),
		},
		ServerIP:   net.ParseIP("127.0.0.1"),
		ServerPort: uint16(serverTCPPort),
	}.Marshal()
	if err != nil {
		return err
	}
	return p.send(c, wire.ProtocolED2K, ed2k.OpHelloAnswer, payload)
}

func (p *Peer) send(c net.Conn, protocol, opcode byte, payload []byte) error {
	packet := &wire.Packet{Protocol: protocol, Opcode: opcode, Payload: payload}
	raw, err := packet.MarshalTCP()
	if err != nil {
		return err
	}
	c.SetWriteDeadline(time.Now().Add(15 * time.Second))
	_, err = c.Write(raw)
	return err
}

func parseHashPrefix(payload []byte) (hash.Hash, error) {
	var h hash.Hash
	if len(payload) < 16 {
		return h, ed2k.ErrShort
	}
	copy(h[:], payload[:16])
	return h, nil
}
