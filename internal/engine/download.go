package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/hash"
	"mulez/internal/link"
	"mulez/internal/wire"
)

// Download states.
const (
	DownloadQueued      = "queued"
	DownloadConnecting  = "connecting"
	DownloadQueuedPeer  = "queued_peer"
	DownloadDownloading = "downloading"
	DownloadVerifying   = "verifying"
	DownloadComplete    = "complete"
	DownloadError       = "error"
)

// DownloadSnapshot is the public view of a download.
type DownloadSnapshot struct {
	Hash      string `json:"hash"`
	Name      string `json:"name"`
	Size      uint64 `json:"size"`
	Done      uint64 `json:"done"`
	State     string `json:"state"`
	Error     string `json:"error,omitempty"`
	Parts     int    `json:"parts"`
	PartsDone int    `json:"parts_done"`
	Path      string `json:"path,omitempty"`
}

// Download is one file being downloaded.
type Download struct {
	mu sync.RWMutex

	Hash       hash.Hash
	Name       string
	Size       uint64
	Dir        string
	State      string
	Err        string
	Done       uint64
	Parts      []bool
	PartHashes []hash.Hash
	Path       string
	started    bool
	running    bool
	Sources    []string
	nextSource int
}

func (d *Download) snapshot() DownloadSnapshot {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.snapshotLocked()
}

func (d *Download) snapshotLocked() DownloadSnapshot {
	doneParts := 0
	for _, ok := range d.Parts {
		if ok {
			doneParts++
		}
	}
	return DownloadSnapshot{
		Hash:      d.Hash.String(),
		Name:      d.Name,
		Size:      d.Size,
		Done:      d.Done,
		State:     d.State,
		Error:     d.Err,
		Parts:     len(d.Parts),
		PartsDone: doneParts,
		Path:      d.Path,
	}
}

func (d *Download) setState(state string, err error) {
	d.mu.Lock()
	d.State = state
	if err != nil {
		d.Err = err.Error()
	} else if state != DownloadError {
		d.Err = ""
	}
	d.mu.Unlock()
}

// AddDownload registers a download and asks the connected server for sources.
func (e *Engine) AddDownload(ctx context.Context, h hash.Hash, size uint64, name, dir string) (DownloadSnapshot, error) {
	if size == 0 {
		return DownloadSnapshot{}, errors.New("file size is required")
	}
	if dir == "" {
		dir = e.cfg.DownloadDir
	}
	if dir == "" {
		dir = "./downloads"
	}
	if name == "" {
		name = h.String()
	}
	name = link.SanitizeName(name)

	e.mu.Lock()
	if d, ok := e.downloads[h]; ok {
		s := d.snapshot()
		e.mu.Unlock()
		return s, nil
	}
	parts := int((size + hash.PartSize - 1) / hash.PartSize)
	d := &Download{
		Hash:  h,
		Name:  name,
		Size:  size,
		Dir:   dir,
		State: DownloadQueued,
		Parts: make([]bool, parts),
	}
	e.downloads[h] = d
	e.downloadOrder = append(e.downloadOrder, h)
	e.mu.Unlock()
	e.emitDownloads()

	if err := e.GetSources(h, size); err != nil {
		// The download stays queued so a later connection can ask again.
		e.log.Warn("cannot ask for sources yet", "hash", h.String(), "err", err)
	}
	return d.snapshot(), nil
}

// AddDownloadFromPeer registers a download and immediately tries the source
// reported by a search result. A LowID source goes through the server
// callback path; a HighID source is dialled directly.
func (e *Engine) AddDownloadFromPeer(ctx context.Context, h hash.Hash, size uint64, name, dir string, clientID uint32, port uint16) (DownloadSnapshot, error) {
	snap, err := e.AddDownload(ctx, h, size, name, dir)
	if err != nil {
		return snap, err
	}
	if clientID == 0 || port == 0 {
		return snap, nil
	}
	d := e.findDownload(h)
	if d == nil {
		return snap, nil
	}
	if ed2k.IsLowID(clientID) {
		e.requestCallback(h, ed2k.Source{ClientID: clientID, Port: port})
		return snap, nil
	}
	ip := ed2k.IPFromHighID(clientID)
	e.startDownload(d, net.JoinHostPort(ip.String(), strconv.Itoa(int(port))))
	return e.downloads[h].snapshot(), nil
}

