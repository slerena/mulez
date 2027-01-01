package ed2k

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"

	"mulez/internal/hash"
	"mulez/internal/wire"
)

// Client <-> client opcodes.
const (
	OpHello             byte = 0x01
	OpHelloAnswer       byte = 0x4C
	OpEmuleInfo         byte = 0x01 // protocol 0xC5
	OpEmuleInfoAnswer   byte = 0x02 // protocol 0xC5
	OpFileReqAnsNoFil   byte = 0x48
	OpRequestFilename   byte = 0x58
	OpReqFilenameAnswer byte = 0x59
	OpSetReqFileID      byte = 0x4F
	OpFileStatus        byte = 0x50
	OpHashSetRequest    byte = 0x51
	OpHashSetAnswer     byte = 0x52
	OpStartUploadReq    byte = 0x54
	OpAcceptUploadReq   byte = 0x55
	OpCancelTransfer    byte = 0x56
	OpOutOfPartReqs     byte = 0x57
	OpRequestParts      byte = 0x47
	OpSendingPart       byte = 0x46
	OpRequestParts64    byte = 0xA3
	OpRequestSources    byte = 0x81
	OpAnswerSources     byte = 0x82
	OpRequestSources2   byte = 0x83
	OpAnswerSources2    byte = 0x84
	OpSendingPart64     byte = 0xA2
	OpCompressedPart    byte = 0x40
	OpCompressedPart64  byte = 0xA1
	OpQueueRank         byte = 0x5C
	OpQueueRanking      byte = 0x60 // protocol 0xC5
	OpFileDesc          byte = 0x61 // protocol 0xC5 (eMule rating/comment)
	OpReaskFilePing     byte = 0x90
	OpReaskAck          byte = 0x91
	OpFileNotFound      byte = 0x92
	OpQueueFull         byte = 0x93
	OpPortTest          byte = 0xFE
)

// Hello is OP_HELLO.
type Hello struct {
	UserHash   hash.Hash
	ClientID   uint32
	Port       uint16
	Tags       []wire.Tag
	ServerIP   net.IP
	ServerPort uint16
}

func (h Hello) Marshal() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte(16)
	b.Write(h.UserHash[:])
	writeU32(&b, h.ClientID)
	writeU16(&b, h.Port)
	tags, err := wire.WriteTags(h.Tags, false)
	if err != nil {
		return nil, err
	}
	b.Write(tags)
	writeIP(&b, h.ServerIP)
	writeU16(&b, h.ServerPort)
	return b.Bytes(), nil
}

func ParseHello(payload []byte) (*Hello, error) {
	r := bytes.NewReader(payload)
	size, err := r.ReadByte()
	if err != nil || size != 16 {
		return nil, errors.New("ed2k: invalid hello hash size")
	}
	var h hash.Hash
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, ErrShort
	}
	id, err := readU32(r)
	if err != nil {
		return nil, err
	}
	port, err := readU16(r)
	if err != nil {
		return nil, err
	}
	count, err := readU32(r)
	if err != nil {
		return nil, err
	}
	if count > 256 {
		return nil, ErrRange
	}
	tags, err := wire.ReadTags(r, int(count))
	if err != nil {
		return nil, err
	}
	out := &Hello{UserHash: h, ClientID: id, Port: port, Tags: tags}
	if r.Len() >= 6 {
		ip := make(net.IP, 4)
		if _, err := io.ReadFull(r, ip); err == nil {
			out.ServerIP = ip
			out.ServerPort, _ = readU16(r)
		}
	}
	return out, nil
}

// HelloAnswer is OP_HELLOANSWER.
type HelloAnswer struct {
	UserHash   hash.Hash
	ClientID   uint32
	Port       uint16
	Tags       []wire.Tag
	ServerIP   net.IP
	ServerPort uint16
}

func (h HelloAnswer) Marshal() ([]byte, error) {
	var b bytes.Buffer
	b.Write(h.UserHash[:])
	writeU32(&b, h.ClientID)
	writeU16(&b, h.Port)
	tags, err := wire.WriteTags(h.Tags, false)
	if err != nil {
		return nil, err
	}
	b.Write(tags)
	writeIP(&b, h.ServerIP)
	writeU16(&b, h.ServerPort)
	return b.Bytes(), nil
}

func ParseHelloAnswer(payload []byte) (*HelloAnswer, error) {
	r := bytes.NewReader(payload)
	var h hash.Hash
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, ErrShort
	}
	id, err := readU32(r)
	if err != nil {
		return nil, err
	}
	port, err := readU16(r)
	if err != nil {
		return nil, err
	}
	count, err := readU32(r)
	if err != nil {
		return nil, err
	}
	if count > 256 {
		return nil, ErrRange
	}
	tags, err := wire.ReadTags(r, int(count))
	if err != nil {
		return nil, err
	}
	ip := make(net.IP, 4)
	if _, err := io.ReadFull(r, ip); err != nil {
		return nil, ErrShort
	}
	sp, err := readU16(r)
	if err != nil {
		return nil, err
	}
	return &HelloAnswer{UserHash: h, ClientID: id, Port: port, Tags: tags, ServerIP: ip, ServerPort: sp}, nil
}

