// Package identity implements eMule Secure User Identification (SUI) signing
// keys and the per-peer credits ledger used by the upload queue.
package identity

import (
	"bytes"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/asn1"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
)

// eMule uses 384-bit RSA keys with exponent 17 and SHA-1 PKCS#1 v1.5
// signatures. Go's crypto/rsa rejects keys below 1024 bits, so the small
// compatibility subset is implemented with math/big. These keys are only used
// to bind a user hash to a public key; they do not protect secrets.
const (
	keyBits        = 384
	publicExponent = 17
	maxKeySize     = 80
)

var (
	oidRSA         = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 1}
	sha1DigestInfo = []byte{0x30, 0x21, 0x30, 0x09, 0x06, 0x05, 0x2b, 0x0e, 0x03, 0x02, 0x1a, 0x05, 0x00, 0x04, 0x14}
	bigOne         = big.NewInt(1)
)

type publicKey struct {
	N *big.Int
	E int
}

type privateKey struct {
	publicKey
	D, P, Q *big.Int
}

type pkcs1PrivateKey struct {
	Version int
	N       *big.Int
	E       int
	D       *big.Int
	P       *big.Int
	Q       *big.Int
	Dp      *big.Int
	Dq      *big.Int
	Qinv    *big.Int
}

type algorithmIdentifier struct {
	Algorithm  asn1.ObjectIdentifier
	Parameters asn1.RawValue
}

type subjectPublicKeyInfo struct {
	Algorithm algorithmIdentifier
	PublicKey asn1.BitString
}

// Key is one RSA key pair used for Secure User Identification.
type Key struct {
	privateKey
}

// GenerateKey creates a new 384-bit key pair.
func GenerateKey() (*Key, error) {
	e := big.NewInt(publicExponent)
	for {
		p, err := rand.Prime(rand.Reader, keyBits/2)
		if err != nil {
			return nil, err
		}
		q, err := rand.Prime(rand.Reader, keyBits/2)
		if err != nil {
			return nil, err
		}
		n := new(big.Int).Mul(p, q)
		if p.Cmp(q) == 0 || n.BitLen() != keyBits {
			continue
		}
		d := new(big.Int).ModInverse(e, lcmMinusOne(p, q))
		if d == nil {
			continue
		}
		return &Key{privateKey{publicKey{n, publicExponent}, d, p, q}}, nil
	}
}

func lcmMinusOne(p, q *big.Int) *big.Int {
	p1 := new(big.Int).Sub(p, bigOne)
	q1 := new(big.Int).Sub(q, bigOne)
	gcd := new(big.Int).GCD(nil, nil, p1, q1)
	return new(big.Int).Div(new(big.Int).Mul(p1, q1), gcd)
}

func toPKCS1(key privateKey) []byte {
	dp := new(big.Int).Mod(key.D, new(big.Int).Sub(key.P, bigOne))
	dq := new(big.Int).Mod(key.D, new(big.Int).Sub(key.Q, bigOne))
	qinv := new(big.Int).ModInverse(key.Q, key.P)
	der, err := asn1.Marshal(pkcs1PrivateKey{0, key.N, key.E, key.D, key.P, key.Q, dp, dq, qinv})
	if err != nil {
		panic(err)
	}
	return der
}

func parsePKCS1(der []byte) (*Key, error) {
	var raw pkcs1PrivateKey
	rest, err := asn1.Unmarshal(der, &raw)
	if err != nil {
		return nil, fmt.Errorf("sui key: %w", err)
	}
	if len(rest) != 0 || raw.Version != 0 {
		return nil, errors.New("sui key: not a two-prime PKCS#1 key")
	}
	if raw.E < 3 || raw.P.Sign() <= 0 || raw.Q.Sign() <= 0 || new(big.Int).Mul(raw.P, raw.Q).Cmp(raw.N) != 0 {
		return nil, errors.New("sui key: inconsistent primes")
	}
	ed := new(big.Int).Mul(big.NewInt(int64(raw.E)), raw.D)
	if new(big.Int).Mod(ed, lcmMinusOne(raw.P, raw.Q)).Cmp(bigOne) != 0 {
		return nil, errors.New("sui key: inconsistent exponents")
	}
	return &Key{privateKey{publicKey{raw.N, raw.E}, raw.D, raw.P, raw.Q}}, nil
}

// LoadOrCreateKey loads a PKCS#1 DER private key from path or generates one.
func LoadOrCreateKey(path string) (*Key, error) {
	if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
		return parsePKCS1(data)
	} else if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	key, err := GenerateKey()
	if err != nil {
		return nil, err
	}
	data := toPKCS1(key.privateKey)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".sui-key-*")
	if err != nil {
		return nil, err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return nil, err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(name, path); err != nil {
		return nil, err
	}
	return key, nil
}

func toSubjectPublicKeyInfo(key publicKey) []byte {
	inner, err := asn1.Marshal(key)
	if err != nil {
		panic(err)
	}
	der, err := asn1.Marshal(subjectPublicKeyInfo{
		Algorithm: algorithmIdentifier{oidRSA, asn1.NullRawValue},
		PublicKey: asn1.BitString{Bytes: inner, BitLength: 8 * len(inner)},
	})
	if err != nil {
		panic(err)
	}
	return der
}

