// Package auth stores web users and their password hashes.
//
// The file is written atomically with 0600 permissions. A daemon running from
// the same data directory reloads it when the file changes, so users can be
// managed from the web without restarting the service. Version 1 files with a
// single account are migrated automatically to the multi-user format.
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
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	CurrentVersion = 2
	DefaultUser    = "admin"
	MaxPasswordLen = 1024
	SessionCookie  = "mulez_session"

	RoleAdmin  = "admin"
	RoleNormal = "normal"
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

// User is one on-disk account.
type User struct {
	Username  string    `json:"username"`
	Role      string    `json:"role"`
	Salt      string    `json:"salt"`
	Hash      string    `json:"hash"`
	Params    Params    `json:"params"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// UserInfo is a public user view.
type UserInfo struct {
	Username  string    `json:"username"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type fileRecord struct {
	Version int    `json:"version"`
	Users   []User `json:"users"`
}

type legacyRecord struct {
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
	users   map[string]User
	modTime time.Time
}

// Open loads an existing auth file. It returns ErrNotConfigured if the file
// does not exist.
func Open(path string) (*Store, error) {
	s := &Store{path: path, users: make(map[string]User)}
	if err := s.reloadLocked(); err != nil {
		return nil, err
	}
	return s, nil
}

// Ensure loads the auth file or creates one with an admin and a random
// password. The generated password is returned only when created is true.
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

// Username returns the default admin account, or the first account if an
// admin no longer exists.
func (s *Store) Username() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if u, ok := s.users[DefaultUser]; ok {
		return u.Username
	}
	for _, name := range sortedNames(s.users) {
		return name
	}
	return DefaultUser
}

// List returns all users sorted by name.
func (s *Store) List() []UserInfo {
	s.mu.Lock()
	_ = s.reloadLocked()
	defer s.mu.Unlock()
	out := make([]UserInfo, 0, len(s.users))
	for _, name := range sortedNames(s.users) {
		out = append(out, infoFor(s.users[name]))
	}
	return out
}

// Authenticate verifies a username/password pair and returns its role.
func (s *Store) Authenticate(username, password string) (UserInfo, bool) {
	s.mu.Lock()
	_ = s.reloadLocked()
	u, ok := s.users[username]
	s.mu.Unlock()
	if !ok {
		return UserInfo{}, false
	}
	if !verifyPassword(u, password) {
		return UserInfo{}, false
	}
	return infoFor(u), true
}

// Verify checks a username and password against the store.
func (s *Store) Verify(username, password string) bool {
	_, ok := s.Authenticate(username, password)
	return ok
}

// SetCredentials changes an existing user's password.
func (s *Store) SetCredentials(username, password string) error {
	return s.SetPassword(username, password)
}

// SetPassword changes an existing user's password.
func (s *Store) SetPassword(username, password string) error {
	if err := ValidatePassword(password); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.reloadLocked()
	u, ok := s.users[username]
	if !ok {
		return fmt.Errorf("auth: user %q not found", username)
	}
	hash, salt, params, err := hashPassword(password)
	if err != nil {
		return err
	}
	u.Hash, u.Salt, u.Params = hash, salt, params
	u.UpdatedAt = time.Now().UTC()
	s.users[username] = u
	return s.writeLocked()
}

// CreateUser adds a new account.
func (s *Store) CreateUser(username, password, role string) error {
	username = strings.TrimSpace(username)
	if err := ValidateUsername(username); err != nil {
		return err
	}
	if err := ValidatePassword(password); err != nil {
		return err
	}
	if err := ValidateRole(role); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.reloadLocked()
	if _, ok := s.users[username]; ok {
		return fmt.Errorf("auth: user %q already exists", username)
	}
	hash, salt, params, err := hashPassword(password)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	s.users[username] = User{
		Username: username, Role: role, Salt: salt, Hash: hash, Params: params,
		CreatedAt: now, UpdatedAt: now,
	}
	return s.writeLocked()
}

