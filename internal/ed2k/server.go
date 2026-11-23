// Package ed2k contains the eD2k server and peer packet layouts used by MuleZ.
//
// It deliberately implements only the subset needed by the daemon. The full
// opcode tables live in docs/PROTOCOLO-ED2K.md. aMule was used as a protocol
// reference; no aMule code is copied here.
package ed2k

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"

	"mulez/internal/hash"
	"mulez/internal/wire"
)

// eD2k protocol bytes and opcodes.
const (
	Protocol      byte = wire.ProtocolED2K
	ProtocolEMule byte = wire.ProtocolEMule

	// Client -> server (TCP).
	OpLoginRequest    byte = 0x01
	OpGetServerList   byte = 0x14
	OpOfferFiles      byte = 0x15
	OpSearchRequest   byte = 0x16
	OpDisconnect      byte = 0x18
	OpGetSources      byte = 0x19
	OpCallbackRequest byte = 0x1C
	OpQueryMore       byte = 0x21
	OpGetSourcesObfu  byte = 0x23

	// Server -> client (TCP).
	OpServerList       byte = 0x32
	OpSearchResult     byte = 0x33
	OpServerStatus     byte = 0x34
	OpCallbackIncoming byte = 0x35
	OpCallbackFailed   byte = 0x36
	OpServerMessage    byte = 0x38
	OpIDChange         byte = 0x40
	OpServerIdent      byte = 0x41
	OpFoundSources     byte = 0x42
	OpFoundSourcesObfu byte = 0x44

	// Server UDP.
	OpGlobSearchReq   byte = 0x98
	OpGlobSearchReq2  byte = 0x92
	OpGlobSearchReq3  byte = 0x90
	OpGlobSearchRes   byte = 0x99
	OpGlobGetSources  byte = 0x9A
	OpGlobGetSources2 byte = 0x94
	OpGlobFoundSource byte = 0x9B

	// Server tags.
	TagServerName   byte = 0x01
	TagServerDesc   byte = 0x0B
	TagServerPing   byte = 0x0C
	TagServerFail   byte = 0x0D
	TagServerPref   byte = 0x0E
	TagServerUsers  byte = 0x85 // reused by some servers; see ServerTags.h
	TagServerMaxU   byte = 0x87
	TagServerSoft   byte = 0x88
	TagServerHard   byte = 0x89
	TagServerLast   byte = 0x90
	TagServerVer    byte = 0x91
	TagServerUDPFlg byte = 0x92
	TagServerAux    byte = 0x93
	TagServerLowID  byte = 0x94
	TagServerUDPKey byte = 0x95

	// File tags.
	TagFileName    byte = 0x01
	TagFileSize    byte = 0x02
	TagFileSizeHi  byte = 0x3A
	TagFileType    byte = 0x03
	TagFileFormat  byte = 0x04
	TagFileSources byte = 0x15

	// Client tags.
	TagClientName     byte = 0x01
	TagClientPort     byte = 0x0F
	TagClientVersion  byte = 0x11
	TagClientFlags    byte = 0x20
	TagClientUDPPorts byte = 0xF9
	TagClientMisc1    byte = 0xFA
	TagClientEMuleVer byte = 0xFB
	TagClientMisc2    byte = 0xFE

	// Server capability flags.
	CapZlib      uint32 = 0x0001
	CapAuxPort   uint32 = 0x0004
	CapNewTags   uint32 = 0x0008
	CapUnicode   uint32 = 0x0010
	CapLargeFile uint32 = 0x0100

	// Client software IDs.
	SoftwareEMule byte = 0x00
	SoftwareAMule byte = 0x03

	// HighestLowID: IDs below this are LowID.
	HighestLowID uint32 = 0x01000000

	// MaxCount guards list parsers.
	MaxCount = 1 << 20
)

var (
	ErrShort = errors.New("ed2k: short packet")
	ErrRange = errors.New("ed2k: value out of range")
)

// IsLowID reports whether an eD2k client ID is a LowID.
func IsLowID(id uint32) bool { return id < HighestLowID }

// HighIDFromIP builds the eD2k HighID for an IPv4 address. eD2k stores the
// address as a little-endian uint32 (the same value the server assigns in
// OP_IDCHANGE), not in network byte order.
func HighIDFromIP(ip net.IP) uint32 {
	v4 := ip.To4()
	if v4 == nil {
		return 0
	}
	return binary.LittleEndian.Uint32(v4)
}

// IPFromHighID returns the IPv4 address encoded in an eD2k HighID.
func IPFromHighID(id uint32) net.IP {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], id)
	return net.IP(b[:])
}

