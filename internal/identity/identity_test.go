package identity

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mulez/internal/hash"
)

func TestKeySignAndVerify(t *testing.T) {
	a, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	b, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	challenges := []Challenge{
		{Value: 0x12345678, IPKind: IPKindNone},
		{Value: 99, IPKind: IPKindSigner, SignerIP: "83.32.175.213", VerifierIP: "10.0.0.1"},
		{Value: 42, IPKind: IPKindVerifier, SignerIP: "10.0.0.1", VerifierIP: "83.32.175.213"},
	}
	for _, ch := range challenges {
		sig := a.Sign(b.PublicKey(), ch)
		if !Verify(a.PublicKey(), sig, b.PublicKey(), ch) {
			t.Fatalf("valid signature rejected for %+v", ch)
		}
		if Verify(b.PublicKey(), sig, b.PublicKey(), ch) {
			t.Fatalf("signature accepted with wrong key for %+v", ch)
		}
		bad := append([]byte(nil), sig...)
		bad[0] ^= 1
		if Verify(a.PublicKey(), bad, b.PublicKey(), ch) {
			t.Fatalf("tampered signature accepted for %+v", ch)
		}
		if Verify(a.PublicKey(), sig, b.PublicKey(), Challenge{Value: ch.Value + 1, IPKind: ch.IPKind, SignerIP: ch.SignerIP, VerifierIP: ch.VerifierIP}) {
			t.Fatalf("signature accepted with wrong challenge for %+v", ch)
		}
	}
}

func TestLoadOrCreateKeyPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secureident.key")
	k1, err := LoadOrCreateKey(path)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("key permissions = %v", fi.Mode().Perm())
	}
	k2, err := LoadOrCreateKey(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(k1.PublicKey(), k2.PublicKey()) {
		t.Fatal("loaded key differs from generated key")
	}
}

func TestLedgerTrustAndRatio(t *testing.T) {
	u := hash.Sum([]byte("peer-user"))
	l := NewLedger(nil)
	now := time.Now()
	l.OnHello(u, now)
	l.OnTransferred(u, "1.2.3.4", 0, 20_000_000)
	if r := l.Ratio(u, "1.2.3.4"); r <= 1 {
		t.Fatalf("unverified peer should build ratio with no known key, got %v", r)
	}
	key, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	l.OnIdentified(u, "1.2.3.4", key.PublicKey(), now)
	l.OnTransferred(u, "1.2.3.4", 0, 20_000_000)
	if tr := l.TrustOf(u, "1.2.3.4"); tr != TrustIdentified {
		t.Fatalf("trust = %v", tr)
	}
	if tr := l.TrustOf(u, "5.6.7.8"); tr != TrustImpostor {
		t.Fatalf("other ip trust = %v", tr)
	}
	if r := l.Ratio(u, "5.6.7.8"); r != 1 {
		t.Fatalf("impostor ratio = %v", r)
	}
	if r := l.Ratio(u, "1.2.3.4"); r <= 1 {
		t.Fatalf("identified ratio = %v", r)
	}
	snap := l.Snapshot()
	if len(snap) != 1 || !bytes.Equal(snap[0].PublicKey, key.PublicKey()) || snap[0].Downloaded != 20_000_001 {
		t.Fatalf("snapshot = %+v", snap)
	}
	reloaded := NewLedger(snap)
	if tr := reloaded.TrustOf(u, "1.2.3.4"); tr != TrustUnproven {
		t.Fatalf("reloaded trust before identification = %v", tr)
	}
}

func TestBuildReplyVersions(t *testing.T) {
	if r := BuildReply(StateKeyAndSignatureNeeded, Support, false); !r.ShouldSendKey || !r.ShouldSign || r.IPKind != IPKindNone {
		t.Fatalf("reply v1 = %+v", r)
	}
	if r := BuildReply(StateSignatureNeeded, 2, true); r.ShouldSendKey || !r.ShouldSign || r.IPKind != IPKindVerifier {
		t.Fatalf("lowid v2 reply = %+v", r)
	}
	if r := BuildReply(StateNone, Support, false); r.ShouldSendKey || r.ShouldSign {
		t.Fatalf("state none reply = %+v", r)
	}
}

func TestLedgerStrictSUIAndFriends(t *testing.T) {
	u := hash.Sum([]byte("strict-peer"))
	l := NewLedger(nil)
	now := time.Now()
	l.OnTransferred(u, "1.2.3.4", 0, 5_000_000)
	if r := l.Ratio(u, "1.2.3.4"); r <= 1 {
		t.Fatalf("non-SUI peer should build ratio when strict mode is off, got %v", r)
	}
	l.SetRequireSUI(true)
	if !l.RequireSUI() {
		t.Fatal("strict mode not enabled")
	}
	if r := l.Ratio(u, "1.2.3.4"); r != 1 {
		t.Fatalf("non-SUI peer ratio in strict mode = %v, want 1", r)
	}
	before := l.Accounts()[0].Downloaded
	l.OnTransferred(u, "1.2.3.4", 0, 5_000_000)
	if got := l.Accounts()[0].Downloaded; got != before {
		t.Fatalf("strict mode accepted non-SUI transfer: %d -> %d", before, got)
	}
	key, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	l.OnIdentified(u, "1.2.3.4", key.PublicKey(), now)
	l.OnTransferred(u, "1.2.3.4", 0, 5_000_000)
	if r := l.Ratio(u, "1.2.3.4"); r <= 1 {
		t.Fatalf("SUI verified ratio = %v", r)
	}
	l.SetFriend(u, true, now)
	if !l.IsFriend(u, "1.2.3.4") {
		t.Fatal("verified friend not recognized")
	}
	if l.IsFriend(u, "5.6.7.8") {
		t.Fatal("friend recognized from a different IP")
	}
	found := false
	for _, view := range l.Accounts() {
		if view.User == u {
			found = view.Friend && view.Identified && !bytes.Equal(view.PublicKey, nil)
		}
	}
	if !found {
		t.Fatal("accounts view missing friend/SUI state")
	}
	persisted := l.Snapshot()
	if len(persisted) != 1 || !persisted[0].Friend {
		t.Fatalf("friend flag not persisted: %+v", persisted)
	}
}

func TestLedgerFriendWithoutKey(t *testing.T) {
	u := hash.Sum([]byte("friend-no-key"))
	l := NewLedger(nil)
	l.SetFriend(u, true, time.Now())
	if !l.IsFriend(u, "9.9.9.9") {
		t.Fatal("friend without SUI key should be trusted")
	}
	l.SetFriend(u, false, time.Now())
	if l.IsFriend(u, "9.9.9.9") {
		t.Fatal("removed friend still trusted")
	}
}
