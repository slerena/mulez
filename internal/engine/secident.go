package engine

import (
	"crypto/rand"
	"encoding/binary"
	"net"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/hash"
	"mulez/internal/identity"
	"mulez/internal/wire"
)

type suiSession struct {
	conn        net.Conn
	peerUser    hash.Hash
	peerIP      string
	peerSupport byte
	challenge   uint32
	peerKey     []byte
	pending     *pendingSignature
	verified    bool
}

type pendingSignature struct {
	challenge uint32
	kind      identity.IPKind
}

func secureIdentVersionFromTags(tags []wire.Tag) byte {
	var misc1 uint32
	for _, t := range tags {
		if t.Name != "" || t.NameID != ed2k.TagClientMisc1 {
			continue
		}
		switch t.Type {
		case wire.TagUint32, wire.TagUint16, wire.TagUint8, wire.TagUint64:
			misc1 = uint32(t.Uint)
		}
		if misc1 != 0 {
			break
		}
	}
	return byte((misc1 >> 16) & 0x0F)
}

func (e *Engine) helloMiscOptions1() uint32 {
	if e.identityKey == nil {
		return 0
	}
	return uint32(identity.Support) << 16
}

func randomChallenge() uint32 {
	var b [4]byte
	for {
		if _, err := rand.Read(b[:]); err == nil {
			if v := binary.LittleEndian.Uint32(b[:]); v != 0 {
				return v
			}
		}
	}
}

// beginSUI starts the Secure User Identification exchange for a peer
// connection. It always creates a session so transfers can be credited even
// when the peer does not support SUI.
func (e *Engine) beginSUI(conn net.Conn, peerUser hash.Hash, peerSupport byte) *suiSession {
	if e == nil || conn == nil {
		return nil
	}
	sess := &suiSession{
		conn: conn, peerUser: peerUser, peerIP: remoteIP(conn), peerSupport: peerSupport,
	}
	e.suiMu.Lock()
	if e.suiSessions == nil {
		e.suiSessions = make(map[net.Conn]*suiSession)
	}
	e.suiSessions[conn] = sess
	e.suiMu.Unlock()
	if e.credits != nil && !peerUser.IsZero() {
		e.credits.OnHello(peerUser, time.Now())
	}
	if peerSupport == 0 || e.identityKey == nil {
		return sess
	}
	for sess.challenge == 0 {
		sess.challenge = randomChallenge()
	}
	payload := (ed2k.SecIdentState{
		State:     byte(identity.StateKeyAndSignatureNeeded),
		Challenge: sess.challenge,
	}).Marshal()
	if err := sendPeer(conn, wire.ProtocolEMule, ed2k.OpSecIdentState, payload); err != nil {
		e.log.Debug("SUI state send failed", "peer", sess.peerIP, "err", err)
	}
	return sess
}

func (e *Engine) endSUI(conn net.Conn) {
	if e == nil || conn == nil {
		return
	}
	e.suiMu.Lock()
	delete(e.suiSessions, conn)
	e.suiMu.Unlock()
}

func (e *Engine) suiFor(conn net.Conn) *suiSession {
	if e == nil || conn == nil {
		return nil
	}
	e.suiMu.Lock()
	defer e.suiMu.Unlock()
	return e.suiSessions[conn]
}

func (e *Engine) ourPublicIP() string {
	st := e.Status()
	if !st.LowID && st.ClientID != 0 {
		if ip := ed2k.IPFromHighID(st.ClientID); ip != nil {
			return ip.String()
		}
	}
	return "0.0.0.0"
}

func (e *Engine) sendSUISignature(sess *suiSession, value uint32, kind identity.IPKind) {
	if sess == nil || e.identityKey == nil || len(sess.peerKey) == 0 {
		return
	}
	challenge := identity.Challenge{
		Value: value, IPKind: kind, SignerIP: e.ourPublicIP(), VerifierIP: sess.peerIP,
	}
	signature := e.identityKey.Sign(sess.peerKey, challenge)
	payload, err := (ed2k.Signature{Signature: signature, IPKind: byte(kind)}).Marshal()
	if err != nil {
		return
	}
	if err := sendPeer(sess.conn, wire.ProtocolEMule, ed2k.OpSignature, payload); err != nil {
		e.log.Debug("SUI signature send failed", "peer", sess.peerIP, "err", err)
	}
}