// LoginRequest is OP_LOGINREQUEST.
type LoginRequest struct {
	UserHash hash.Hash
	ClientID uint32
	Port     uint16
	Tags     []wire.Tag
}

func (l LoginRequest) Marshal() ([]byte, error) {
	var b bytes.Buffer
	b.Write(l.UserHash[:])
	writeU32(&b, l.ClientID)
	writeU16(&b, l.Port)
	tags, err := wire.WriteTags(l.Tags, false)
	if err != nil {
		return nil, err
	}
	b.Write(tags)
	return b.Bytes(), nil
}

func ParseLoginRequest(payload []byte) (*LoginRequest, error) {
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
		return nil, fmt.Errorf("%w: tag count %d", ErrRange, count)
	}
	tags, err := wire.ReadTags(r, int(count))
	if err != nil {
		return nil, err
	}
	return &LoginRequest{UserHash: h, ClientID: id, Port: port, Tags: tags}, nil
}

// IDChange is OP_IDCHANGE.
type IDChange struct {
	ClientID        uint32
	TCPFlags        uint32
	AuxPort         uint32
	ReportedIP      net.IP
	ObfuscationPort uint32
}

func (i IDChange) Marshal() []byte {
	var b bytes.Buffer
	writeU32(&b, i.ClientID)
	writeU32(&b, i.TCPFlags)
	// The optional fields form a fixed sequence: aux port, reported IP,
	// obfuscation port. If a later field is present, the earlier ones must be
	// written too, even when their value is zero.
	if i.AuxPort != 0 || i.ReportedIP != nil {
		writeU32(&b, i.AuxPort)
	}
	if i.ReportedIP != nil {
		writeIP(&b, i.ReportedIP)
		if i.ObfuscationPort != 0 {
			writeU32(&b, i.ObfuscationPort)
		}
	}
	return b.Bytes()
}

func ParseIDChange(payload []byte) (*IDChange, error) {
	r := bytes.NewReader(payload)
	id, err := readU32(r)
	if err != nil {
		return nil, err
	}
	out := &IDChange{ClientID: id}
	// Older servers send only the new ID; the flags and the rest are optional.
	if r.Len() < 4 {
		return out, nil
	}
	out.TCPFlags, _ = readU32(r)
	if r.Len() >= 4 {
		out.AuxPort, _ = readU32(r)
	}
	if r.Len() >= 4 {
		ip := make(net.IP, 4)
		r.Read(ip)
		out.ReportedIP = ip
	}
	if r.Len() >= 4 {
		out.ObfuscationPort, _ = readU32(r)
	}
	return out, nil
}

// ServerIdent is OP_SERVERIDENT.
type ServerIdent struct {
	Hash hash.Hash
	IP   net.IP
	Port uint16
	Tags []wire.Tag
}

func (s ServerIdent) Marshal() ([]byte, error) {
	var b bytes.Buffer
	b.Write(s.Hash[:])
	writeIP(&b, s.IP)
	writeU16(&b, s.Port)
	tags, err := wire.WriteTags(s.Tags, false)
	if err != nil {
		return nil, err
	}
	b.Write(tags)
	return b.Bytes(), nil
}

func ParseServerIdent(payload []byte) (*ServerIdent, error) {
	r := bytes.NewReader(payload)
	var h hash.Hash
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, ErrShort
	}
	ip := make(net.IP, 4)
	if _, err := io.ReadFull(r, ip); err != nil {
		return nil, ErrShort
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
		return nil, fmt.Errorf("%w: tag count %d", ErrRange, count)
	}
	tags, err := wire.ReadTags(r, int(count))
	if err != nil {
		return nil, err
	}
	return &ServerIdent{Hash: h, IP: ip, Port: port, Tags: tags}, nil
}

// ServerStatus is OP_SERVERSTATUS.
type ServerStatus struct {
	Users uint32
	Files uint32
}

func (s ServerStatus) Marshal() []byte {
	var b bytes.Buffer
	writeU32(&b, s.Users)
	writeU32(&b, s.Files)
	return b.Bytes()
}

func ParseServerStatus(payload []byte) (*ServerStatus, error) {
	r := bytes.NewReader(payload)
	users, err := readU32(r)
	if err != nil {
		return nil, err
	}
	files, err := readU32(r)
	if err != nil {
		return nil, err
	}
	return &ServerStatus{Users: users, Files: files}, nil
}

// SearchResult is one file in OP_SEARCHRESULT.
type SearchResult struct {
	Hash     hash.Hash
	ClientID uint32
	Port     uint16
	Tags     []wire.Tag
}

