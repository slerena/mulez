package ed2k

import "encoding/binary"

// Secure User Identification opcodes (eMule protocol 0xC5).
const (
	OpPublicKey     byte = 0x85
	OpSignature     byte = 0x86
	OpSecIdentState byte = 0x87
)

// SecIdentState is OP_SECIDENTSTATE (0x87).
type SecIdentState struct {
	State     byte
	Challenge uint32
}

func (s SecIdentState) Marshal() []byte {
	b := make([]byte, 5)
	b[0] = s.State
	binary.LittleEndian.PutUint32(b[1:], s.Challenge)
	return b
}

func ParseSecIdentState(payload []byte) (*SecIdentState, error) {
	if len(payload) < 5 {
		return nil, ErrShort
	}
	return &SecIdentState{State: payload[0], Challenge: binary.LittleEndian.Uint32(payload[1:5])}, nil
}

// PublicKey is OP_PUBLICKEY (0x85): one-byte length followed by DER bytes.
type PublicKey struct {
	Key []byte
}

func (p PublicKey) Marshal() ([]byte, error) {
	if len(p.Key) == 0 || len(p.Key) > 255 {
		return nil, ErrRange
	}
	out := make([]byte, 1+len(p.Key))
	out[0] = byte(len(p.Key))
	copy(out[1:], p.Key)
	return out, nil
}

func ParsePublicKey(payload []byte) (*PublicKey, error) {
	if len(payload) < 1 {
		return nil, ErrShort
	}
	n := int(payload[0])
	if n == 0 || len(payload) < 1+n {
		return nil, ErrShort
	}
	return &PublicKey{Key: append([]byte(nil), payload[1:1+n]...)}, nil
}

// Signature is OP_SIGNATURE (0x86). IPKind is present from Secure Ident v2.
type Signature struct {
	Signature []byte
	IPKind    byte
}

func (s Signature) Marshal() ([]byte, error) {
	if len(s.Signature) == 0 || len(s.Signature) > 255 {
		return nil, ErrRange
	}
	out := make([]byte, 1+len(s.Signature))
	out[0] = byte(len(s.Signature))
	copy(out[1:], s.Signature)
	if s.IPKind != 0 {
		out = append(out, s.IPKind)
	}
	return out, nil
}

func ParseSignature(payload []byte) (*Signature, error) {
	if len(payload) < 1 {
		return nil, ErrShort
	}
	n := int(payload[0])
	if n == 0 || len(payload) < 1+n {
		return nil, ErrShort
	}
	s := &Signature{Signature: append([]byte(nil), payload[1:1+n]...)}
	if len(payload) > 1+n {
		s.IPKind = payload[1+n]
	}
	return s, nil
}
