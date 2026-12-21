package engine

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/hash"
	"mulez/internal/wire"
)

// Start opens the peer TCP listener if ListenAddr is configured.
func (e *Engine) Start() (net.Addr, error) {
	if e.cfg.ListenAddr == "" {
		return nil, nil
	}
	network := "tcp"
	if host, _, err := net.SplitHostPort(e.cfg.ListenAddr); err == nil {
		if ip := net.ParseIP(host); ip != nil && ip.To4() != nil {
			network = "tcp4"
		}
	}
	ln, err := net.Listen(network, e.cfg.ListenAddr)
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	e.listener = ln
	e.mu.Unlock()
	go e.acceptLoop(ln)
	if e.cfg.UDPPort != 0 {
		udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: int(e.cfg.UDPPort)})
		if err != nil {
			e.log.Warn("cannot start peer UDP socket", "port", e.cfg.UDPPort, "err", err)
		} else {
			// Kad, eD2k server UDP and peer reask share this socket; a larger
			// receive buffer avoids drops during bursts (Kad lookups, sources).
			_ = udp.SetReadBuffer(4 << 20)
			e.mu.Lock()
			e.udpConn = udp
			e.mu.Unlock()
			go e.udpLoop(udp)
			go e.startKad()
		}
	}
	e.log.Info("peer listener started", "addr", ln.Addr().String(), "udp_port", e.cfg.UDPPort)
	// Servers learned from OP_SERVERLIST have no name or counters until we
	// identify them with a short login.
	go func() {
		time.Sleep(20 * time.Second)
		e.EnrichUnknownServers()
	}()
	return ln.Addr(), nil
}

// Close stops the listener and the server connection.
func (e *Engine) Close() {
	e.StopShares()
	e.stopServerListRefresh()
	e.stopKad()
	e.mu.Lock()
	ln := e.listener
	e.listener = nil
	e.mu.Unlock()
	if ln != nil {
		_ = ln.Close()
	}
	e.mu.Lock()
	udp := e.udpConn
	e.udpConn = nil
	e.mu.Unlock()
	if udp != nil {
		_ = udp.Close()
	}
	e.cancelUploadWaiters(nil)
	e.Disconnect()
	if e.saveCancel != nil {
		e.saveCancel()
		e.saveCancel = nil
	}
	e.persist()
	if e.stateStore != nil {
		_ = e.stateStore.Save()
	}
	e.closeEvents()
}

func (e *Engine) acceptLoop(ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			e.mu.RLock()
			closed := e.listener == nil
			e.mu.RUnlock()
			if closed {
				return
			}
			e.log.Warn("peer accept failed", "err", err)
			continue
		}
		ip := remoteIP(c)
		e.mu.Lock()
		maxConns := e.cfg.MaxIncomingConns
		maxPerIP := e.cfg.MaxIncomingPerIP
		if maxConns < 8 {
			maxConns = 128
		}
		if maxPerIP < 1 {
			maxPerIP = 8
		}
		if e.activeConns >= maxConns {
			e.mu.Unlock()
			_ = c.Close()
			e.RecordEvent("security", "warn", "Conexión entrante rechazada", "Límite global de conexiones alcanzado")
			continue
		}
		if e.activeByIP[ip] >= maxPerIP {
			e.mu.Unlock()
			_ = c.Close()
			e.RecordEvent("security", "warn", "Conexión entrante rechazada", "Límite por IP alcanzado: "+ip)
			continue
		}
		e.activeConns++
		e.activeByIP[ip]++
		e.mu.Unlock()
		go func(ip string) {
			defer func() {
				e.mu.Lock()
				e.activeConns--
				if e.activeByIP[ip] <= 1 {
					delete(e.activeByIP, ip)
				} else {
					e.activeByIP[ip]--
				}
				e.mu.Unlock()
			}()
			e.handleIncoming(c)
		}(ip)
	}
}