// AddLink parses an ed2k link and registers its file.
func (e *Engine) AddLink(ctx context.Context, raw, dir string) (DownloadSnapshot, error) {
	l, err := link.ParseFile(raw)
	if err != nil {
		return DownloadSnapshot{}, err
	}
	snap, err := e.AddDownload(ctx, l.Hash, l.Size, l.Name, dir)
	if err != nil {
		return snap, err
	}
	d := e.findDownload(l.Hash)
	if d == nil {
		return snap, nil
	}
	for _, src := range l.Sources {
		addr := net.JoinHostPort(src.Addr, strconv.Itoa(int(src.Port)))
		e.startDownload(d, addr)
	}
	return snap, nil
}

// Downloads returns all downloads in insertion order.
func (e *Engine) Downloads() []DownloadSnapshot {
	e.mu.RLock()
	order := append([]hash.Hash(nil), e.downloadOrder...)
	ds := make([]*Download, 0, len(order))
	for _, h := range order {
		if d := e.downloads[h]; d != nil {
			ds = append(ds, d)
		}
	}
	e.mu.RUnlock()
	out := make([]DownloadSnapshot, 0, len(ds))
	for _, d := range ds {
		out = append(out, d.snapshot())
	}
	return out
}

func (e *Engine) emitDownloads() {
	e.emit(Event{Type: "downloads", Downloads: e.Downloads()})
}

func (e *Engine) onFoundSources(h hash.Hash, sources []ed2k.Source) {
	e.mu.RLock()
	d := e.downloads[h]
	e.mu.RUnlock()
	if d == nil {
		return
	}
	for _, src := range sources {
		if ed2k.IsLowID(src.ClientID) {
			// LowID sources cannot be dialled directly: ask the server to
			// tell them to connect to us, and wait for the incoming hello.
			e.requestCallback(h, src)
			continue
		}
		ip := ed2k.IPFromHighID(src.ClientID)
		addr := net.JoinHostPort(ip.String(), strconv.Itoa(int(src.Port)))
		e.startDownload(d, addr)
	}
	e.startNextSource(d)
}

func (e *Engine) startDownload(d *Download, peerAddr string) {
	d.mu.Lock()
	for _, existing := range d.Sources {
		if existing == peerAddr {
			d.mu.Unlock()
			return
		}
	}
	d.Sources = append(d.Sources, peerAddr)
	d.mu.Unlock()
	e.startNextSource(d)
}

// startNextSource picks the next untried source. If none is left, the
// download is marked failed; otherwise a goroutine tries the source.
func (e *Engine) startNextSource(d *Download) {
	d.mu.Lock()
	if d.running || d.State == DownloadComplete {
		d.mu.Unlock()
		return
	}
	if d.nextSource >= len(d.Sources) {
		if len(d.Sources) > 0 {
			d.State = DownloadError
			d.Err = "no reachable sources"
		}
		d.mu.Unlock()
		e.emitDownloads()
		return
	}
	addr := d.Sources[d.nextSource]
	d.nextSource++
	d.running = true
	d.started = true
	d.State = DownloadConnecting
	d.Err = ""
	d.mu.Unlock()
	e.emitDownloads()
	go e.runDownload(d, addr)
}

func (e *Engine) retryOrFail(d *Download, err error) {
	d.mu.Lock()
	d.running = false
	hasMore := d.nextSource < len(d.Sources)
	if !hasMore {
		d.State = DownloadError
		d.Err = err.Error()
	}
	d.mu.Unlock()
	e.emitDownloads()
	if hasMore {
		e.log.Warn("source failed, trying next", "hash", d.Hash.String(), "err", err)
		e.startNextSource(d)
		return
	}
	e.log.Warn("download failed", "hash", d.Hash.String(), "err", err)
}

func (e *Engine) runDownload(d *Download, peerAddr string) {
	conn, err := net.DialTimeout("tcp", peerAddr, 15*time.Second)
	if err != nil {
		e.retryOrFail(d, err)
		return
	}
	defer conn.Close()
	e.runDownloadConn(d, conn, true)
}