// FileAnswer is OP_REQFILENAMEANSWER.
type FileAnswer struct {
	Hash hash.Hash
	Size uint32
	Name string
}

func (f FileAnswer) Marshal() ([]byte, error) {
	var b bytes.Buffer
	b.Write(f.Hash[:])
	if err := writeString16(&b, f.Name); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func ParseFileAnswer(payload []byte) (*FileAnswer, error) {
	r := bytes.NewReader(payload)
	var h hash.Hash
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, ErrShort
	}
	name, err := readString16(r)
	if err != nil {
		return nil, err
	}
	return &FileAnswer{Hash: h, Name: name}, nil
}

// FileStatus is OP_FILESTATUS. Parts == 0 means the whole file is available.
type FileStatus struct {
	Hash  hash.Hash
	Parts uint16
	Bits  []byte
}

func (f FileStatus) Marshal() []byte {
	var b bytes.Buffer
	b.Write(f.Hash[:])
	writeU16(&b, f.Parts)
	b.Write(f.Bits)
	return b.Bytes()
}

func ParseFileStatus(payload []byte) (*FileStatus, error) {
	r := bytes.NewReader(payload)
	var h hash.Hash
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, ErrShort
	}
	parts, err := readU16(r)
	if err != nil {
		return nil, err
	}
	n := (int(parts) + 7) / 8
	if r.Len() < n {
		return nil, ErrShort
	}
	bits := make([]byte, n)
	r.Read(bits)
	return &FileStatus{Hash: h, Parts: parts, Bits: bits}, nil
}

// HashSet is OP_HASHSETANSWER.
type HashSet struct {
	Hash   hash.Hash
	Hashes []hash.Hash
}

func (h HashSet) Marshal() []byte {
	var b bytes.Buffer
	b.Write(h.Hash[:])
	writeU16(&b, uint16(len(h.Hashes)))
	for _, p := range h.Hashes {
		b.Write(p[:])
	}
	return b.Bytes()
}

func ParseHashSet(payload []byte) (*HashSet, error) {
	r := bytes.NewReader(payload)
	var h hash.Hash
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, ErrShort
	}
	count, err := readU16(r)
	if err != nil {
		return nil, err
	}
	if int(count)*16 > r.Len() {
		return nil, ErrShort
	}
	out := &HashSet{Hash: h, Hashes: make([]hash.Hash, 0, count)}
	for i := 0; i < int(count); i++ {
		var p hash.Hash
		if _, err := io.ReadFull(r, p[:]); err != nil {
			return nil, ErrShort
		}
		out.Hashes = append(out.Hashes, p)
	}
	return out, nil
}

// RequestParts is OP_REQUESTPARTS (32-bit offsets).
type RequestParts struct {
	Hash   hash.Hash
	Starts [3]uint32
	Ends   [3]uint32
	// Valid marks the slots that are actually requested. Callers that build
	// RequestParts literals without Valid are interpreted by their non-zero
	// start/end values.
	Valid [3]bool
}

// Has reports whether slot i carries a request.
func (r RequestParts) Has(i int) bool {
	if i < 0 || i >= 3 {
		return false
	}
	if r.Valid[0] || r.Valid[1] || r.Valid[2] {
		return r.Valid[i]
	}
	return r.Starts[i] != 0 || r.Ends[i] != 0
}

func (r RequestParts) Marshal() []byte {
	var b bytes.Buffer
	b.Write(r.Hash[:])
	for _, v := range r.Starts {
		writeU32(&b, v)
	}
	for i, v := range r.Ends {
		if !r.Has(i) {
			// Unused slots must be zero on the wire. Sending end+1 here made
			// peers answer with bogus 1-byte chunks at offset 0.
			writeU32(&b, 0)
			continue
		}
		// Wire format uses an exclusive end offset.
		writeU32(&b, v+1)
	}
	return b.Bytes()
}

func ParseRequestParts(payload []byte) (*RequestParts, error) {
	r := bytes.NewReader(payload)
	var h hash.Hash
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, ErrShort
	}
	out := &RequestParts{Hash: h}
	for i := 0; i < 3; i++ {
		v, err := readU32(r)
		if err != nil {
			return nil, ErrShort
		}
		out.Starts[i] = v
	}
	for i := 0; i < 3; i++ {
		v, err := readU32(r)
		if err != nil {
			return nil, ErrShort
		}
		if v > 0 {
			out.Ends[i] = v - 1
			out.Valid[i] = true
		}
	}
	return out, nil
}

