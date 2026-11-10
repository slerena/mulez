package auth

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEnsureAndVerify(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	s, pw, created, err := Ensure(path)
	if err != nil {
		t.Fatal(err)
	}
	if !created || len(pw) < 20 {
		t.Fatalf("created=%v pw=%q", created, pw)
	}
	if s.Username() != DefaultUser {
		t.Fatalf("username = %q", s.Username())
	}
	if !s.Verify(DefaultUser, pw) {
		t.Fatal("generated password should verify")
	}
	if s.Verify(DefaultUser, "wrong") {
		t.Fatal("wrong password accepted")
	}
	if s.Verify("other", pw) {
		t.Fatal("wrong username accepted")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), pw) {
		t.Fatal("plaintext password found in auth file")
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("permissions = %o", fi.Mode().Perm())
	}
}

func TestSetExistingKeepsUsernameAndReloads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := Set(path, "alice", "first-password"); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Verify("alice", "first-password") {
		t.Fatal("initial password rejected")
	}
	if err := SetExisting(path, "", "second-password"); err != nil {
		t.Fatal(err)
	}
	// A running store must pick up the CLI change on the next Verify.
	if s.Verify("alice", "first-password") {
		t.Fatal("old password still accepted")
	}
	if !s.Verify("alice", "second-password") {
		t.Fatal("new password rejected")
	}
}

func TestPasswordPolicy(t *testing.T) {
	if ValidatePassword("") == nil {
		t.Fatal("empty password accepted")
	}
	if ValidatePassword("short") != nil {
		t.Fatal("short non-empty password rejected")
	}
	if ValidatePassword("long-enough-password") != nil {
		t.Fatal("valid password rejected")
	}
	if ValidateUsername("") == nil {
		t.Fatal("empty username accepted")
	}
}

func TestSessionManager(t *testing.T) {
	m := NewManager(time.Minute)
	token, exp := m.Create("alice", "127.0.0.1")
	if token == "" || !exp.After(time.Now()) {
		t.Fatal("bad session")
	}
	s, ok := m.Get(token)
	if !ok || s.Username != "alice" {
		t.Fatalf("session = %+v ok=%v", s, ok)
	}
	m.Delete(token)
	if _, ok := m.Get(token); ok {
		t.Fatal("deleted session still valid")
	}

	ended := NewManager(time.Millisecond)
	tok, _ := ended.Create("a", "")
	time.Sleep(3 * time.Millisecond)
	if _, ok := ended.Get(tok); ok {
		t.Fatal("expired session accepted")
	}
}

func TestLimiter(t *testing.T) {
	l := NewLimiter(2, time.Minute, time.Minute)
	key := "ip|user"
	if ok, _ := l.Allow(key); !ok {
		t.Fatal("first attempt blocked")
	}
	l.Fail(key)
	l.Fail(key)
	if ok, wait := l.Allow(key); ok || wait <= 0 {
		t.Fatalf("expected lock, ok=%v wait=%v", ok, wait)
	}
	l.Success(key)
	if ok, _ := l.Allow(key); !ok {
		t.Fatal("success did not clear lock")
	}
}