// SearchResponse is OP_SEARCHRESULT.
type SearchResponse struct {
	Results []SearchResult
}

func (s SearchResponse) Marshal() ([]byte, error) {
	var b bytes.Buffer
	writeU32(&b, uint32(len(s.Results)))
	for _, r := range s.Results {
		b.Write(r.Hash[:])
		writeU32(&b, r.ClientID)
		writeU16(&b, r.Port)
		tags, err := wire.WriteTags(r.Tags, false)
		if err != nil {
			return nil, err
		}
		b.Write(tags)
	}
	return b.Bytes(), nil
}

func ParseSearchResponse(payload []byte) (*SearchResponse, error) {
	r := bytes.NewReader(payload)
	count, err := readU32(r)
	if err != nil {
		return nil, err
	}
	if count > 10_000 {
		return nil, fmt.Errorf("%w: result count %d", ErrRange, count)
	}
	out := &SearchResponse{Results: make([]SearchResult, 0, count)}
	for i := uint32(0); i < count; i++ {
		result, err := readSearchResult(r)
		if err != nil {
			return nil, err
		}
		out.Results = append(out.Results, *result)
	}
	return out, nil
}

// ParseSearchResultOne decodes a single result, as used by UDP OP_GLOBSEARCHRES.
func (r SearchResult) MarshalOne() ([]byte, error) {
	var b bytes.Buffer
	b.Write(r.Hash[:])
	writeU32(&b, r.ClientID)
	writeU16(&b, r.Port)
	tags, err := wire.WriteTags(r.Tags, false)
	if err != nil {
		return nil, err
	}
	b.Write(tags)
	return b.Bytes(), nil
}

func ParseSearchResultOne(payload []byte) (*SearchResult, error) {
	return readSearchResult(bytes.NewReader(payload))
}

func readSearchResult(r *bytes.Reader) (*SearchResult, error) {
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
	tagCount, err := readU32(r)
	if err != nil {
		return nil, err
	}
	if tagCount > 256 {
		return nil, fmt.Errorf("%w: tag count %d", ErrRange, tagCount)
	}
	tags, err := wire.ReadTags(r, int(tagCount))
	if err != nil {
		return nil, err
	}
	return &SearchResult{Hash: h, ClientID: id, Port: port, Tags: tags}, nil
}

// Source is one peer in OP_FOUNDSOURCES.
type Source struct {
	ClientID uint32
	Port     uint16
}

// FoundSources is OP_FOUNDSOURCES.
type FoundSources struct {
	Hash    hash.Hash
	Sources []Source
}

func (f FoundSources) Marshal() []byte {
	var b bytes.Buffer
	b.Write(f.Hash[:])
	b.WriteByte(byte(len(f.Sources)))
	for _, s := range f.Sources {
		// The wire carries the four IPv4 octets in network order; ClientID
		// stores the little-endian eD2k value.
		var ip [4]byte
		binary.LittleEndian.PutUint32(ip[:], s.ClientID)
		b.Write(ip[:])
		writeU16(&b, s.Port)
	}
	return b.Bytes()
}

func ParseFoundSources(payload []byte) (*FoundSources, error) {
	r := bytes.NewReader(payload)
	var h hash.Hash
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, ErrShort
	}
	count, err := r.ReadByte()
	if err != nil {
		return nil, ErrShort
	}
	out := &FoundSources{Hash: h, Sources: make([]Source, 0, count)}
	for i := 0; i < int(count); i++ {
		var ip [4]byte
		if _, err := io.ReadFull(r, ip[:]); err != nil {
			return nil, err
		}
		port, err := readU16(r)
		if err != nil {
			return nil, err
		}
		out.Sources = append(out.Sources, Source{ClientID: binary.LittleEndian.Uint32(ip[:]), Port: port})
	}
	return out, nil
}

// GetSources is OP_GETSOURCES.
type GetSources struct {
	Hash    hash.Hash
	Size    uint64
	HasSize bool
}

func (g GetSources) Marshal() []byte {
	var b bytes.Buffer
	b.Write(g.Hash[:])
	if g.HasSize {
		if g.Size > 0xFFFFFFFF {
			writeU32(&b, 0)
			writeU64(&b, g.Size)
		} else {
			writeU32(&b, uint32(g.Size))
		}
	}
	return b.Bytes()
}

func ParseGetSources(payload []byte) (*GetSources, error) {
	r := bytes.NewReader(payload)
	var h hash.Hash
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, ErrShort
	}
	out := &GetSources{Hash: h}
	if r.Len() >= 4 {
		v, _ := readU32(r)
		out.HasSize = true
		out.Size = uint64(v)
		if v == 0 && r.Len() >= 8 {
			out.Size, _ = readU64(r)
		}
	}
	return out, nil
}

