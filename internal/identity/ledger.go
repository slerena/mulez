package identity

import (
	"bytes"
	"math"
	"net"
	"sort"
	"sync"
	"time"

	"mulez/internal/hash"
)

// Credit is one peer's persisted identity and transfer counters.
type Credit struct {
	User       hash.Hash `json:"user"`
	Uploaded   uint64    `json:"uploaded"`
	Downloaded uint64    `json:"downloaded"`
	PublicKey  []byte    `json:"public_key,omitempty"`
	LastSeen   time.Time `json:"last_seen,omitempty"`
	Friend     bool      `json:"friend,omitempty"`
}

type account struct {
	credit     Credit
	verifiedIP string
}

// Ledger keeps per-peer credits and SUI verification state. It is safe for
// concurrent use by peer workers and the upload queue.
type Ledger struct {
	mu       sync.Mutex
	accounts map[hash.Hash]*account
	strict   bool
}

// NewLedger loads persisted credits. Entries not seen for 150 days are dropped
// like aMule does.
func NewLedger(credits []Credit) *Ledger {
	now := time.Now()
	l := &Ledger{accounts: make(map[hash.Hash]*account, len(credits))}
	for _, c := range credits {
		if c.LastSeen.IsZero() {
			c.LastSeen = now
		}
		if now.Sub(c.LastSeen) > 150*24*time.Hour {
			continue
		}
		c.PublicKey = bytes.Clone(c.PublicKey)
		l.accounts[c.User] = &account{credit: c}
	}
	return l
}

func (l *Ledger) accountLocked(user hash.Hash) *account {
	if a, ok := l.accounts[user]; ok {
		return a
	}
	a := &account{credit: Credit{User: user}}
	l.accounts[user] = a
	return a
}

func canonicalIP(ip string) string {
	if parsed := net.ParseIP(ip); parsed != nil {
		return parsed.String()
	}
	return ip
}

func (a *account) trusted(ip string, strict bool) bool {
	if len(a.credit.PublicKey) == 0 {
		return !strict
	}
	return a.verifiedIP != "" && a.verifiedIP == canonicalIP(ip)
}

// SetRequireSUI controls whether credits from peers without a verified SUI
// signature are ignored.
func (l *Ledger) SetRequireSUI(require bool) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.strict = require
	l.mu.Unlock()
}

// RequireSUI reports whether only SUI-verified peers accumulate credits.
func (l *Ledger) RequireSUI() bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.strict
}

