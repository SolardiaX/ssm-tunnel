package core

import (
	"os"
	"path/filepath"
	"testing"

	"ssm-tunnel/internal/auth"

	"sync"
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

// Every status the Manager publishes carries a higher Rev than the previous one, and the snapshot reports the
// latest, so the UI can drop updates that arrive out of order.
func TestStatusRevisions(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.yaml")
	os.WriteFile(cfg, []byte(`profiles:
  - profile: dev
    tunnels:
      - {name: web, region: us-east-1, target: i-0123456789abcdef0, remote_port: 22, local_port: 23011, ssh: {}}
`), 0o600)
	// No ssh.os_user: Connect fails right after its first publish, before any AWS call.
	env := &Env{StateDir: filepath.Join(dir, "state"), Secrets: &Secrets{},
		Profiles: []auth.Profile{{Name: "dev", Kind: auth.KindSSO, Allowed: true}}}
	var mu sync.Mutex
	var revs []uint64
	m := NewManager(env, cfg, Hooks{Emit: func(e Event) {
		if e.Status != nil {
			mu.Lock()
			revs = append(revs, e.Status.Rev)
			mu.Unlock()
		}
	}})
	id := m.Snapshot().Tunnels[0].ID
	if err := m.Connect(id, ConnectOptions{}); err != nil {
		t.Fatal(err)
	}
	m.Disconnect("web", id) // waits for the run to finish
	mu.Lock()
	defer mu.Unlock()
	if len(revs) < 2 {
		t.Fatalf("want at least connecting + failed, got %v", revs)
	}
	for i := 1; i < len(revs); i++ {
		if revs[i] <= revs[i-1] {
			t.Fatalf("revisions must increase: %v", revs)
		}
	}
	if got := m.Snapshot().Tunnels[0].Rev; got != revs[len(revs)-1] {
		t.Fatalf("snapshot rev %d, last published %d", got, revs[len(revs)-1])
	}
}