func (e *Engine) handleIncoming(c net.Conn) {
	defer c.Close()
	defer e.endSUI(c)
	c.SetReadDeadline(time.Now().Add(2 * time.Minute))
	p, err := readPacket(c)
	if err != nil {
		e.log.Debug("incoming peer closed before hello", "peer", c.RemoteAddr().String(), "err", err)
		return
	}
	if p.Opcode != ed2k.OpHello {
		e.log.Debug("incoming peer did not start with hello", "peer", c.RemoteAddr().String(), "opcode", fmt.Sprintf("0x%02X", p.Opcode))
		return
	}
	e.log.Debug("incoming hello", "peer", c.RemoteAddr().String(), "bytes", len(p.Payload), "payload", hex.EncodeToString(p.Payload))
	hello, err := ed2k.ParseHello(p.Payload)
	if err != nil {
		e.log.Debug("incoming peer hello invalid", "peer", c.RemoteAddr().String(), "err", err)
		return
	}
	e.rememberPeerHash(c.RemoteAddr().String(), hello.UserHash)
	peerSupport := secureIdentVersionFromTags(hello.Tags)
	if h := e.takeCallback(hello.ClientID); !h.IsZero() {
		d := e.findDownload(h)
		if d != nil {
			d.mu.Lock()
			d.started = true
			d.activeWorkers++
			d.workerWG.Add(1)
			d.State = DownloadConnecting
			d.mu.Unlock()
			e.emitDownloads()
			e.runIncomingWorker(d, c, hello.UserHash, peerSupport)
			return
		}
	}
	if err := e.sendHelloAnswer(c); err != nil {
		e.log.Debug("cannot answer incoming hello", "peer", c.RemoteAddr().String(), "err", err)
		return
	}
	_ = e.sendEmuleInfo(c)
	e.beginSUI(c, hello.UserHash, peerSupport)
	e.serveLoop(c, hello.UserHash)
}

func (e *Engine) handleCallbackUpload(ip net.IP, port uint16) {
	addr := net.JoinHostPort(ip.String(), strconv.Itoa(int(port)))
	conn, err := net.DialTimeout("tcp", addr, 15*time.Second)
	if err != nil {
		e.log.Warn("callback dial failed", "addr", addr, "err", err)
		return
	}
	defer conn.Close()
	defer e.endSUI(conn)
	if err := e.sendHello(conn); err != nil {
		return
	}
	p, err := readUntil(conn, ed2k.OpHelloAnswer)
	if err != nil {
		e.log.Debug("callback hello answer failed", "addr", addr, "err", err)
		return
	}
	_ = e.sendEmuleInfo(conn)
	var user hash.Hash
	var support byte
	if ha, err := ed2k.ParseHelloAnswer(p.Payload); err == nil {
		user = ha.UserHash
		support = secureIdentVersionFromTags(ha.Tags)
	}
	e.beginSUI(conn, user, support)
	e.serveLoop(conn, user)
}

func (e *Engine) sendHello(c net.Conn) error {
	serverIP, serverPort := e.serverEndpoint()
	payload, err := ed2k.Hello{
		UserHash:   e.cfg.UserHash,
		ClientID:   e.helloClientID(c),
		Port:       e.cfg.ListenPort,
		Tags:       e.helloTags(),
		ServerIP:   serverIP,
		ServerPort: serverPort,
	}.Marshal()
	if err != nil {
		return err
	}
	return sendPeer(c, wire.ProtocolED2K, ed2k.OpHello, payload)
}

func (e *Engine) sendHelloAnswer(c net.Conn) error {
	ip, port := e.serverEndpoint()
	payload, err := ed2k.HelloAnswer{
		UserHash:   e.cfg.UserHash,
		ClientID:   e.helloClientID(c),
		Port:       e.cfg.ListenPort,
		Tags:       e.helloTags(),
		ServerIP:   ip,
		ServerPort: port,
	}.Marshal()
	if err != nil {
		return err
	}
	return sendPeer(c, wire.ProtocolED2K, ed2k.OpHelloAnswer, payload)
}

