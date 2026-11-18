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
		t.Fatalf("还没有密钥：%v", err)
	}
	k1, created, err := s.Ensure("ssmt@test")
	if err != nil || !created {
		t.Fatalf("应生成新密钥：%v", err)
	}
	if !strings.HasPrefix(k1.Authorized, "ssh-ed25519 ") || !strings.HasSuffix(k1.Authorized, " ssmt@test") || !strings.HasPrefix(k1.Fingerprint, "SHA256:") {
		t.Fatalf("%+v", k1)
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{s.Dir: 0o700, s.privPath(): 0o600, s.pubPath(): 0o644} {
			if fi, _ := os.Stat(path); fi.Mode().Perm() != want {
				t.Errorf("%s 权限 %v，期望 %v", path, fi.Mode().Perm(), want)
			}
		}
	}
	// 私钥能被 OpenSSH 工具读取，并且和公钥配对。
	privPEM, _ := os.ReadFile(s.privPath())
	signer, err := ssh.ParsePrivateKey(privPEM)
	if err != nil {
		t.Fatal(err)
	}
	if ssh.FingerprintSHA256(signer.PublicKey()) != k1.Fingerprint {
		t.Fatal("私钥和公钥不配对")
	}

	k2, created, _ := s.Ensure("ssmt@test")
	if created || k2.Fingerprint != k1.Fingerprint {
		t.Fatal("已有密钥时不应重新生成")
	}
	k3, err := s.Rotate("ssmt@test")
	if err != nil || k3.Fingerprint == k1.Fingerprint {
		t.Fatalf("轮换应生成新密钥：%v", err)
	}
	if k, _ := s.Load(); k.Fingerprint != k3.Fingerprint {
		t.Fatal("轮换后路径不变，读到的是新公钥")
	}
	entries, _ := os.ReadDir(s.Dir)
	if len(entries) != 2 {
		t.Fatalf("旧密钥不保留，也不残留临时文件：%v", entries)
	}
}

func TestEnsureRefusesOrphanPrivateKey(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	os.WriteFile(s.privPath(), []byte("existing"), 0o600)
	if _, _, err := s.Ensure(""); err == nil {
		t.Fatal("只有私钥没有公钥时不应覆盖私钥")
	}
	if b, _ := os.ReadFile(s.privPath()); string(b) != "existing" {
		t.Fatal("私钥被覆盖了")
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
		t.Fatal("无效公钥应报错")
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
		t.Fatalf("45 秒内应复用，实际推送 %d 次", api.calls.Load())
	}
	*now = now.Add(20 * time.Second)
	p.Ensure(ctx)
	if api.calls.Load() != 2 {
		t.Fatal("超过 45 秒应重新推送")
	}
	k, _ := s.Rotate("t")
	p.Ensure(ctx)
	if api.calls.Load() != 3 || api.lastKey.Load() != k.Authorized {
		t.Fatal("轮换后应立即推送新公钥，不复用旧的")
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
		t.Fatalf("并发连接应合并为一次推送，实际 %d 次", api.calls.Load())
	}
}

func TestPushFailureAndTimeout(t *testing.T) {
	api := &fakeEIC{fail: errors.New("AccessDenied")}
	p, _, _ := newPusher(t, api)
	if _, err := p.Ensure(context.Background()); err == nil || p.LastError() == nil {
		t.Fatal("推送失败应返回错误")
	}
	if _, err := p.Ensure(context.Background()); err == nil || api.calls.Load() != 2 {
		t.Fatal("失败不应被缓存成成功")
	}

	slow := &fakeEIC{delay: time.Minute}
	p2, _, _ := newPusher(t, slow)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	begin := time.Now()
	if _, err := p2.Ensure(ctx); err == nil || time.Since(begin) > 2*time.Second {
		t.Fatal("挂住的推送必须按超时失败")
	}
}

// 轮换要等正在进行的推送结束，推送也不会读到写了一半的新密钥。
func TestRotateWaitsForPush(t *testing.T) {
	api := &fakeEIC{delay: 200 * time.Millisecond}
	p, s, _ := newPusher(t, api)
	before, _ := s.Load()
	go p.Ensure(context.Background())
	time.Sleep(50 * time.Millisecond)
	begin := time.Now()
	s.Rotate("t")
	if time.Since(begin) < 100*time.Millisecond {
		t.Fatal("轮换应等推送结束")
	}
	if api.lastKey.Load() != before.Authorized {
		t.Fatal("进行中的推送应使用轮换前的公钥")
	}
}