// handleSUIPacket processes one SUI packet and reports whether it consumed it.
func (e *Engine) handleSUIPacket(conn net.Conn, p *wire.Packet) bool {
	if e == nil || conn == nil || p == nil || p.Protocol != wire.ProtocolEMule {
		return false
	}
	switch p.Opcode {
	case ed2k.OpSecIdentState, ed2k.OpPublicKey, ed2k.OpSignature:
	default:
		return false
	}
	sess := e.suiFor(conn)
	if sess == nil {
		return true
	}
	switch p.Opcode {
	case ed2k.OpSecIdentState:
		st, err := ed2k.ParseSecIdentState(p.Payload)
		if err != nil || e.identityKey == nil {
			return true
		}
		reply := identity.BuildReply(identity.State(st.State), sess.peerSupport, e.Status().LowID)
		if reply.ShouldSendKey {
			if payload, err := (ed2k.PublicKey{Key: e.identityKey.PublicKey()}).Marshal(); err == nil {
				if err := sendPeer(conn, wire.ProtocolEMule, ed2k.OpPublicKey, payload); err != nil {
					e.log.Debug("SUI public key send failed", "peer", sess.peerIP, "err", err)
				}
			}
		}
		if reply.ShouldSign {
			if len(sess.peerKey) > 0 {
				e.sendSUISignature(sess, st.Challenge, reply.IPKind)
			} else {
				sess.pending = &pendingSignature{challenge: st.Challenge, kind: reply.IPKind}
			}
		}
	case ed2k.OpPublicKey:
		pk, err := ed2k.ParsePublicKey(p.Payload)
		if err != nil {
			return true
		}
		if len(sess.peerKey) == 0 {
			sess.peerKey = pk.Key
		}
		if sess.pending != nil {
			pending := sess.pending
			sess.pending = nil
			e.sendSUISignature(sess, pending.challenge, pending.kind)
		}
	case ed2k.OpSignature:
		sig, err := ed2k.ParseSignature(p.Payload)
		if err != nil || sess.challenge == 0 || len(sess.peerKey) == 0 || e.identityKey == nil {
			return true
		}
		challenge := identity.Challenge{
			Value: sess.challenge, IPKind: identity.IPKind(sig.IPKind),
			SignerIP: sess.peerIP, VerifierIP: e.ourPublicIP(),
		}
		ok := identity.Verify(sess.peerKey, sig.Signature, e.identityKey.PublicKey(), challenge)
		sess.challenge = 0
		if ok {
			sess.verified = true
			if e.credits != nil {
				e.credits.OnIdentified(sess.peerUser, sess.peerIP, sess.peerKey, time.Now())
			}
			e.log.Debug("secure identification verified", "peer", sess.peerIP, "user", sess.peerUser.String())
		} else {
			e.log.Debug("secure identification failed", "peer", sess.peerIP, "user", sess.peerUser.String())
		}
	}
	return true
}

func (e *Engine) recordDownloadTransfer(conn net.Conn, n int64) {
	if e == nil || e.credits == nil || n <= 0 {
		return
	}
	sess := e.suiFor(conn)
	if sess == nil || sess.peerUser.IsZero() {
		return
	}
	e.credits.OnTransferred(sess.peerUser, sess.peerIP, 0, n)
}

func (e *Engine) recordUploadTransfer(conn net.Conn, n int64) {
	if e == nil || e.credits == nil || n <= 0 {
		return
	}
	sess := e.suiFor(conn)
	if sess == nil || sess.peerUser.IsZero() {
		return
	}
	e.credits.OnTransferred(sess.peerUser, sess.peerIP, n, 0)
}

func (e *Engine) peerUserFor(conn net.Conn) hash.Hash {
	sess := e.suiFor(conn)
	if sess == nil {
		return hash.Hash{}
	}
	return sess.peerUser
}
