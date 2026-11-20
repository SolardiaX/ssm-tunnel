package core

import (
	"os"
	"path/filepath"
	"testing"

	"ssm-tunnel/internal/auth"
)

// Before connecting, the RDP user name in the connection info is derived from the known identity, like the connect
// flow does, without calling AWS.
func TestInfoDerivesRDPUser(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.yaml")
	os.WriteFile(cfg, []byte(`profiles:
  - profile: dev
    tunnels:
      - {name: win, region: us-east-1, target: i-0123456789abcdef0, remote_port: 3389, local_port: 23010, rdp: {provision_account: true}}
`), 0o600)
	env := &Env{StateDir: filepath.Join(dir, "state"), Secrets: &Secrets{},
		Profiles: []auth.Profile{{Name: "dev", Kind: auth.KindSSO, Allowed: true}}}
	m := NewManager(env, cfg, Hooks{})
	snap := m.Snapshot()
	if len(snap.Tunnels) != 1 {
		t.Fatalf("config not loaded: %+v", snap.Config)
	}
	id := snap.Tunnels[0].ID
	user := func() string {
		info, err := m.Info(id)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range info.Items {
			if it.Key == "rdp_user" {
				return it.Value
			}
		}
		return ""
	}
	if u := user(); u != "" {
		t.Fatalf("no identity yet: want no user, got %q", u)
	}
	m.identities["dev"] = &auth.Identity{SessionName: "Alice.Example"}
	if u := user(); u != "ssmt-alice.example" {
		t.Fatalf("derived user = %q", u)
	}
}