func (e *Engine) sendEmuleInfo(c net.Conn) error {
	tags := []wire.Tag{
		wire.NewTagUint32(0x20, 0),                     // compression: not implemented
		wire.NewTagUint32(0x21, uint32(e.cfg.UDPPort)), // UDP port
		wire.NewTagUint32(0x22, 4),                     // UDP reask version
		wire.NewTagUint32(0x23, 3),                     // source exchange v3 (SX2)
		wire.NewTagUint32(0x24, 0),                     // comments
		wire.NewTagUint32(0x25, 0),                     // extended requests: keep the file request bare
		wire.NewTagUint32(0x26, uint32(ed2k.SoftwareAMule)),
		wire.NewTagUint32(0x27, 0), // features
		wire.NewTagString(0x55, "MuleZ"),
	}
	body, err := wire.WriteTags(tags, false)
	if err != nil {
		return err
	}
	payload := append([]byte{0x3C, 0x01}, body...)
	return sendPeer(c, wire.ProtocolEMule, ed2k.OpEmuleInfo, payload)
}

func (e *Engine) helloClientID(c net.Conn) uint32 {
	if id := e.Status().ClientID; id != 0 {
		return id
	}
	if c != nil {
		if tcp, ok := c.LocalAddr().(*net.TCPAddr); ok {
			if id := ed2k.HighIDFromIP(tcp.IP); id != 0 {
				return id
			}
		}
	}
	return ed2k.HighIDFromIP(net.ParseIP("127.0.0.1"))
}

func (e *Engine) helloTags() []wire.Tag {
	return []wire.Tag{
		wire.NewTagString(ed2k.TagClientName, e.cfg.ClientName),
		wire.NewTagUint32(ed2k.TagClientVersion, 0x3C),
		wire.NewTagUint32(ed2k.TagClientUDPPorts, uint32(e.cfg.UDPPort)),
		wire.NewTagUint32(ed2k.TagClientMisc1, e.helloMiscOptions1()),
		wire.NewTagUint32(ed2k.TagClientMisc2, 0),
		wire.NewTagUint32(ed2k.TagClientEMuleVer, (uint32(ed2k.SoftwareAMule)<<24)|0x00010000),
	}
}

func (e *Engine) serverEndpoint() (net.IP, uint16) {
	addr := e.Status().ServerAddr
	if addr == "" {
		return net.IPv4zero, 0
	}
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return net.IPv4zero, 0
	}
	port, _ := strconv.Atoi(portStr)
	return net.ParseIP(host), uint16(port)
}

