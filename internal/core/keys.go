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

// WithStateLock runs f under the shared state lock (4.9).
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

// KeyComment is the comment of the app-managed key. It includes the hostname so CloudTrail and instance logs show which device it is.
func KeyComment() string {
	host, _ := os.Hostname()
	return "ssmt@" + strings.SplitN(host, ".", 2)[0]
}

// KeyStore returns the app-managed key.
func KeyStore() (*sshkey.Store, error) {
	dir, err := paths.SSHDir()
	if err != nil {
		return nil, err
	}
	return &sshkey.Store{Dir: dir}, nil
}

// RecordKey records the key fingerprint and creation time in the state file.
func RecordKey(stateDir string, k *sshkey.Key) {
	st, _ := state.Load(stateDir)
	st.SSHKey = &state.SSHKey{Fingerprint: k.Fingerprint, CreatedAt: time.Now().UTC()}
	st.Save(stateDir)
}

// RotateKey rotates the app-managed key under the shared state lock.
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

// EnsureKey generates a key if none exists (under the shared state lock) and reports whether it was newly generated.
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

// maybeAutoRotate rotates automatically when key_rotation is due (off by default, 4.6). It compares wall-clock time (4.12).
func maybeAutoRotate(stateDir string, store *sshkey.Store, every time.Duration, h Hooks, tunnel string) {
	if every <= 0 {
		return
	}
	if age, err := store.Age(time.Now()); err != nil || age < every {
		return
	}
	err := WithStateLock(stateDir, func() error {
		if age, err := store.Age(time.Now()); err != nil || age < every {
			return err // check again under the lock: another process may have just rotated it
		}
		k, err := store.Rotate(KeyComment())
		if err == nil {
			RecordKey(stateDir, k)
			h.emit(Event{Tunnel: tunnel, Level: Warn, Notify: true, Text: fmt.Sprintf(
				"Key is %d days old and was rotated automatically (new fingerprint %s); tools that imported the private key (such as Termius) need to re-import it", int(every.Hours()/24), k.Fingerprint)})
		}
		return err
	})
	if err != nil {
		h.emit(Event{Tunnel: tunnel, Level: Warn, Text: "Automatic key rotation failed: " + err.Error()})
	}
}

// keyPusher prepares the public key push for an SSH tunnel. It generates the app-managed key if it does not exist.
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
		h.emit(Event{Tunnel: t.Name, Text: fmt.Sprintf("Generated app-managed SSH key %s (%s)", paths.ManagedKeyDisplay, k.Fingerprint)})
	} else {
		maybeAutoRotate(stateDir, store, rotateEvery, h, t.Name)
	}
	p.Source = store.Use
	return p, nil
}

// RegenSSHConfig regenerates ~/.ssh/ssm-tunnel/ssh_config from the config (writes only when the content differs, 4.10.2).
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
			h.emit(Event{Text: "ssh_config updated"})
		}
	}
	if err != nil {
		h.emit(Event{Level: Warn, Text: "Failed to generate ssh_config: " + err.Error()})
	}
	for _, w := range warns {
		h.emit(Event{Tunnel: w.Tunnel, Level: Warn, Text: w.Msg})
	}
}
