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

// 文件名（在 ~/.ssh/ssm-tunnel/ 下，4.1）。
const (
	PrivateName = "id_ed25519"
	PublicName  = "id_ed25519.pub"
)

// Key 是一把公钥及其元数据。app **只读公钥**，生成之后不再读取私钥（4.6）。
type Key struct {
	Authorized  string // authorized_keys 格式的一行，推送时用
	Fingerprint string // SHA256:...，写进日志，可以和 CloudTrail 对照
}

// Store 管理 app 自己的密钥。mu 是进程内的推送锁：轮换期间不允许推送，
// 避免某次推送用了旧公钥、客户端却读到了新私钥。跨进程还要另外取共享状态锁（4.9）。
type Store struct {
	Dir string
	mu  sync.RWMutex
}

func (s *Store) privPath() string { return filepath.Join(s.Dir, PrivateName) }
func (s *Store) pubPath() string  { return filepath.Join(s.Dir, PublicName) }

// Load 读取公钥。密钥不存在时返回 fs.ErrNotExist。
func (s *Store) Load() (*Key, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return readPublic(s.pubPath())
}

// Ensure 在密钥不存在时生成一把，返回公钥和是否新生成。
func (s *Store) Ensure(comment string) (*Key, bool, error) {
	if k, err := s.Load(); err == nil {
		return k, false, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if k, err := readPublic(s.pubPath()); err == nil {
		return k, false, nil // 并发的另一方已经生成了
	}
	if _, err := os.Stat(s.privPath()); err == nil {
		return nil, false, fmt.Errorf("%s 存在但公钥 %s 不存在：不会覆盖已有的私钥，请手工处理", s.privPath(), s.pubPath())
	}
	k, err := s.generate(comment)
	return k, err == nil, err
}

// Rotate 生成新密钥替换旧的，路径不变。旧密钥直接删除，不保留（4.6）。
func (s *Store) Rotate(comment string) (*Key, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.generate(comment)
}

// generate 写入新密钥对。调用方持有写锁。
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
	// 先私钥后公钥。中间崩溃时私钥是新的、公钥是旧的；推送用旧公钥，
	// 客户端握手失败而不是静默用错密钥，下次轮换或手工处理即可恢复。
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
		return nil, fmt.Errorf("%s 不是有效的公钥：%w", path, err)
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pk)))
	if comment != "" {
		line += " " + comment
	}
	return &Key{Authorized: line, Fingerprint: ssh.FingerprintSHA256(pk)}, nil
}

// LoadUserKey 读取用户在配置里指定的公钥（4.6），并给出需要提醒的问题。
// app 只负责推送这把公钥，不负责轮换。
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
		return nil, nil, fmt.Errorf("%s 不是有效的公钥：%w", path, err)
	}
	var warns []string
	if _, ok := pk.(*ssh.Certificate); ok {
		warns = append(warns, "这是一把带证书的公钥，建议换成专用密钥")
	}
	if base := filepath.Base(path); strings.HasPrefix(base, "id_") && filepath.Dir(path) == filepath.Join(homeDir(), ".ssh") {
		warns = append(warns, base+" 是常用的默认密钥，建议换成专用密钥")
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

// Age 返回密钥文件的年龄，用于定期自动轮换（key_rotation）。基于墙钟差值（4.12）。
func (s *Store) Age(now time.Time) (time.Duration, error) {
	fi, err := os.Stat(s.pubPath())
	if err != nil {
		return 0, err
	}
	return now.Sub(fi.ModTime()), nil
}

// Use 在持有读锁的情况下读取公钥并调用 use：推送全程持锁，轮换会等推送结束（4.6）。
// 不要在 use 里再调用 Store 的其他方法：RWMutex 重复加读锁在有写方等待时会死锁。
func (s *Store) Use(use func(*Key) error) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	k, err := readPublic(s.pubPath())
	if err != nil {
		return err
	}
	return use(k)
}

// UserKey 返回用户自己的公钥的 KeySource。
func UserKey(path string) KeySource {
	return func(use func(*Key) error) error {
		k, _, err := LoadUserKey(path)
		if err != nil {
			return err
		}
		return use(k)
	}
}