// BuildSearchRequest encodes the legacy simple-string search tree.
func BuildSearchRequest(query string) ([]byte, error) {
	if len(query) > 0xFFFF {
		return nil, ErrRange
	}
	var b bytes.Buffer
	b.WriteByte(0x01)
	writeU16(&b, uint16(len(query)))
	b.WriteString(query)
	return b.Bytes(), nil
}

// CallbackRequest is OP_CALLBACKREQUEST.
type CallbackRequest struct {
	ClientID uint32
}

func (c CallbackRequest) Marshal() []byte {
	var b bytes.Buffer
	writeU32(&b, c.ClientID)
	return b.Bytes()
}

func ParseCallbackRequest(payload []byte) (*CallbackRequest, error) {
	r := bytes.NewReader(payload)
	id, err := readU32(r)
	if err != nil {
		return nil, err
	}
	return &CallbackRequest{ClientID: id}, nil
}

// CallbackIncoming is OP_CALLBACKREQUESTED.
type CallbackIncoming struct {
	IP   net.IP
	Port uint16
}

func (c CallbackIncoming) Marshal() []byte {
	var b bytes.Buffer
	writeIP(&b, c.IP)
	writeU16(&b, c.Port)
	return b.Bytes()
}

func ParseCallbackIncoming(payload []byte) (*CallbackIncoming, error) {
	r := bytes.NewReader(payload)
	ip := make(net.IP, 4)
	if _, err := io.ReadFull(r, ip); err != nil {
		return nil, ErrShort
	}
	port, err := readU16(r)
	if err != nil {
		return nil, err
	}
	return &CallbackIncoming{IP: ip, Port: port}, nil
}

// ServerList is OP_SERVERLIST.
type ServerList struct {
	Servers []ServerAddr
}

type ServerAddr struct {
	IP   net.IP
	Port uint16
}

func (s ServerList) Marshal() []byte {
	var b bytes.Buffer
	b.WriteByte(byte(len(s.Servers)))
	for _, srv := range s.Servers {
		writeIP(&b, srv.IP)
		writeU16(&b, srv.Port)
	}
	return b.Bytes()
}

func ParseServerList(payload []byte) (*ServerList, error) {
	r := bytes.NewReader(payload)
	count, err := r.ReadByte()
	if err != nil {
		return nil, ErrShort
	}
	out := &ServerList{Servers: make([]ServerAddr, 0, count)}
	for i := 0; i < int(count); i++ {
		ip := make(net.IP, 4)
		if _, err := io.ReadFull(r, ip); err != nil {
			return nil, ErrShort
		}
		port, err := readU16(r)
		if err != nil {
			return nil, err
		}
		out.Servers = append(out.Servers, ServerAddr{IP: ip, Port: port})
	}
	return out, nil
}

// Helpers.

func writeU16(b *bytes.Buffer, v uint16) {
	var tmp [2]byte
	binary.LittleEndian.PutUint16(tmp[:], v)
	b.Write(tmp[:])
}

func writeU32(b *bytes.Buffer, v uint32) {
	var tmp [4]byte
	binary.LittleEndian.PutUint32(tmp[:], v)
	b.Write(tmp[:])
}

func writeU64(b *bytes.Buffer, v uint64) {
	var tmp [8]byte
	binary.LittleEndian.PutUint64(tmp[:], v)
	b.Write(tmp[:])
}

func writeIP(b *bytes.Buffer, ip net.IP) {
	v4 := ip.To4()
	if v4 == nil {
		v4 = net.IPv4zero.To4()
	}
	b.Write(v4)
}

func readU16(r *bytes.Reader) (uint16, error) {
	var tmp [2]byte
	if _, err := io.ReadFull(r, tmp[:]); err != nil {
		return 0, ErrShort
	}
	return binary.LittleEndian.Uint16(tmp[:]), nil
}

func readU32(r *bytes.Reader) (uint32, error) {
	var tmp [4]byte
	if _, err := io.ReadFull(r, tmp[:]); err != nil {
		return 0, ErrShort
	}
	return binary.LittleEndian.Uint32(tmp[:]), nil
}

func readU64(r *bytes.Reader) (uint64, error) {
	var tmp [8]byte
	if _, err := io.ReadFull(r, tmp[:]); err != nil {
		return 0, ErrShort
	}
	return binary.LittleEndian.Uint64(tmp[:]), nil
}
