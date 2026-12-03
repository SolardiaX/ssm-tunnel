package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/testenv"
)

const removeCfg = `profiles:
  - profile: dev
    tunnels:
      - name: web-ssh
        region: us-east-1
        target: i-0123456789abcdef0
        remote_port: 22
        local_port: 23001
        ssh:
          os_user: ec2-user
      - name: web-app
        region: us-east-1
        target: i-0123456789abcdef0
        remote_port: 8080
        local_port: 23002
      - name: old-box
        region: us-east-1
        target: i-0123456789abcdef1
        remote_port: 22
        local_port: 23003
        ssh:
          os_user: ubuntu
`

func TestRemoveTunnelsForgetsUnusedHostKeys(t *testing.T) {
	home := t.TempDir()
	testenv.Home(t, home)
	cfgPath := filepath.Join(home, "config.yaml")
	os.WriteFile(cfgPath, []byte(removeCfg), 0o600)
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	kh := filepath.Join(home, ".ssh", "known_hosts")
	os.WriteFile(kh, []byte("i-0123456789abcdef0 ssh-ed25519 AAAAa\ni-0123456789abcdef1 ssh-ed25519 AAAAb\ngithub.com ssh-ed25519 AAAAc\n"), 0o600)
	env := &Env{StateDir: filepath.Join(home, "state")}
	os.MkdirAll(env.StateDir, 0o700)
	cfg, err := config.Parse([]byte(removeCfg), config.Options{})
	if err != nil {
		t.Fatal(err)
	}
	pick := func(names ...string) (ts []*config.Tunnel) {
		for _, n := range names {
			tn, _ := cfg.TunnelByName(n)
			ts = append(ts, tn)
		}
		return ts
	}

	// web-app goes, but web-ssh still uses the instance: its host key stays.
	_, newCfg, res, err := RemoveTunnels(env, cfgPath, pick("web-app", "old-box"), config.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(newCfg.Tunnels()) != 1 || res.HostKeys != 1 {
		t.Fatalf("tunnels=%d hostKeys=%d", len(newCfg.Tunnels()), res.HostKeys)
	}
	got, _ := os.ReadFile(kh)
	if !strings.Contains(string(got), "i-0123456789abcdef0") || strings.Contains(string(got), "i-0123456789abcdef1") || !strings.Contains(string(got), "github.com") {
		t.Fatalf("known_hosts:\n%s", got)
	}
}