// runDownloadConn performs the transfer over an already established peer
// connection. outgoing is false for a server callback, where the remote peer
// connected to us and already sent its hello.
func (e *Engine) runDownloadConn(d *Download, conn net.Conn, outgoing bool) {
	if err := os.MkdirAll(d.Dir, 0o755); err != nil {
		e.retryOrFail(d, err)
		return
	}
	partPath := filepath.Join(d.Dir, d.Hash.String()+".part")
	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		e.retryOrFail(d, err)
		return
	}
	if err := f.Truncate(int64(d.Size)); err != nil {
		f.Close()
		e.retryOrFail(d, err)
		return
	}

	if outgoing {
		err = e.downloadFromPeer(conn, d, f)
	} else {
		err = e.downloadFromPeerIncoming(conn, d, f)
	}
	if err != nil {
		f.Close()
		e.retryOrFail(d, err)
		return
	}

	if err := f.Sync(); err != nil {
		f.Close()
		e.retryOrFail(d, err)
		return
	}
	if err := f.Close(); err != nil {
		e.retryOrFail(d, err)
		return
	}

	d.setState(DownloadVerifying, nil)
	e.emitDownloads()
	if err := verifyFile(partPath, d.Size, d.Hash); err != nil {
		e.retryOrFail(d, err)
		return
	}
	final, err := finalPath(d.Dir, d.Name, d.Hash)
	if err != nil {
		e.retryOrFail(d, err)
		return
	}
	if err := os.Rename(partPath, final); err != nil {
		e.retryOrFail(d, err)
		return
	}
	d.mu.Lock()
	d.State = DownloadComplete
	d.Done = d.Size
	d.Path = final
	d.running = false
	for i := range d.Parts {
		d.Parts[i] = true
	}
	d.mu.Unlock()
	e.emitDownloads()
	e.log.Info("download complete", "hash", d.Hash.String(), "path", final)
}

func (e *Engine) downloadFromPeer(conn net.Conn, d *Download, f *os.File) error {
	// Hello.
	clientID := e.Status().ClientID
	hello, err := ed2k.Hello{
		UserHash: e.cfg.UserHash,
		ClientID: clientID,
		Port:     e.cfg.ListenPort,
		Tags: []wire.Tag{
			wire.NewTagString(ed2k.TagClientName, e.cfg.ClientName),
			wire.NewTagUint32(ed2k.TagClientVersion, 0x3C),
			wire.NewTagUint32(ed2k.TagClientUDPPorts, 0),
			wire.NewTagUint32(ed2k.TagClientMisc1, 0),
			wire.NewTagUint32(ed2k.TagClientMisc2, 0),
			wire.NewTagUint32(ed2k.TagClientEMuleVer, (uint32(ed2k.SoftwareAMule)<<24)|0x00010000),
		},
	}.Marshal()
	if err != nil {
		return err
	}
	if err := sendPeer(conn, wire.ProtocolED2K, ed2k.OpHello, hello); err != nil {
		return err
	}
	if _, err := readUntil(conn, ed2k.OpHelloAnswer); err != nil {
		return fmt.Errorf("hello answer: %w", err)
	}
	_ = e.sendEmuleInfo(conn)
	return e.downloadFile(conn, d, f)
}

// downloadFromPeerIncoming handles a callback: the uploader connected to us
// and already sent its hello, so we only answer it and start requesting.
func (e *Engine) downloadFromPeerIncoming(conn net.Conn, d *Download, f *os.File) error {
	if err := e.sendHelloAnswer(conn); err != nil {
		return err
	}
	_ = e.sendEmuleInfo(conn)
	return e.downloadFile(conn, d, f)
}