// serveLoop handles a peer that wants to download one of our completed files.
func (e *Engine) serveLoop(c net.Conn, peerUser hash.Hash) {
	e.ensureUpload(c)
	e.setUploadUser(c, peerUser)
	defer func() {
		if e.removeUpload(c) > 0 {
			e.persist()
		}
	}()
	var current *Download
	var ticket *uploadTicket
	defer func() {
		if ticket != nil {
			e.releaseUploadTicket(ticket)
		}
	}()
	for {
		p, err := readPacket(c)
		if err != nil {
			return
		}
		if e.handleSUIPacket(c, p) {
			continue
		}
		switch p.Opcode {
		case ed2k.OpHello:
			if p.Protocol == wire.ProtocolEMule {
				continue
			}
			_ = e.sendHelloAnswer(c)
		case ed2k.OpRequestFilename:
			h, err := hashPrefix(p.Payload)
			if err != nil {
				return
			}
			d := e.findCompleted(h)
			if d == nil {
				_ = sendPeer(c, wire.ProtocolED2K, ed2k.OpFileReqAnsNoFil, p.Payload[:16])
				continue
			}
			current = d
			e.setUploadFile(c, d.Hash, d.Name)
			payload, err := ed2k.FileAnswer{Hash: d.Hash, Size: uint32(d.Size), Name: d.Name}.Marshal()
			if err != nil {
				return
			}
			if err := sendPeer(c, wire.ProtocolED2K, ed2k.OpReqFilenameAnswer, payload); err != nil {
				return
			}
		case ed2k.OpSetReqFileID:
			h, err := hashPrefix(p.Payload)
			if err != nil {
				return
			}
			if current == nil || current.Hash != h {
				current = e.findCompleted(h)
			}
			if current == nil {
				_ = sendPeer(c, wire.ProtocolED2K, ed2k.OpFileReqAnsNoFil, p.Payload[:16])
				continue
			}
			e.setUploadFile(c, current.Hash, current.Name)
			if err := sendPeer(c, wire.ProtocolED2K, ed2k.OpFileStatus, ed2k.FileStatus{Hash: h}.Marshal()); err != nil {
				return
			}
		case ed2k.OpHashSetRequest:
			h, err := hashPrefix(p.Payload)
			if err != nil {
				return
			}
			d := e.findCompleted(h)
			if d == nil {
				continue
			}
			d.mu.RLock()
			parts := append([]hash.Hash(nil), d.PartHashes...)
			path := d.Path
			size := d.Size
			d.mu.RUnlock()
			if len(parts) == 0 {
				f, err := os.Open(path)
				if err != nil {
					continue
				}
				_, parts, err = hash.FileAt(f, size)
				f.Close()
				if err != nil {
					continue
				}
			}
			var hashes []hash.Hash
			if len(parts) > 1 {
				hashes = parts
			}
			if err := sendPeer(c, wire.ProtocolED2K, ed2k.OpHashSetAnswer, ed2k.HashSet{Hash: h, Hashes: hashes}.Marshal()); err != nil {
				return
			}
		case ed2k.OpStartUploadReq:
			h, err := hashPrefix(p.Payload)
			if err != nil {
				return
			}
			if current == nil || current.Hash != h {
				current = e.findCompleted(h)
			}
			if current == nil {
				_ = sendPeer(c, wire.ProtocolED2K, ed2k.OpFileReqAnsNoFil, p.Payload[:16])
				continue
			}
			e.setUploadFile(c, current.Hash, current.Name)
			if ticket != nil {
				e.releaseUploadTicket(ticket)
				ticket = nil
			}
			ticket, rank, immediate := e.acquireUploadTicket(c, current.Hash, peerUser)
			if !immediate {
				var rankBuf [2]byte
				binary.LittleEndian.PutUint16(rankBuf[:], rank)
				if err := sendPeer(c, wire.ProtocolEMule, ed2k.OpQueueRanking, rankBuf[:]); err != nil {
					e.cancelUploadTicket(ticket)
					return
				}
				if !e.waitUploadTicket(ticket) {
					return
				}
			}
			if err := sendPeer(c, wire.ProtocolED2K, ed2k.OpAcceptUploadReq, nil); err != nil {
				return
			}
		case ed2k.OpRequestSources:
			h, err := hashPrefix(p.Payload)
			if err != nil {
				return
			}
			if answer, ok := e.buildSourceExchangeAnswer(h, false); ok {
				if err := sendPeer(c, wire.ProtocolEMule, ed2k.OpAnswerSources, answer); err != nil {
					return
				}
			}
		case ed2k.OpRequestSources2:
			if len(p.Payload) < 16 {
				return
			}
			var h hash.Hash
			// eMule/aMule send the file hash either at offset 0 (plus an
			// options byte) or at offset 3 depending on the SX2 variant.
			if len(p.Payload) >= 19 {
				copy(h[:], p.Payload[3:19])
			}
			if e.findDownload(h) == nil {
				var alt hash.Hash
				copy(alt[:], p.Payload[:16])
				if e.findDownload(alt) != nil {
					h = alt
				}
			}
			if e.findDownload(h) == nil {
				continue
			}
			if answer, ok := e.buildSourceExchangeAnswer(h, true); ok {
				if err := sendPeer(c, wire.ProtocolEMule, ed2k.OpAnswerSources2, answer); err != nil {
					return
				}
			}
		case ed2k.OpAnswerSources:
			e.handleSourceExchangeAnswer(p.Payload, false)
		case ed2k.OpAnswerSources2:
			e.handleSourceExchangeAnswer(p.Payload, true)
		case ed2k.OpRequestParts:
			req, err := ed2k.ParseRequestParts(p.Payload)
			if err != nil {
				return
			}
			d := current
			if d == nil || d.Hash != req.Hash {
				d = e.findCompleted(req.Hash)
			}
			if d == nil {
				continue
			}
			if e.uploadTicketExpired(ticket) {
				e.log.Debug("upload slot slice ended, yielding to queue", "peer", c.RemoteAddr().String(), "hash", req.Hash.String())
				return
			}
			if err := e.serveParts(c, d, req); err != nil {
				e.log.Debug("serve parts failed", "hash", req.Hash.String(), "err", err)
				return
			}
		case ed2k.OpCancelTransfer:
			return
		default:
			// Ignore control packets we do not implement yet.
		}
	}
}

