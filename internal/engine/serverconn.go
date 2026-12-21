package engine

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/hash"
	"mulez/internal/wire"
)

// ServerConn is one TCP connection to an eD2k server.
type ServerConn struct {
	e            *Engine
	conn         net.Conn
	addr         string
	wmu          sync.Mutex
	closed       atomic.Bool
	lastActivity atomic.Int64
}

func newServerConn(ctx context.Context, e *Engine, addr string) (*ServerConn, error) {
	d := net.Dialer{Timeout: 12 * time.Second, KeepAlive: 30 * time.Second}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("connect %s: %w", addr, err)
	}
	sc := &ServerConn{e: e, conn: c, addr: addr}
	sc.lastActivity.Store(time.Now().Unix())
	if err := sc.sendLogin(); err != nil {
		c.Close()
		return nil, err
	}
	return sc, nil
}

func (s *ServerConn) sendLogin() error {
	flags := ed2k.CapNewTags | ed2k.CapUnicode | ed2k.CapLargeFile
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
				s.e.onDisconnected(s, nil)
				return
			}
			s.e.log.Debug("server read failed", "addr", s.addr, "err", err)
			s.e.onDisconnected(s, err)
			return
		}
		if p.IsPacked() {
			u, err := p.Unpack(wire.MaxDecompressed, wire.ProtocolED2K)
			if err != nil {
				s.e.onDisconnected(s, fmt.Errorf("decompress server packet: %w", err))
				return
			}
			p = u
		}
		s.lastActivity.Store(time.Now().Unix())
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
		s.e.onServerIdent(tagString(v.Tags, ed2k.TagServerName), tagString(v.Tags, ed2k.TagServerDesc), tagString(v.Tags, ed2k.TagServerVer))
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
		if len(v.Results) > 0 {
			for _, t := range v.Results[0].Tags {
				s.e.log.Debug("search tag", "name", t.Name, "name_id", t.NameID, "type", t.Type, "uint", t.Uint, "str", t.Str)
			}
		}
		s.e.onSearchResultsFor(s.e.currentED2KSearchID(), results)
		return nil

	case ed2k.OpFoundSources:
		v, err := ed2k.ParseFoundSources(p.Payload)
		if err != nil {
			return err
		}
		s.e.log.Debug("sources received", "hash", v.Hash.String(), "count", len(v.Sources))
		s.e.log.Debug("found sources raw", "bytes", len(p.Payload), "payload", hex.EncodeToString(p.Payload))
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

	case ed2k.OpCallbackFailed:
		if len(p.Payload) >= 4 {
			id := binary.LittleEndian.Uint32(p.Payload[:4])
			s.e.mu.Lock()
			delete(s.e.callbacks, id)
			s.e.mu.Unlock()
		}
		s.e.log.Debug("server callback failed", "addr", s.addr)
		return nil

	case ed2k.OpServerMessage:
		if len(p.Payload) >= 2 {
			n := int(binary.LittleEndian.Uint16(p.Payload[:2]))
			if n <= len(p.Payload)-2 {
				text := string(p.Payload[2 : 2+n])
				s.e.log.Info("server message", "text", text)
				s.e.onServerMessage(text)
			}
		}
		return nil

	case ed2k.OpServerList:
		v, err := ed2k.ParseServerList(p.Payload)
		if err != nil {
			return err
		}
		s.e.log.Debug("server list received", "count", len(v.Servers))
		s.e.handleServerList(v)
		return nil

	default:
		s.e.log.Debug("unhandled server opcode", "opcode", fmt.Sprintf("0x%02X", p.Opcode), "bytes", len(p.Payload))
		return nil
	}
}