// UpdateUser changes a user's role and, optionally, password.
func (s *Store) UpdateUser(username, role, password string) error {
	username = strings.TrimSpace(username)
	if err := ValidateRole(role); err != nil {
		return err
	}
	if password != "" {
		if err := ValidatePassword(password); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.reloadLocked()
	u, ok := s.users[username]
	if !ok {
		return fmt.Errorf("auth: user %q not found", username)
	}
	if u.Role == RoleAdmin && role != RoleAdmin && adminCount(s.users) <= 1 {
		return errors.New("auth: cannot demote the last admin")
	}
	u.Role = role
	if password != "" {
		hash, salt, params, err := hashPassword(password)
		if err != nil {
			return err
		}
		u.Hash, u.Salt, u.Params = hash, salt, params
	}
	u.UpdatedAt = time.Now().UTC()
	s.users[username] = u
	return s.writeLocked()
}

// DeleteUser removes an account. The last admin cannot be removed.
func (s *Store) DeleteUser(username string) error {
	username = strings.TrimSpace(username)
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.reloadLocked()
	u, ok := s.users[username]
	if !ok {
		return fmt.Errorf("auth: user %q not found", username)
	}
	if u.Role == RoleAdmin && adminCount(s.users) <= 1 {
		return errors.New("auth: cannot delete the last admin")
	}
	delete(s.users, username)
	return s.writeLocked()
}

// Set creates an admin account when the file does not exist, or updates/
// creates the requested account when it does. It is used by the CLI.
func Set(path, username, password string) error {
	username = strings.TrimSpace(username)
	if err := ValidateUsername(username); err != nil {
		return err
	}
	if err := ValidatePassword(password); err != nil {
		return err
	}
	s, err := Open(path)
	if err != nil {
		if !errors.Is(err, ErrNotConfigured) {
			return err
		}
		s = &Store{path: path, users: make(map[string]User)}
		hash, salt, params, err := hashPassword(password)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		s.users[username] = User{Username: username, Role: RoleAdmin, Salt: salt, Hash: hash, Params: params, CreatedAt: now, UpdatedAt: now}
		return s.writeLocked()
	}
	if _, ok := s.Users()[username]; ok {
		return s.SetPassword(username, password)
	}
	return s.CreateUser(username, password, RoleAdmin)
}

// SetExisting changes a password, keeping the current username when username
// is empty.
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

// Users returns a snapshot without password material.
func (s *Store) Users() map[string]UserInfo {
	s.mu.Lock()
	_ = s.reloadLocked()
	defer s.mu.Unlock()
	out := make(map[string]UserInfo, len(s.users))
	for k, u := range s.users {
		out[k] = infoFor(u)
	}
	return out
}

// ValidateRole accepts the two supported roles.
func ValidateRole(role string) error {
	switch role {
	case RoleAdmin, RoleNormal:
		return nil
	default:
		return errors.New("auth: role must be admin or normal")
	}
}

func verifyPassword(u User, password string) bool {
	salt, err := base64.RawStdEncoding.DecodeString(u.Salt)
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(u.Hash)
	if err != nil {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, u.Params.Time, u.Params.Memory, u.Params.Threads, u.Params.KeyLen)
	return subtle.ConstantTimeCompare(got, want) == 1
}

func hashPassword(password string) (hash, salt string, params Params, err error) {
	rawSalt := make([]byte, 16)
	if _, err := rand.Read(rawSalt); err != nil {
		return "", "", Params{}, err
	}
	params = DefaultParams
	rawHash := argon2.IDKey([]byte(password), rawSalt, params.Time, params.Memory, params.Threads, params.KeyLen)
	return base64.RawStdEncoding.EncodeToString(rawHash), base64.RawStdEncoding.EncodeToString(rawSalt), params, nil
}

func infoFor(u User) UserInfo {
	return UserInfo{Username: u.Username, Role: u.Role, CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt}
}

func adminCount(users map[string]User) int {
	n := 0
	for _, u := range users {
		if u.Role == RoleAdmin {
			n++
		}
	}
	return n
}

func sortedNames(users map[string]User) []string {
	names := make([]string, 0, len(users))
	for name := range users {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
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
	var rec fileRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return fmt.Errorf("auth file %s: %w", s.path, err)
	}
	if rec.Version != CurrentVersion || len(rec.Users) == 0 {
		var legacy legacyRecord
		if err := json.Unmarshal(data, &legacy); err != nil || legacy.Username == "" {
			return fmt.Errorf("auth: unsupported auth file")
		}
		rec = fileRecord{Version: CurrentVersion, Users: []User{{
			Username: legacy.Username, Role: RoleAdmin, Salt: legacy.Salt, Hash: legacy.Hash,
			Params: legacy.Params, CreatedAt: legacy.UpdatedAt, UpdatedAt: legacy.UpdatedAt,
		}}}
		if err := s.setUsersLocked(rec.Users); err != nil {
			return err
		}
		if err := s.writeLocked(); err != nil {
			return err
		}
		fi, _ = os.Stat(s.path)
		s.modTime = fi.ModTime()
		return nil
	}
	for _, u := range rec.Users {
		if u.Username == "" || u.Salt == "" || u.Hash == "" || ValidateRole(u.Role) != nil {
			return errors.New("auth: invalid user record")
		}
		if u.Params.Memory == 0 || u.Params.Time == 0 || u.Params.Threads == 0 || u.Params.KeyLen == 0 {
			return errors.New("auth: incomplete Argon2 parameters")
		}
	}
	if err := s.setUsersLocked(rec.Users); err != nil {
		return err
	}
	s.modTime = fi.ModTime()
	return nil
}

func (s *Store) setUsersLocked(users []User) error {
	s.users = make(map[string]User, len(users))
	for _, u := range users {
		s.users[u.Username] = u
	}
	return nil
}

func (s *Store) writeLocked() error {
	rec := fileRecord{Version: CurrentVersion}
	for _, name := range sortedNames(s.users) {
		rec.Users = append(rec.Users, s.users[name])
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".auth-*.tmp")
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
	if err := os.Rename(tmpName, s.path); err != nil {
		return err
	}
	if fi, err := os.Stat(s.path); err == nil {
		s.modTime = fi.ModTime()
	}
	return nil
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
		if r == '/' || r == '\\' {
			return errors.New("auth: username contains a path separator")
		}
	}
	return nil
}

// ValidatePassword only rejects empty passwords, overlong passwords and
// passwords containing control characters.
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