func (e *Engine) serveParts(c net.Conn, d *Download, req *ed2k.RequestParts) error {
	d.mu.RLock()
	path := d.Path
	size := d.Size
	d.mu.RUnlock()
	if path == "" {
		return errors.New("file is not complete")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	for i := 0; i < 3; i++ {
		if !req.Has(i) {
			continue
		}
		start, end := req.Starts[i], req.Ends[i]
		if end < start {
			continue
		}
		if uint64(end) >= size {
			return fmt.Errorf("range %d-%d beyond file size %d", start, end, size)
		}
		if end-start+1 > uint32(hash.BlockSize) {
			return fmt.Errorf("range %d-%d exceeds block size", start, end)
		}
		for j := 0; j < i; j++ {
			if !req.Has(j) || req.Ends[j] < req.Starts[j] {
				continue
			}
			if start <= req.Ends[j] && req.Starts[j] <= end {
				return fmt.Errorf("overlapping ranges %d-%d and %d-%d", req.Starts[j], req.Ends[j], start, end)
			}
		}
		n := int(end-start) + 1
		buf := make([]byte, n)
		if _, err := f.ReadAt(buf, int64(start)); err != nil {
			return err
		}
		payload, err := ed2k.SendingPart{Hash: req.Hash, Start: start, End: end, Data: buf}.Marshal()
		if err != nil {
			return err
		}
		e.upLimiter.wait(n)
		if err := sendPeer(c, wire.ProtocolED2K, ed2k.OpSendingPart, payload); err != nil {
			return err
		}
		e.addUploadBytes(c, n)
		e.recordUploadTransfer(c, int64(n))
		d.mu.Lock()
		d.Uploaded += uint64(n)
		d.mu.Unlock()
	}
	return nil
}

func (e *Engine) findCompleted(h hash.Hash) *Download {
	e.mu.RLock()
	disabled := e.cfg.DisableSharing
	e.mu.RUnlock()
	if disabled {
		return nil
	}
	e.mu.RLock()
	d := e.downloads[h]
	e.mu.RUnlock()
	if d == nil {
		e.shareMu.Lock()
		d = e.externalShares[h]
		e.shareMu.Unlock()
	}
	if d == nil {
		return nil
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.State != DownloadComplete || d.Path == "" || d.SharePaused {
		return nil
	}
	return d
}

func (e *Engine) findDownload(h hash.Hash) *Download {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.downloads[h]
}

func (e *Engine) takeCallback(id uint32) hash.Hash {
	e.mu.Lock()
	defer e.mu.Unlock()
	c, ok := e.callbacks[id]
	if !ok {
		return hash.Hash{}
	}
	delete(e.callbacks, id)
	return c.hash
}

func (e *Engine) requestCallback(h hash.Hash, src ed2k.Source) {
	e.mu.Lock()
	if existing, ok := e.callbacks[src.ClientID]; ok && existing.hash == h && time.Since(existing.requestedAt) < 2*time.Minute {
		e.mu.Unlock()
		return
	}
	if len(e.callbacks) > 2048 {
		e.callbacks = make(map[uint32]callbackEntry)
	}
	// Retry the callback request at most every two minutes: a LowID source
	// that was offline or missed the first callback gets another chance when
	// the server returns it again.
	e.callbacks[src.ClientID] = callbackEntry{hash: h, requestedAt: time.Now()}
	srv := e.server
	e.mu.Unlock()
	if srv == nil {
		return
	}
	e.log.Debug("requesting LowID callback", "hash", h.String(), "target", fmt.Sprintf("0x%08X", src.ClientID))
	_ = srv.Send(ed2k.OpCallbackRequest, ed2k.CallbackRequest{ClientID: src.ClientID}.Marshal())
}

func hashPrefix(payload []byte) (hash.Hash, error) {
	var h hash.Hash
	if len(payload) < 16 {
		return h, ed2k.ErrShort
	}
	copy(h[:], payload[:16])
	return h, nil
}

func remoteIP(c net.Conn) string {
	if tcp, ok := c.RemoteAddr().(*net.TCPAddr); ok {
		return tcp.IP.String()
	}
	host, _, err := net.SplitHostPort(c.RemoteAddr().String())
	if err != nil {
		return c.RemoteAddr().String()
	}
	return host
}