func (e *Engine) downloadFile(conn net.Conn, d *Download, f *os.File) error {
	// File name and size.
	if err := sendPeer(conn, wire.ProtocolED2K, ed2k.OpRequestFilename, hashBytes(d.Hash)); err != nil {
		return err
	}
	p, err := readUntil(conn, ed2k.OpReqFilenameAnswer)
	if err != nil {
		return fmt.Errorf("file answer: %w", err)
	}
	fa, err := ed2k.ParseFileAnswer(p.Payload)
	if err != nil {
		return err
	}
	if fa.Size != 0 && uint64(fa.Size) != d.Size {
		return fmt.Errorf("peer size %d != expected %d", fa.Size, d.Size)
	}

	// Part status.
	if err := sendPeer(conn, wire.ProtocolED2K, ed2k.OpSetReqFileID, hashBytes(d.Hash)); err != nil {
		return err
	}
	p, err = readUntil(conn, ed2k.OpFileStatus)
	if err != nil {
		return fmt.Errorf("file status: %w", err)
	}
	fs, err := ed2k.ParseFileStatus(p.Payload)
	if err != nil {
		return err
	}
	if fs.Parts != 0 && !allPartsAvailable(fs) {
		return errors.New("peer has no complete copy of the file")
	}

	// Hashset.
	if err := sendPeer(conn, wire.ProtocolED2K, ed2k.OpHashSetRequest, hashBytes(d.Hash)); err != nil {
		return err
	}
	p, err = readUntil(conn, ed2k.OpHashSetAnswer)
	if err != nil {
		return fmt.Errorf("hashset: %w", err)
	}
	hs, err := ed2k.ParseHashSet(p.Payload)
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.PartHashes = hs.Hashes
	d.mu.Unlock()

	// Request an upload slot.
	if err := sendPeer(conn, wire.ProtocolED2K, ed2k.OpStartUploadReq, hashBytes(d.Hash)); err != nil {
		return err
	}
	if err := waitForUploadSlot(conn, d, e); err != nil {
		return err
	}

	// Download parts.
	partCount := int((d.Size + hash.PartSize - 1) / hash.PartSize)
	for i := 0; i < partCount; i++ {
		partStart := uint64(i) * hash.PartSize
		partEnd := partStart + hash.PartSize
		if partEnd > d.Size {
			partEnd = d.Size
		}
		if err := e.downloadPart(conn, d, f, i, partStart, partEnd-1); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) downloadPart(conn net.Conn, d *Download, f *os.File, partIndex int, partStart, partEnd uint64) error {
	for blockStart := partStart; blockStart <= partEnd; {
		req := ed2k.RequestParts{Hash: d.Hash}
		count := 0
		for count < 3 && blockStart <= partEnd {
			blockEnd := blockStart + hash.BlockSize - 1
			if blockEnd > partEnd {
				blockEnd = partEnd
			}
			req.Starts[count] = uint32(blockStart)
			req.Ends[count] = uint32(blockEnd)
			count++
			blockStart = blockEnd + 1
		}
		if err := sendPeer(conn, wire.ProtocolED2K, ed2k.OpRequestParts, req.Marshal()); err != nil {
			return err
		}
		for j := 0; j < count; j++ {
			p, err := readUntil(conn, ed2k.OpSendingPart)
			if err != nil {
				return fmt.Errorf("part %d block %d: %w", partIndex, j, err)
			}
			sp, err := ed2k.ParseSendingPart(p.Payload)
			if err != nil {
				return err
			}
			if sp.Hash != d.Hash {
				return errors.New("block for a different file")
			}
			if sp.Start != req.Starts[j] || sp.End != req.Ends[j] {
				return fmt.Errorf("unexpected block %d-%d, wanted %d-%d", sp.Start, sp.End, req.Starts[j], req.Ends[j])
			}
			if _, err := f.WriteAt(sp.Data, int64(sp.Start)); err != nil {
				return err
			}
			d.mu.Lock()
			d.Done += uint64(len(sp.Data))
			d.State = DownloadDownloading
			done := d.Done
			d.mu.Unlock()
			e.emitDownloads()
			_ = done
		}
	}

	// Verify this part.
	if partIndex < len(d.PartHashes) {
		want := d.PartHashes[partIndex]
		got, err := hashPart(f, int64(partStart), int64(partEnd-partStart+1))
		if err != nil {
			return err
		}
		if got != want {
			return fmt.Errorf("part %d hash mismatch: got %s want %s", partIndex, got, want)
		}
	}
	d.mu.Lock()
	if partIndex < len(d.Parts) {
		d.Parts[partIndex] = true
	}
	d.mu.Unlock()
	e.emitDownloads()
	return nil
}

func waitForUploadSlot(conn net.Conn, d *Download, e *Engine) error {
	for {
		p, err := readPacket(conn)
		if err != nil {
			return err
		}
		switch p.Opcode {
		case ed2k.OpAcceptUploadReq:
			return nil
		case ed2k.OpQueueRanking:
			q, _ := ed2k.ParseQueueRanking(p.Payload)
			d.mu.Lock()
			d.State = DownloadQueuedPeer
			d.mu.Unlock()
			e.emitDownloads()
			if q != nil {
				e.log.Debug("peer queue rank", "hash", d.Hash.String(), "rank", q.Rank)
			}
		case ed2k.OpOutOfPartReqs:
			// Go back to the queue and ask again.
			if err := sendPeer(conn, wire.ProtocolED2K, ed2k.OpStartUploadReq, hashBytes(d.Hash)); err != nil {
				return err
			}
		case ed2k.OpCancelTransfer:
			return errors.New("peer cancelled the transfer")
		default:
			// Ignore eMule info and other control packets.
		}
	}
}

func readUntil(conn net.Conn, opcode byte) (*wire.Packet, error) {
	for {
		p, err := readPacket(conn)
		if err != nil {
			return nil, err
		}
		if p.Opcode == opcode {
			return p, nil
		}
		if p.Opcode == ed2k.OpFileReqAnsNoFil {
			return nil, errors.New("peer does not have the file")
		}
	}
}

func readPacket(conn net.Conn) (*wire.Packet, error) {
	conn.SetReadDeadline(time.Now().Add(2 * time.Minute))
	p, err := wire.ReadTCP(conn)
	if err != nil {
		return nil, err
	}
	if p.IsPacked() {
		u, err := p.Unpack(wire.MaxDecompressed, wire.ProtocolED2K)
		if err != nil {
			return nil, err
		}
		p = u
	}
	return p, nil
}

func sendPeer(conn net.Conn, protocol, opcode byte, payload []byte) error {
	p := &wire.Packet{Protocol: protocol, Opcode: opcode, Payload: payload}
	raw, err := p.MarshalTCP()
	if err != nil {
		return err
	}
	conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	_, err = conn.Write(raw)
	return err
}

func hashBytes(h hash.Hash) []byte {
	b := make([]byte, 16)
	copy(b, h[:])
	return b
}

func allPartsAvailable(fs *ed2k.FileStatus) bool {
	if fs.Parts == 0 {
		return true
	}
	for i := 0; i < int(fs.Parts); i++ {
		byteIdx := i / 8
		if byteIdx >= len(fs.Bits) {
			return false
		}
		if fs.Bits[byteIdx]&(1<<uint(i%8)) == 0 {
			return false
		}
	}
	return true
}

func hashPart(f *os.File, offset, size int64) (hash.Hash, error) {
	h := hash.Sum(nil)
	buf := make([]byte, 1<<20)
	var all []byte
	remaining := size
	pos := offset
	for remaining > 0 {
		n := int64(len(buf))
		if remaining < n {
			n = remaining
		}
		read, err := f.ReadAt(buf[:n], pos)
		if err != nil && err != io.EOF {
			return h, err
		}
		if read == 0 {
			return h, io.ErrUnexpectedEOF
		}
		all = append(all, buf[:read]...)
		pos += int64(read)
		remaining -= int64(read)
	}
	return hash.Sum(all), nil
}

func verifyFile(path string, size uint64, want hash.Hash) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	got, _, err := hash.File(f, size)
	if err != nil {
		return err
	}
	if !got.Equal(want) {
		return fmt.Errorf("file hash mismatch: got %s want %s", got, want)
	}
	return nil
}

func finalPath(dir, name string, h hash.Hash) (string, error) {
	name = link.SanitizeName(name)
	if name == "" {
		name = h.String()
	}
	path := filepath.Join(dir, name)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return path, nil
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 1; i < 1000; i++ {
		candidate := filepath.Join(dir, fmt.Sprintf("%s.%d%s", base, i, ext))
		if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
			return candidate, nil
		}
	}
	return "", errors.New("cannot find a free destination name")
}
