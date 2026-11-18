package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2instanceconnect"

	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/filelock"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/sshconfig"
	"ssm-tunnel/internal/sshkey"
	"ssm-tunnel/internal/state"
)

// WithStateLock 在共享状态锁内执行 f（4.9）。
func WithStateLock(stateDir string, f func() error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	lock, err := filelock.Acquire(ctx, filepath.Join(stateDir, filelock.FileName))
	if err != nil {
		return err
	}
	defer lock.Release()
	return f()
}

// KeyComment 是 app 管理的密钥的注释，带上主机名，在 CloudTrail 和实例日志里能分辨是哪台设备。
func KeyComment() string {
	host, _ := os.Hostname()
	return "ssmt@" + strings.SplitN(host, ".", 2)[0]
}

// KeyStore 返回 app 管理的密钥。
func KeyStore() (*sshkey.Store, error) {
	dir, err := paths.SSHDir()
	if err != nil {
		return nil, err
	}
	return &sshkey.Store{Dir: dir}, nil
}

// RecordKey 把密钥指纹和生成时间记进状态文件。
func RecordKey(stateDir string, k *sshkey.Key) {
	st, _ := state.Load(stateDir)
	st.SSHKey = &state.SSHKey{Fingerprint: k.Fingerprint, CreatedAt: time.Now().UTC()}
	st.Save(stateDir)
}

// RotateKey 在共享状态锁内轮换 app 管理的密钥。
func RotateKey(stateDir string) (*sshkey.Key, error) {
	store, err := KeyStore()
	if err != nil {
		return nil, err
	}
	var k *sshkey.Key
	err = WithStateLock(stateDir, func() error {
		var err error
		if k, err = store.Rotate(KeyComment()); err == nil {
			RecordKey(stateDir, k)
		}
		return err
	})
	return k, err
}

// EnsureKey 在密钥不存在时生成一把（共享状态锁内），返回是否新生成。
func EnsureKey(stateDir string) (*sshkey.Key, bool, error) {
	store, err := KeyStore()
	if err != nil {
		return nil, false, err
	}
	if k, err := store.Load(); err == nil {
		return k, false, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, false, err
	}
	var k *sshkey.Key
	var created bool
	err = WithStateLock(stateDir, func() error {
		var err error
		if k, created, err = store.Ensure(KeyComment()); err == nil && created {
			RecordKey(stateDir, k)
		}
		return err
	})
	return k, created, err
}

// maybeAutoRotate 在 key_rotation 到期时自动轮换（默认关闭，4.6）。按墙钟差值判断（4.12）。
func maybeAutoRotate(stateDir string, store *sshkey.Store, every time.Duration, h Hooks, tunnel string) {
	if every <= 0 {
		return
	}
	if age, err := store.Age(time.Now()); err != nil || age < every {
		return
	}
	err := WithStateLock(stateDir, func() error {
		if age, err := store.Age(time.Now()); err != nil || age < every {
			return err // 锁内再判断一次：别的进程可能刚轮换过
		}
		k, err := store.Rotate(KeyComment())
		if err == nil {
			RecordKey(stateDir, k)
			h.emit(Event{Tunnel: tunnel, Level: Warn, Notify: true, Text: fmt.Sprintf(
				"密钥已满 %d 天，已自动轮换（新指纹 %s）；导入过私钥的工具（如 Termius）需要重新导入", int(every.Hours()/24), k.Fingerprint)})
		}
		return err
	})
	if err != nil {
		h.emit(Event{Tunnel: tunnel, Level: Warn, Text: "自动轮换密钥失败：" + err.Error()})
	}
}

// keyPusher 为 SSH 隧道准备公钥推送。app 管理的密钥不存在时生成一把。
func keyPusher(awsCfg aws.Config, t *config.Tunnel, stateDir string, rotateEvery time.Duration, h Hooks) (*sshkey.Pusher, error) {
	p := &sshkey.Pusher{API: ec2instanceconnect.NewFromConfig(awsCfg), Target: t.Target, OSUser: t.SSH.OSUser}
	if t.SSH.PublicKey != "" {
		_, warns, err := sshkey.LoadUserKey(t.SSH.PublicKey)
		if err != nil {
			return nil, err
		}
		for _, w := range warns {
			h.emit(Event{Tunnel: t.Name, Level: Warn, Text: w})
		}
		p.Source = sshkey.UserKey(t.SSH.PublicKey)
		return p, nil
	}
	store, err := KeyStore()
	if err != nil {
		return nil, err
	}
	k, created, err := EnsureKey(stateDir)
	if err != nil {
		return nil, err
	}
	if created {
		h.emit(Event{Tunnel: t.Name, Text: fmt.Sprintf("已生成 app 管理的 SSH 密钥 %s（%s）", paths.ManagedKeyDisplay, k.Fingerprint)})
	} else {
		maybeAutoRotate(stateDir, store, rotateEvery, h, t.Name)
	}
	p.Source = store.Use
	return p, nil
}

// RegenSSHConfig 按配置重新生成 ~/.ssh/ssm-tunnel/ssh_config（内容有差异才写，4.10.2）。
func RegenSSHConfig(cfg *config.Config, h Hooks) {
	if !cfg.Defaults.GenerateSSHConfig {
		return
	}
	dir, err := paths.SSHDir()
	if err != nil {
		h.emit(Event{Level: Warn, Text: err.Error()})
		return
	}
	out, warns, err := sshconfig.Generate(cfg)
	if err == nil {
		var changed bool
		if changed, err = sshconfig.Write(filepath.Join(dir, "ssh_config"), out); changed {
			h.emit(Event{Text: "ssh_config 已更新"})
		}
	}
	if err != nil {
		h.emit(Event{Level: Warn, Text: "生成 ssh_config 失败：" + err.Error()})
	}
	for _, w := range warns {
		h.emit(Event{Tunnel: w.Tunnel, Level: Warn, Text: w.Msg})
	}
}