// SetFriend marks or unmarks a user hash as a trusted friend. Friends get a
// queue priority boost and can use the reserved upload slots.
func (l *Ledger) SetFriend(user hash.Hash, friend bool, now time.Time) {
	if l == nil || user.IsZero() {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	l.mu.Lock()
	a := l.accountLocked(user)
	a.credit.Friend = friend
	if a.credit.LastSeen.IsZero() || now.After(a.credit.LastSeen) {
		a.credit.LastSeen = now
	}
	l.mu.Unlock()
}

// IsFriend reports whether the peer is a friend trusted from this address.
func (l *Ledger) IsFriend(user hash.Hash, ip string) bool {
	if l == nil || user.IsZero() {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	a, ok := l.accounts[user]
	return ok && a.credit.Friend && a.trusted(ip, false)
}

// OnHello records that the user greeted us.
func (l *Ledger) OnHello(user hash.Hash, now time.Time) {
	if l == nil || user.IsZero() {
		return
	}
	l.mu.Lock()
	l.accountLocked(user).credit.LastSeen = now
	l.mu.Unlock()
}

// Trust describes how well a user at an address is identified.
type Trust byte

const (
	TrustUnproven Trust = iota
	TrustIdentified
	TrustImpostor
)

// TrustOf returns whether this user hash has been proven from this address.
func (l *Ledger) TrustOf(user hash.Hash, ip string) Trust {
	if l == nil || user.IsZero() {
		return TrustUnproven
	}
	ip = canonicalIP(ip)
	l.mu.Lock()
	defer l.mu.Unlock()
	a, ok := l.accounts[user]
	if !ok || a.verifiedIP == "" {
		return TrustUnproven
	}
	if a.verifiedIP == ip {
		return TrustIdentified
	}
	return TrustImpostor
}

// OnIdentified records a valid SUI signature. A user keeps the first public
// key it was identified with; a different key proves nothing.
func (l *Ledger) OnIdentified(user hash.Hash, ip string, key []byte, now time.Time) {
	if l == nil || user.IsZero() || len(key) == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.accountLocked(user)
	a.credit.LastSeen = now
	if len(a.credit.PublicKey) == 0 {
		a.credit.PublicKey = bytes.Clone(key)
		if a.credit.Downloaded > 0 {
			a.credit.Downloaded = 1
			a.credit.Uploaded = 1
		}
	} else if !bytes.Equal(a.credit.PublicKey, key) {
		return
	}
	a.verifiedIP = canonicalIP(ip)
}

// OnTransferred updates the counters for one successful transfer.
// uploadedToThem is what we sent to the peer; downloadedFromThem is what the
// peer sent to us.
func (l *Ledger) OnTransferred(user hash.Hash, ip string, uploadedToThem, downloadedFromThem int64) {
	if l == nil || user.IsZero() || (uploadedToThem <= 0 && downloadedFromThem <= 0) {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.accountLocked(user)
	a.credit.LastSeen = time.Now()
	if !a.trusted(ip, l.strict) {
		return
	}
	if uploadedToThem > 0 {
		a.credit.Uploaded += uint64(uploadedToThem)
	}
	if downloadedFromThem > 0 {
		a.credit.Downloaded += uint64(downloadedFromThem)
	}
}

// Ratio returns the upload queue score multiplier for a peer, from 1 to 10.
// It follows eMule's credits formula: peers that uploaded more to us while we
// uploaded less to them are served sooner.
func ratioLocked(a *account) float64 {
	if a == nil || a.credit.Downloaded < 1_000_000 {
		return 1
	}
	ratio := 10.0
	if a.credit.Uploaded > 0 {
		ratio = float64(a.credit.Downloaded) * 2 / float64(a.credit.Uploaded)
	}
	ratio = math.Min(ratio, math.Sqrt(float64(a.credit.Downloaded)/1048576+2))
	return math.Max(1, math.Min(10, ratio))
}

func (l *Ledger) Ratio(user hash.Hash, ip string) float64 {
	if l == nil || user.IsZero() {
		return 1
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	a, ok := l.accounts[user]
	if !ok || !a.trusted(ip, l.strict) {
		return 1
	}
	return ratioLocked(a)
}

// AccountView is the public credit summary for one peer.
type AccountView struct {
	Credit
	Identified bool
	Ratio      float64
}

// Accounts returns every peer with credit history, SUI identity or friend flag.
func (l *Ledger) Accounts() []AccountView {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]AccountView, 0, len(l.accounts))
	for _, a := range l.accounts {
		c := a.credit
		if c.Uploaded == 0 && c.Downloaded == 0 && !c.Friend && len(c.PublicKey) == 0 {
			continue
		}
		c.PublicKey = bytes.Clone(c.PublicKey)
		ratio := 1.0
		if a.trusted(a.verifiedIP, l.strict) {
			ratio = ratioLocked(a)
		}
		out = append(out, AccountView{
			Credit:     c,
			Identified: len(c.PublicKey) > 0 && a.verifiedIP != "",
			Ratio:      ratio,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Ratio != out[j].Ratio {
			return out[i].Ratio > out[j].Ratio
		}
		if out[i].Downloaded != out[j].Downloaded {
			return out[i].Downloaded > out[j].Downloaded
		}
		return bytes.Compare(out[i].User[:], out[j].User[:]) < 0
	})
	return out
}

// Snapshot returns the persisted view of users with transfer history.
func (l *Ledger) Snapshot() []Credit {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Credit, 0, len(l.accounts))
	for _, a := range l.accounts {
		if a.credit.Uploaded == 0 && a.credit.Downloaded == 0 && !a.credit.Friend && len(a.credit.PublicKey) == 0 {
			continue
		}
		c := a.credit
		c.PublicKey = bytes.Clone(c.PublicKey)
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i].User[:], out[j].User[:]) < 0 })
	return out
}
