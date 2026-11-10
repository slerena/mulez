// Package auth stores the single web account and its password hash.
//
// Passwords are hashed with Argon2id. The file is written atomically with
// 0600 permissions. A daemon running from the same data directory reloads it
// when the file changes, so `mulezd -set-password` can recover a lost login
// without restarting the service.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	CurrentVersion = 1
	DefaultUser    = "admin"
	MaxPasswordLen = 1024
	SessionCookie  = "mulez_session"
)

var ErrNotConfigured = errors.New("auth: credentials are not configured")

// Params are the Argon2id parameters persisted with the hash.
type Params struct {
	Memory  uint32 `json:"memory"`
	Time    uint32 `json:"time"`
	Threads uint8  `json:"threads"`
	KeyLen  uint32 `json:"key_len"`
}

// DefaultParams is a conservative interactive-login cost.
var DefaultParams = Params{Memory: 64 * 1024, Time: 3, Threads: 2, KeyLen: 32}

// Record is the on-disk auth file.
type Record struct {
	Version   int       `json:"version"`
	Username  string    `json:"username"`
	Salt      string    `json:"salt"`
	Hash      string    `json:"hash"`
	Params    Params    `json:"params"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Store is a thread-safe handle to auth.json.
type Store struct {
	path    string
	mu      sync.RWMutex
	rec     Record
	modTime time.Time
}

// Open loads an existing auth file. It returns ErrNotConfigured if the file
// does not exist.
func Open(path string) (*Store, error) {
	s := &Store{path: path}
	if err := s.reloadLocked(); err != nil {
		return nil, err
	}
	return s, nil
}

// Ensure loads the auth file or creates one with a random password. The
// generated password is returned only when created is true.
func Ensure(path string) (store *Store, generated string, created bool, err error) {
	s, err := Open(path)
	if err == nil {
		return s, "", false, nil
	}
	if !errors.Is(err, ErrNotConfigured) {
		return nil, "", false, err
	}
	pw, err := GeneratePassword()
	if err != nil {
		return nil, "", false, err
	}
	if err := Set(path, DefaultUser, pw); err != nil {
		return nil, "", false, err
	}
	s, err = Open(path)
	if err != nil {
		return nil, "", false, err
	}
	return s, pw, true, nil
}

// Path returns the auth file path.
func (s *Store) Path() string { return s.path }

// Username returns the configured username.
func (s *Store) Username() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.rec.Username
}

// Verify checks a username and password against the stored record.
func (s *Store) Verify(username, password string) bool {
	s.mu.Lock()
	_ = s.reloadLocked()
	rec := s.rec
	s.mu.Unlock()

	userOK := subtle.ConstantTimeCompare([]byte(username), []byte(rec.Username)) == 1
	salt, err := base64.RawStdEncoding.DecodeString(rec.Salt)
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(rec.Hash)
	if err != nil {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, rec.Params.Time, rec.Params.Memory, rec.Params.Threads, rec.Params.KeyLen)
	return userOK && subtle.ConstantTimeCompare(got, want) == 1
}

// SetCredentials creates or replaces the credentials atomically.
func (s *Store) SetCredentials(username, password string) error {
	return Set(s.path, username, password)
}

// Set writes a new auth file (creating it if needed).
func Set(path, username, password string) error {
	username = strings.TrimSpace(username)
	if err := ValidateUsername(username); err != nil {
		return err
	}
	if err := ValidatePassword(password); err != nil {
		return err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	params := DefaultParams
	hash := argon2.IDKey([]byte(password), salt, params.Time, params.Memory, params.Threads, params.KeyLen)
	rec := Record{
		Version:   CurrentVersion,
		Username:  username,
		Salt:      base64.RawStdEncoding.EncodeToString(salt),
		Hash:      base64.RawStdEncoding.EncodeToString(hash),
		Params:    params,
		UpdatedAt: time.Now().UTC(),
	}
	return writeAtomic(path, rec)
}

// SetExisting changes the password, keeping the current username when
// username is empty.
func SetExisting(path, username, password string) error {
	if username == "" {
		if s, err := Open(path); err == nil {
			username = s.Username()
		} else {
			username = DefaultUser
		}
	}
	return Set(path, username, password)
}

func (s *Store) reloadLocked() error {
	fi, err := os.Stat(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return ErrNotConfigured
		}
		return err
	}
	if !s.modTime.IsZero() && !fi.ModTime().After(s.modTime) {
		return nil
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return err
	}
	var rec Record
	if err := json.Unmarshal(data, &rec); err != nil {
		return fmt.Errorf("auth file %s: %w", s.path, err)
	}
	if rec.Version != CurrentVersion {
		return fmt.Errorf("auth: unsupported version %d", rec.Version)
	}
	if rec.Username == "" || rec.Salt == "" || rec.Hash == "" {
		return errors.New("auth: incomplete credentials file")
	}
	if rec.Params.Memory == 0 || rec.Params.Time == 0 || rec.Params.Threads == 0 || rec.Params.KeyLen == 0 {
		return errors.New("auth: incomplete Argon2 parameters")
	}
	s.rec = rec
	s.modTime = fi.ModTime()
	return nil
}

func writeAtomic(path string, rec Record) error {
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".auth-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// ValidateUsername checks a non-empty, control-free username.
func ValidateUsername(username string) error {
	username = strings.TrimSpace(username)
	if username == "" {
		return errors.New("auth: username is required")
	}
	if len(username) > 64 {
		return errors.New("auth: username is too long")
	}
	for _, r := range username {
		if r < 0x20 || r == 0x7F {
			return errors.New("auth: username contains control characters")
		}
	}
	return nil
}

// ValidatePassword only rejects empty passwords, overlong passwords and
// passwords containing control characters. Length is intentionally not
// enforced beyond the maximum.
func ValidatePassword(password string) error {
	if password == "" {
		return errors.New("auth: password is required")
	}
	if len(password) > MaxPasswordLen {
		return errors.New("auth: password is too long")
	}
	for _, r := range password {
		if r == '\n' || r == '\r' || r == 0 {
			return errors.New("auth: password contains a forbidden character")
		}
	}
	return nil
}

// GeneratePassword returns a 24-character URL-safe random password.
func GeneratePassword() (string, error) {
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
