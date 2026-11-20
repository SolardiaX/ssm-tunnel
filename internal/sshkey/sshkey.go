package sshkey

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"ssm-tunnel/internal/atomicfile"
)

// File names (under ~/.ssh/ssm-tunnel/, 4.1).
const (
	PrivateName = "id_ed25519"
	PublicName  = "id_ed25519.pub"
)

// Key is a public key and its metadata. The app **reads only the public key** and never reads the private
// key after generation (4.6).
type Key struct {
	Authorized  string // one authorized_keys line, used for pushing
	Fingerprint string // SHA256:..., logged so it can be matched against CloudTrail
}

// Store manages the app's own key. mu is the in-process push lock: no push is allowed during rotation, so a
// push never uses the old public key while the client reads the new private key. Across processes the shared
// state lock is also required (4.9).
type Store struct {
	Dir string
	mu  sync.RWMutex
}

func (s *Store) privPath() string { return filepath.Join(s.Dir, PrivateName) }
func (s *Store) pubPath() string  { return filepath.Join(s.Dir, PublicName) }

// Load reads the public key. It returns fs.ErrNotExist if there is no key.
func (s *Store) Load() (*Key, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return readPublic(s.pubPath())
}

// Ensure generates a key if none exists and returns the public key and whether it was newly generated.
func (s *Store) Ensure(comment string) (*Key, bool, error) {
	if k, err := s.Load(); err == nil {
		return k, false, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if k, err := readPublic(s.pubPath()); err == nil {
		return k, false, nil // a concurrent caller already generated it
	}
	if _, err := os.Stat(s.privPath()); err == nil {
		return nil, false, fmt.Errorf("%s exists but public key %s does not: will not overwrite an existing private key, resolve it manually", s.privPath(), s.pubPath())
	}
	k, err := s.generate(comment)
	return k, err == nil, err
}

// Rotate replaces the key with a newly generated one at the same path. The old key is deleted, not kept (4.6).
func (s *Store) Rotate(comment string) (*Key, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.generate(comment)
}

// generate writes a new key pair. The caller holds the write lock.
func (s *Store) generate(comment string) (*Key, error) {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(s.Dir, 0o700); err != nil {
		return nil, err
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(priv, comment)
	if err != nil {
		return nil, err
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		return nil, err
	}
	authorized := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))
	if comment != "" {
		authorized += " " + comment
	}
	// Private key first, then public key. A crash in between leaves a new private key and an old public key;
	// pushes use the old public key, so the client handshake fails instead of silently using the wrong key,
	// and the next rotation or a manual fix recovers.
	if err := atomicfile.Write(s.privPath(), pem.EncodeToMemory(block), 0o600); err != nil {
		return nil, err
	}
	if err := atomicfile.Write(s.pubPath(), []byte(authorized+"\n"), 0o644); err != nil {
		return nil, err
	}
	return &Key{Authorized: authorized, Fingerprint: ssh.FingerprintSHA256(sshPub)}, nil
}

func readPublic(path string) (*Key, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	pk, comment, _, _, err := ssh.ParseAuthorizedKey(data)
	if err != nil {
		return nil, fmt.Errorf("%s is not a valid public key: %w", path, err)
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pk)))
	if comment != "" {
		line += " " + comment
	}
	return &Key{Authorized: line, Fingerprint: ssh.FingerprintSHA256(pk)}, nil
}

// LoadUserKey reads the public key the user set in the config (4.6) and returns any warnings about it.
// The app only pushes this key; it does not rotate it.
func LoadUserKey(path string) (*Key, []string, error) {
	path, err := expandHome(path)
	if err != nil {
		return nil, nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	pk, _, _, _, err := ssh.ParseAuthorizedKey(bytes.TrimSpace(data))
	if err != nil {
		return nil, nil, fmt.Errorf("%s is not a valid public key: %w", path, err)
	}
	var warns []string
	if _, ok := pk.(*ssh.Certificate); ok {
		warns = append(warns, "this is a certificate key; consider using a dedicated key")
	}
	if base := filepath.Base(path); strings.HasPrefix(base, "id_") && filepath.Dir(path) == filepath.Join(homeDir(), ".ssh") {
		warns = append(warns, base+" is a common default key; consider using a dedicated key")
	}
	return &Key{Authorized: strings.TrimSpace(string(data)), Fingerprint: ssh.FingerprintSHA256(pk)}, warns, nil
}

func homeDir() string {
	h, _ := os.UserHomeDir()
	return h
}

func expandHome(p string) (string, error) {
	if p == "~" || strings.HasPrefix(p, "~/") {
		h, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(h, p[1:]), nil
	}
	return p, nil
}

// Age returns the age of the key file, used for periodic automatic rotation (key_rotation). It is based on
// wall-clock difference (4.12).
func (s *Store) Age(now time.Time) (time.Duration, error) {
	fi, err := os.Stat(s.pubPath())
	if err != nil {
		return 0, err
	}
	return now.Sub(fi.ModTime()), nil
}

// Use reads the public key and calls use while holding the read lock: the lock is held for the whole push,
// so rotation waits for it to finish (4.6). Do not call other Store methods inside use: a recursive RWMutex
// read lock deadlocks when a writer is waiting.
func (s *Store) Use(use func(*Key) error) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	k, err := readPublic(s.pubPath())
	if err != nil {
		return err
	}
	return use(k)
}

// UserKey returns a KeySource for the user's own public key.
func UserKey(path string) KeySource {
	return func(use func(*Key) error) error {
		k, _, err := LoadUserKey(path)
		if err != nil {
			return err
		}
		return use(k)
	}
}