// CompressedPart is OP_COMPRESSEDPART (32-bit offsets, eMule protocol). The
// payload carries the compressed size instead of the end offset and a zlib
// stream.
type CompressedPart struct {
	Hash  hash.Hash
	Start uint32
	Size  uint32
	Data  []byte
}

func (c CompressedPart) Marshal() ([]byte, error) {
	if int(c.Size) != len(c.Data) {
		return nil, ErrRange
	}
	var b bytes.Buffer
	b.Write(c.Hash[:])
	writeU32(&b, c.Start)
	writeU32(&b, c.Size)
	b.Write(c.Data)
	return b.Bytes(), nil
}

func ParseCompressedPart(payload []byte) (*CompressedPart, error) {
	r := bytes.NewReader(payload)
	var h hash.Hash
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, ErrShort
	}
	start, err := readU32(r)
	if err != nil {
		return nil, ErrShort
	}
	size, err := readU32(r)
	if err != nil {
		return nil, ErrShort
	}
	if size == 0 || r.Len() == 0 {
		return nil, ErrShort
	}
	data := make([]byte, r.Len())
	if _, err := io.ReadFull(r, data); err != nil {
		return nil, ErrShort
	}
	return &CompressedPart{Hash: h, Start: start, Size: size, Data: data}, nil
}

// CompressedPart64 is OP_COMPRESSEDPART_I64 (64-bit offsets).
type CompressedPart64 struct {
	Hash  hash.Hash
	Start uint64
	Size  uint32
	Data  []byte
}

func (c CompressedPart64) Marshal() ([]byte, error) {
	if int(c.Size) != len(c.Data) {
		return nil, ErrRange
	}
	var b bytes.Buffer
	b.Write(c.Hash[:])
	writeU64(&b, c.Start)
	writeU32(&b, c.Size)
	b.Write(c.Data)
	return b.Bytes(), nil
}

func ParseCompressedPart64(payload []byte) (*CompressedPart64, error) {
	r := bytes.NewReader(payload)
	var h hash.Hash
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, ErrShort
	}
	var startBuf [8]byte
	if _, err := io.ReadFull(r, startBuf[:]); err != nil {
		return nil, ErrShort
	}
	start := binary.LittleEndian.Uint64(startBuf[:])
	size, err := readU32(r)
	if err != nil {
		return nil, ErrShort
	}
	if size == 0 || r.Len() == 0 {
		return nil, ErrShort
	}
	data := make([]byte, r.Len())
	if _, err := io.ReadFull(r, data); err != nil {
		return nil, ErrShort
	}
	return &CompressedPart64{Hash: h, Start: start, Size: size, Data: data}, nil
}

// SendingPart is OP_SENDINGPART (32-bit offsets).
type SendingPart struct {
	Hash  hash.Hash
	Start uint32
	End   uint32
	Data  []byte
}

func (s SendingPart) Marshal() ([]byte, error) {
	var b bytes.Buffer
	b.Write(s.Hash[:])
	writeU32(&b, s.Start)
	// On the wire the end offset is exclusive: a block 0..10239 is sent with
	// end=10240, the way eMule and aMule write it.
	writeU32(&b, s.End+1)
	b.Write(s.Data)
	return b.Bytes(), nil
}

func ParseSendingPart(payload []byte) (*SendingPart, error) {
	r := bytes.NewReader(payload)
	var h hash.Hash
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, ErrShort
	}
	start, err := readU32(r)
	if err != nil {
		return nil, err
	}
	endExclusive, err := readU32(r)
	if err != nil {
		return nil, err
	}
	if endExclusive <= start {
		return nil, ErrShort
	}
	n := int(endExclusive) - int(start)
	if n < 0 || n > r.Len() {
		return nil, ErrShort
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r, data); err != nil {
		return nil, ErrShort
	}
	return &SendingPart{Hash: h, Start: start, End: endExclusive - 1, Data: data}, nil
}

// QueueRanking is OP_QUEUERANKING (eMule protocol).
type QueueRanking struct {
	Rank uint16
}

func (q QueueRanking) Marshal() []byte {
	var b bytes.Buffer
	writeU16(&b, q.Rank)
	b.Write(make([]byte, 10))
	return b.Bytes()
}

func ParseQueueRanking(payload []byte) (*QueueRanking, error) {
	r := bytes.NewReader(payload)
	rank, err := readU16(r)
	if err != nil {
		return nil, err
	}
	return &QueueRanking{Rank: rank}, nil
}

func writeString16(b *bytes.Buffer, s string) error {
	if len(s) > 0xFFFF {
		return ErrRange
	}
	writeU16(b, uint16(len(s)))
	b.WriteString(s)
	return nil
}

func readString16(r *bytes.Reader) (string, error) {
	n, err := readU16(r)
	if err != nil {
		return "", err
	}
	if int(n) > r.Len() {
		return "", ErrShort
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return "", ErrShort
	}
	return string(b), nil
}

var _ = binary.LittleEndian
