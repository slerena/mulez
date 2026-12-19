package engine

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"sort"
	"time"

	"mulez/internal/hash"
)

// CreditPeer is one peer entry in the credits panel.
type CreditPeer struct {
	User           string    `json:"user"`
	Uploaded       uint64    `json:"uploaded"`
	Downloaded     uint64    `json:"downloaded"`
	Ratio          float64   `json:"ratio"`
	QueueFactor    float64   `json:"queue_factor"`
	Friend         bool      `json:"friend"`
	Identified     bool      `json:"identified"`
	HasPublicKey   bool      `json:"has_public_key"`
	KeyFingerprint string    `json:"key_fingerprint,omitempty"`
	LastSeen       time.Time `json:"last_seen,omitempty"`
}

// CreditsSnapshot describes our SUI identity and the per-peer credit ledger.
type CreditsSnapshot struct {
	UserHash             string       `json:"user_hash"`
	PublicKeyFingerprint string       `json:"public_key_fingerprint,omitempty"`
	PublicKeyBytes       int          `json:"public_key_bytes,omitempty"`
	RequireSUI           bool         `json:"require_sui"`
	PowerShare           bool         `json:"powershare"`
	TotalUploaded        uint64       `json:"total_uploaded"`
	TotalDownloaded      uint64       `json:"total_downloaded"`
	IdentifiedCount      int          `json:"identified_count"`
	FriendCount          int          `json:"friend_count"`
	Peers                []CreditPeer `json:"peers"`
}

func fingerprint(data []byte) string {
	sum := sha1.Sum(data)
	return hex.EncodeToString(sum[:])
}

// Credits returns our SUI identity and the per-peer credit summary.
func (e *Engine) Credits() CreditsSnapshot {
	snap := CreditsSnapshot{
		UserHash:   e.cfg.UserHash.String(),
		PowerShare: e.powerShareEnabled.Load(),
	}
	if e.identityKey != nil {
		key := e.identityKey.PublicKey()
		snap.PublicKeyFingerprint = fingerprint(key)
		snap.PublicKeyBytes = len(key)
	}
	if e.credits == nil {
		return snap
	}
	snap.RequireSUI = e.credits.RequireSUI()
	for _, a := range e.credits.Accounts() {
		factor := a.Ratio
		if a.Friend {
			factor *= 10
		}
		if factor < 1 {
			factor = 1
		}
		peer := CreditPeer{
			User:         a.User.String(),
			Uploaded:     a.Uploaded,
			Downloaded:   a.Downloaded,
			Ratio:        a.Ratio,
			QueueFactor:  factor,
			Friend:       a.Friend,
			Identified:   a.Identified,
			HasPublicKey: len(a.PublicKey) > 0,
			LastSeen:     a.LastSeen,
		}
		if len(a.PublicKey) > 0 {
			peer.KeyFingerprint = fingerprint(a.PublicKey)
		}
		snap.TotalUploaded += a.Uploaded
		snap.TotalDownloaded += a.Downloaded
		if peer.Identified {
			snap.IdentifiedCount++
		}
		if peer.Friend {
			snap.FriendCount++
		}
		snap.Peers = append(snap.Peers, peer)
	}
	if snap.Peers == nil {
		snap.Peers = []CreditPeer{}
	}
	sort.Slice(snap.Peers, func(i, j int) bool {
		if snap.Peers[i].QueueFactor != snap.Peers[j].QueueFactor {
			return snap.Peers[i].QueueFactor > snap.Peers[j].QueueFactor
		}
		if snap.Peers[i].Downloaded != snap.Peers[j].Downloaded {
			return snap.Peers[i].Downloaded > snap.Peers[j].Downloaded
		}
		return snap.Peers[i].User < snap.Peers[j].User
	})
	return snap
}

// SetCreditFriend marks or unmarks a user hash as a trusted friend.
func (e *Engine) SetCreditFriend(user hash.Hash, friend bool) error {
	if e.credits == nil {
		return errors.New("credits are not available")
	}
	if user.IsZero() {
		return errors.New("user is required")
	}
	e.credits.SetFriend(user, friend, time.Now())
	e.persist()
	if friend {
		e.RecordEvent("share", "ok", "Amigo añadido", user.String())
	} else {
		e.RecordEvent("share", "info", "Amigo eliminado", user.String())
	}
	return nil
}