func parseSubjectPublicKeyInfo(der []byte) (publicKey, error) {
	if len(der) == 0 || len(der) > maxKeySize {
		return publicKey{}, fmt.Errorf("public key: %d bytes, max %d", len(der), maxKeySize)
	}
	var info subjectPublicKeyInfo
	rest, err := asn1.Unmarshal(der, &info)
	if err != nil {
		return publicKey{}, fmt.Errorf("public key: %w", err)
	}
	if len(rest) != 0 || !info.Algorithm.Algorithm.Equal(oidRSA) {
		return publicKey{}, errors.New("public key: not RSA")
	}
	var key publicKey
	rest, err = asn1.Unmarshal(info.PublicKey.RightAlign(), &key)
	if err != nil {
		return publicKey{}, fmt.Errorf("public key: %w", err)
	}
	if len(rest) != 0 || key.N.Sign() <= 0 || key.E < 3 || !bytes.Equal(toSubjectPublicKeyInfo(key), der) {
		return publicKey{}, errors.New("public key: not canonical DER")
	}
	return key, nil
}

// PublicKey returns our X.509 SubjectPublicKeyInfo DER as sent in OP_PUBLICKEY.
func (k *Key) PublicKey() []byte {
	return toSubjectPublicKeyInfo(k.privateKey.publicKey)
}

func buildEncodedDigest(message []byte, size int) []byte {
	digest := sha1.Sum(message)
	encoded := make([]byte, size)
	encoded[1] = 0x01
	tail := size - len(sha1DigestInfo) - len(digest)
	for i := 2; i < tail-1; i++ {
		encoded[i] = 0xff
	}
	copy(encoded[tail:], sha1DigestInfo)
	copy(encoded[tail+len(sha1DigestInfo):], digest[:])
	return encoded
}

func (key publicKey) size() int { return (key.N.BitLen() + 7) / 8 }

func signPKCS1v15(key *Key, message []byte) []byte {
	size := key.size()
	m := new(big.Int).SetBytes(buildEncodedDigest(message, size))
	return new(big.Int).Exp(m, key.D, key.N).FillBytes(make([]byte, size))
}

func verifyPKCS1v15(key publicKey, message, signature []byte) bool {
	size := key.size()
	if size < len(sha1DigestInfo)+sha1.Size+11 || len(signature) != size {
		return false
	}
	s := new(big.Int).SetBytes(signature)
	if s.Cmp(key.N) >= 0 {
		return false
	}
	m := new(big.Int).Exp(s, big.NewInt(int64(key.E)), key.N)
	return subtle.ConstantTimeCompare(m.FillBytes(make([]byte, size)), buildEncodedDigest(message, size)) == 1
}

// State is the request carried by OP_SECIDENTSTATE.
type State byte

const (
	StateNone                  State = 0
	StateSignatureNeeded       State = 1
	StateKeyAndSignatureNeeded State = 2
)

// Support advertises signature v1 and v2 in CT_EMULE_MISCOOPTIONS1.
const Support byte = 3

// IPKind tells the verifier which address the signer appended to the signed
// message (signature v2). Zero means v1: no address appended.
type IPKind byte

const (
	IPKindNone     IPKind = 0
	IPKindVerifier IPKind = 10
	IPKindSigner   IPKind = 20
	IPKindZero     IPKind = 30
)

// Challenge is the verifier's public key, random challenge and optional IPv4
// address bound by a v2 signature.
type Challenge struct {
	Value      uint32
	IPKind     IPKind
	SignerIP   string
	VerifierIP string
}

func challengeIP(c Challenge) [4]byte {
	var ip [4]byte
	var raw string
	switch c.IPKind {
	case IPKindSigner:
		raw = c.SignerIP
	case IPKindVerifier:
		raw = c.VerifierIP
	default:
		return ip
	}
	parsed := parseIPv4(raw)
	copy(ip[:], parsed)
	return ip
}

func buildMessage(verifierKey []byte, challenge Challenge) []byte {
	message := binaryLE32(append([]byte(nil), verifierKey...), challenge.Value)
	if challenge.IPKind == IPKindNone {
		return message
	}
	ip := challengeIP(challenge)
	return append(append(message, ip[:]...), byte(challenge.IPKind))
}

func parseIPv4(s string) []byte {
	if ip := net.ParseIP(s); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			return v4
		}
	}
	return []byte{0, 0, 0, 0}
}

func binaryLE32(b []byte, v uint32) []byte {
	return append(b, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}

// Sign signs the peer's public key and challenge for OP_SIGNATURE.
func (k *Key) Sign(peerKey []byte, challenge Challenge) []byte {
	return signPKCS1v15(k, buildMessage(peerKey, challenge))
}

// Verify reports whether signature, made by peerKey, covers ourKey and challenge.
func Verify(peerKey, signature, ourKey []byte, challenge Challenge) bool {
	key, err := parseSubjectPublicKeyInfo(peerKey)
	if err != nil {
		return false
	}
	return verifyPKCS1v15(key, buildMessage(ourKey, challenge), signature)
}

// Reply describes how to answer OP_SECIDENTSTATE.
type Reply struct {
	ShouldSendKey bool
	ShouldSign    bool
	IPKind        IPKind
}

// BuildReply follows eMule: signatures are v1 unless the peer supports only
// v2; a v2 signer that is LowID signs the verifier's address instead.
func BuildReply(state State, peerSupport byte, isLowID bool) Reply {
	if state != StateSignatureNeeded && state != StateKeyAndSignatureNeeded {
		return Reply{}
	}
	reply := Reply{ShouldSendKey: state == StateKeyAndSignatureNeeded, ShouldSign: true}
	if peerSupport&1 == 0 {
		reply.IPKind = IPKindSigner
		if isLowID {
			reply.IPKind = IPKindVerifier
		}
	}
	return reply
}
