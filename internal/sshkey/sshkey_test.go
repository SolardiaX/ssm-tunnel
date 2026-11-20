package sshkey

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2instanceconnect"
	"golang.org/x/crypto/ssh"
)

func TestEnsureAndRotate(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "ssm-tunnel")}
	if _, err := s.Load(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no key yet: %v", err)
	}
	k1, created, err := s.Ensure("ssmt@test")
	if err != nil || !created {
		t.Fatalf("should generate a new key: %v", err)
	}
	if !strings.HasPrefix(k1.Authorized, "ssh-ed25519 ") || !strings.HasSuffix(k1.Authorized, " ssmt@test") || !strings.HasPrefix(k1.Fingerprint, "SHA256:") {
		t.Fatalf("%+v", k1)
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{s.Dir: 0o700, s.privPath(): 0o600, s.pubPath(): 0o644} {
			if fi, _ := os.Stat(path); fi.Mode().Perm() != want {
				t.Errorf("%s mode %v, want %v", path, fi.Mode().Perm(), want)
			}
		}
	}
	// The private key is readable by OpenSSH tools and matches the public key.
	privPEM, _ := os.ReadFile(s.privPath())
	signer, err := ssh.ParsePrivateKey(privPEM)
	if err != nil {
		t.Fatal(err)
	}
	if ssh.FingerprintSHA256(signer.PublicKey()) != k1.Fingerprint {
		t.Fatal("private and public keys do not match")
	}

	k2, created, _ := s.Ensure("ssmt@test")
	if created || k2.Fingerprint != k1.Fingerprint {
		t.Fatal("should not regenerate when a key exists")
	}
	k3, err := s.Rotate("ssmt@test")
	if err != nil || k3.Fingerprint == k1.Fingerprint {
		t.Fatalf("rotation should generate a new key: %v", err)
	}
	if k, _ := s.Load(); k.Fingerprint != k3.Fingerprint {
		t.Fatal("after rotation the path is unchanged and should yield the new public key")
	}
	entries, _ := os.ReadDir(s.Dir)
	if len(entries) != 2 {
		t.Fatalf("old key should not be kept and no temp files should remain: %v", entries)
	}
}

func TestEnsureRefusesOrphanPrivateKey(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	os.WriteFile(s.privPath(), []byte("existing"), 0o600)
	if _, _, err := s.Ensure(""); err == nil {
		t.Fatal("should not overwrite the private key when only it exists without a public key")
	}
	if b, _ := os.ReadFile(s.privPath()); string(b) != "existing" {
		t.Fatal("private key was overwritten")
	}
}

func TestLoadUserKey(t *testing.T) {
	dir := t.TempDir()
	s := &Store{Dir: dir}
	k, _, _ := s.Ensure("me")
	path := filepath.Join(dir, "team.pub")
	os.WriteFile(path, []byte(k.Authorized+"\n"), 0o644)
	got, warns, err := LoadUserKey(path)
	if err != nil || got.Fingerprint != k.Fingerprint || len(warns) != 0 {
		t.Fatalf("%+v %v %v", got, warns, err)
	}
	os.WriteFile(path, []byte("not a key"), 0o644)
	if _, _, err := LoadUserKey(path); err == nil {
		t.Fatal("invalid public key should fail")
	}
}

type fakeEIC struct {
	calls   atomic.Int32
	delay   time.Duration
	fail    error
	lastKey atomic.Value
}

func (f *fakeEIC) SendSSHPublicKey(ctx context.Context, in *ec2instanceconnect.SendSSHPublicKeyInput, _ ...func(*ec2instanceconnect.Options)) (*ec2instanceconnect.SendSSHPublicKeyOutput, error) {
	f.calls.Add(1)
	f.lastKey.Store(aws.ToString(in.SSHPublicKey))
	select {
	case <-time.After(f.delay):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if f.fail != nil {
		return nil, f.fail
	}
	return &ec2instanceconnect.SendSSHPublicKeyOutput{Success: true}, nil
}

func newPusher(t *testing.T, api API) (*Pusher, *Store, *time.Time) {
	s := &Store{Dir: t.TempDir()}
	if _, _, err := s.Ensure("t"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	p := &Pusher{API: api, Target: "i-0a1b2c3d4e5f67890", OSUser: "ubuntu", Source: s.Use, Now: func() time.Time { return now }}
	return p, s, &now
}

func TestPushReuseWindow(t *testing.T) {
	api := &fakeEIC{}
	p, s, now := newPusher(t, api)
	ctx := context.Background()
	p.Ensure(ctx)
	*now = now.Add(30 * time.Second)
	p.Ensure(ctx)
	if api.calls.Load() != 1 {
		t.Fatalf("should reuse within 45 seconds, got %d pushes", api.calls.Load())
	}
	*now = now.Add(20 * time.Second)
	p.Ensure(ctx)
	if api.calls.Load() != 2 {
		t.Fatal("should push again after 45 seconds")
	}
	k, _ := s.Rotate("t")
	p.Ensure(ctx)
	if api.calls.Load() != 3 || api.lastKey.Load() != k.Authorized {
		t.Fatal("should push the new key right after rotation, not reuse the old one")
	}
}

func TestPushConcurrentCoalesced(t *testing.T) {
	api := &fakeEIC{delay: 100 * time.Millisecond}
	p, _, _ := newPusher(t, api)
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() { defer wg.Done(); p.Ensure(context.Background()) }()
	}
	wg.Wait()
	if api.calls.Load() != 1 {
		t.Fatalf("concurrent connections should coalesce into one push, got %d", api.calls.Load())
	}
}

func TestPushFailureAndTimeout(t *testing.T) {
	api := &fakeEIC{fail: errors.New("AccessDenied")}
	p, _, _ := newPusher(t, api)
	if _, err := p.Ensure(context.Background()); err == nil || p.LastError() == nil {
		t.Fatal("failed push should return an error")
	}
	if _, err := p.Ensure(context.Background()); err == nil || api.calls.Load() != 2 {
		t.Fatal("a failure must not be cached as success")
	}

	slow := &fakeEIC{delay: time.Minute}
	p2, _, _ := newPusher(t, slow)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	begin := time.Now()
	if _, err := p2.Ensure(ctx); err == nil || time.Since(begin) > 2*time.Second {
		t.Fatal("a hung push must fail on timeout")
	}
}

// Rotation waits for an in-flight push, and a push never reads a half-written new key.
func TestRotateWaitsForPush(t *testing.T) {
	api := &fakeEIC{delay: 200 * time.Millisecond}
	p, s, _ := newPusher(t, api)
	before, _ := s.Load()
	go p.Ensure(context.Background())
	time.Sleep(50 * time.Millisecond)
	begin := time.Now()
	s.Rotate("t")
	if time.Since(begin) < 100*time.Millisecond {
		t.Fatal("rotation should wait for the push to finish")
	}
	if api.lastKey.Load() != before.Authorized {
		t.Fatal("in-flight push should use the pre-rotation public key")
	}
}