func (s *ServerConn) keepaliveLoop() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	lastOffer := time.Now()
	for range ticker.C {
		if time.Since(lastOffer) >= 10*time.Minute {
			lastOffer = time.Now()
			go s.e.offerFiles()
		}
		if s.closed.Load() {
			return
		}
		if time.Since(time.Unix(s.lastActivity.Load(), 0)) < 90*time.Second {
			continue
		}
		// OP_OFFERFILES with zero files is the same keepalive ping eMule/aMule
		// uses when there has been no server traffic for a while.
		if err := s.Send(ed2k.OpOfferFiles, []byte{0, 0, 0, 0}); err != nil {
			s.Close()
			s.e.onDisconnected(s, fmt.Errorf("server keepalive: %w", err))
			return
		}
		// Extend the read deadline as well: a healthy but quiet server should
		// not be disconnected just because it has no status updates to send.
		_ = s.conn.SetReadDeadline(time.Now().Add(5 * time.Minute))
		s.lastActivity.Store(time.Now().Unix())
		s.e.log.Debug("server keepalive sent", "addr", s.addr)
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
		numeric := t.Name == "" && t.NameID == id
		compact := len(t.Name) == 1 && t.Name[0] == id
		if numeric || compact {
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
	name := tagString(r.Tags, ed2k.TagFileName)
	sources := int(tagUint(r.Tags, ed2k.TagFileSources))
	if sources == 0 && r.ClientID != 0 {
		// The server always names at least the reporting peer.
		sources = 1
	}
	return SearchResult{
		Hash:     r.Hash.String(),
		Name:     name,
		Size:     size,
		Type:     normalizeFileType(tagString(r.Tags, ed2k.TagFileType), name),
		Network:  "eD2k",
		Sources:  sources,
		ClientID: r.ClientID,
		Port:     r.Port,
	}
}

func normalizeFileType(kind, name string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "audio":
		return "Audio"
	case "video":
		return "Vídeo"
	case "image":
		return "Imagen"
	case "doc", "document":
		return "Documento"
	case "pro", "program":
		return "Programa"
	case "arc", "archive":
		return "Archivo comprimido"
	case "cd", "iso":
		return "Imagen de disco"
	case "emulecollection":
		return "Colección"
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp4", ".mkv", ".avi", ".mov", ".wmv", ".flv", ".webm", ".m4v", ".mpg", ".mpeg", ".ts", ".vob":
		return "Vídeo"
	case ".mp3", ".flac", ".ogg", ".wav", ".m4a", ".aac", ".wma", ".opus", ".ape":
		return "Audio"
	case ".jpg", ".jpeg", ".png", ".gif", ".bmp", ".webp", ".tiff", ".svg":
		return "Imagen"
	case ".pdf", ".doc", ".docx", ".txt", ".epub", ".cbz", ".cbr", ".rtf", ".odt", ".xls", ".xlsx", ".ppt", ".pptx":
		return "Documento"
	case ".exe", ".msi", ".dmg", ".pkg", ".apk", ".deb", ".rpm", ".appimage":
		return "Programa"
	case ".zip", ".rar", ".7z", ".tar", ".gz", ".bz2", ".xz", ".zst":
		return "Archivo comprimido"
	case ".iso", ".img", ".bin", ".cue", ".nrg":
		return "Imagen de disco"
	}
	if kind = strings.TrimSpace(kind); kind != "" {
		return kind
	}
	return "Otro"
}

func peerUDPPort(tags []wire.Tag) uint16 {
	return uint16(tagUint(tags, ed2k.TagClientUDPPorts) & 0xFFFF)
}

func peerUDPVersion(tags []wire.Tag) uint8 {
	return uint8((tagUint(tags, ed2k.TagClientMisc1) >> 24) & 0x0F)
}

func tagUintNamed(tags []wire.Tag, name string) uint64 {
	for _, t := range tags {
		if t.Name != "" && strings.EqualFold(t.Name, name) {
			switch t.Type {
			case wire.TagUint8, wire.TagUint16, wire.TagUint32, wire.TagUint64:
				return t.Uint
			}
		}
	}
	return 0
}

func tagUint(tags []wire.Tag, id byte) uint64 {
	for _, t := range tags {
		numeric := t.Name == "" && t.NameID == id
		compact := len(t.Name) == 1 && t.Name[0] == id
		if numeric || compact {
			switch t.Type {
			case wire.TagUint8, wire.TagUint16, wire.TagUint32, wire.TagUint64:
				return t.Uint
			}
		}
	}
	return 0
}

// OfferFiles publishes the current shared-file list to the connected server.
func (s *ServerConn) OfferFiles() error {
	files := s.e.Sharing().Files
	if len(files) == 0 {
		return nil
	}
	s.e.mu.RLock()
	status := s.e.status
	s.e.mu.RUnlock()
	// eD2k servers accept several offers; sending chunks avoids dropping files
	// when the share list is long.
	const chunkSize = 100
	for start := 0; start < len(files); start += chunkSize {
		end := start + chunkSize
		if end > len(files) {
			end = len(files)
		}
		if err := s.offerFilesChunk(files[start:end], status); err != nil {
			return err
		}
	}
	return nil
}

func (s *ServerConn) offerFilesChunk(files []SharedFile, status Status) error {
	body := make([]byte, 4)
	count := 0
	for _, f := range files {
		if f.Paused {
			continue
		}
		h, err := hash.Parse(f.Hash)
		if err != nil {
			continue
		}
		body = append(body, h[:]...)
		var tmp [4]byte
		binary.LittleEndian.PutUint32(tmp[:], status.ClientID)
		body = append(body, tmp[:]...)
		binary.LittleEndian.PutUint16(tmp[:2], s.e.cfg.ListenPort)
		body = append(body, tmp[:2]...)
		tags := []wire.Tag{
			wire.NewTagString(0x01, f.Name),
			wire.NewTagUint32(0x02, uint32(f.Size)),
			wire.NewTagString(0x03, kadFileType(f.Name)),
		}
		if f.Size > 0xFFFFFFFF {
			tags = append(tags, wire.NewTagUint32(0x3A, uint32(f.Size>>32)))
		}
		binary.LittleEndian.PutUint32(tmp[:], uint32(len(tags)))
		body = append(body, tmp[:]...)
		for _, t := range tags {
			raw, err := t.Marshal(false)
			if err != nil {
				return err
			}
			body = append(body, raw...)
		}
		count++
	}
	if count == 0 {
		return nil
	}
	binary.LittleEndian.PutUint32(body[:4], uint32(count))
	return s.Send(ed2k.OpOfferFiles, body)
}

func (e *Engine) offerFiles() {
	e.mu.RLock()
	c := e.server
	e.mu.RUnlock()
	if c == nil {
		return
	}
	if err := c.OfferFiles(); err != nil {
		e.log.Debug("offer files failed", "err", err)
	}
}
