package core

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/state"
)

func renewManager(t *testing.T, autoLogin bool) (*Manager, *time.Time, *int) {
	dir := t.TempDir()
	env := &Env{StateDir: filepath.Join(dir, "state"), Secrets: &Secrets{},
		Profiles: []auth.Profile{{Name: "sso", Kind: auth.KindSSO, Allowed: true}, {Name: "process", Kind: auth.KindProcess, Allowed: true}}}
	(&state.State{AutoLogin: autoLogin}).Save(env.StateDir)
	m := NewManager(env, filepath.Join(dir, "config.yaml"), Hooks{})
	now := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
	calls := 0
	var mu sync.Mutex
	m.now = func() time.Time { return now }
	m.instCheck = map[string]time.Time{"sso": now.Add(time.Hour), "process": now.Add(time.Hour)} // do not trigger instance queries
	m.checkIdentity = func(_ context.Context, p auth.Profile) (*auth.Identity, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		if p.Name == "process" {
			return nil, errors.New("sign-in expired")
		}
		return &auth.Identity{Profile: p.Name, CanExpire: true, Expires: now.Add(time.Hour)}, nil
	}
	return m, &now, &calls
}

func TestRenewWithAutoLogin(t *testing.T) {
	m, now, calls := renewManager(t, true)
	m.identities["sso"] = &auth.Identity{CanExpire: true, Expires: now.Add(3 * time.Minute)}
	m.identities["process"] = &auth.Identity{CanExpire: true, Expires: now.Add(2 * time.Minute)}
	m.identities["later"] = &auth.Identity{CanExpire: true, Expires: now.Add(30 * time.Minute)}
	m.renewOnce(context.Background())
	if *calls != 2 {
		t.Fatalf("only profiles about to expire are renewed: %d calls", *calls)
	}
	if id := m.identities["sso"]; id == nil || !id.Expires.Equal(now.Add(time.Hour)) {
		t.Fatalf("a successful renewal must update the expiry: %+v", id)
	}
	if _, ok := m.identities["process"]; ok {
		t.Fatal("a failed renewal must mark the account signed out")
	}
	if _, ok := m.identities["later"]; !ok {
		t.Fatal("ones far from expiry are left alone")
	}
}

func TestNoRenewWithoutAutoLogin(t *testing.T) {
	m, now, calls := renewManager(t, false)
	m.identities["sso"] = &auth.Identity{CanExpire: true, Expires: now.Add(3 * time.Minute)}
	m.identities["process"] = &auth.Identity{CanExpire: true, Expires: now.Add(-time.Minute)}
	m.renewOnce(context.Background())
	if *calls != 0 {
		t.Fatal("no renewal when auto sign-in is off")
	}
	if _, ok := m.identities["sso"]; !ok {
		t.Fatal("not yet expired ones are kept")
	}
	if _, ok := m.identities["process"]; ok {
		t.Fatal("already expired ones are marked signed out")
	}
}

// Wake from sleep: the wall clock is already past the expiry, and the next check must detect it.
func TestRenewAfterSleep(t *testing.T) {
	m, now, _ := renewManager(t, false)
	m.identities["sso"] = &auth.Identity{CanExpire: true, Expires: now.Add(time.Hour)}
	*now = now.Add(3 * time.Hour)
	m.renewOnce(context.Background())
	if _, ok := m.identities["sso"]; ok {
		t.Fatal("expiry is judged by wall-clock difference; expiries during sleep must be detected")
	}
}
