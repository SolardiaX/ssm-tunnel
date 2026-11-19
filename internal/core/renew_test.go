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
		Profiles: []auth.Profile{{Name: "sso", Kind: auth.KindSSO, Allowed: true}, {Name: "ada", Kind: auth.KindProcess, Allowed: true}}}
	(&state.State{AutoLogin: autoLogin}).Save(env.StateDir)
	m := NewManager(env, filepath.Join(dir, "config.yaml"), Hooks{})
	now := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
	calls := 0
	var mu sync.Mutex
	m.now = func() time.Time { return now }
	m.instCheck = map[string]time.Time{"sso": now.Add(time.Hour), "ada": now.Add(time.Hour)} // 不触发实例查询
	m.checkIdentity = func(_ context.Context, p auth.Profile) (*auth.Identity, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		if p.Name == "ada" {
			return nil, errors.New("Midway 过期")
		}
		return &auth.Identity{Profile: p.Name, CanExpire: true, Expires: now.Add(time.Hour)}, nil
	}
	return m, &now, &calls
}

func TestRenewWithAutoLogin(t *testing.T) {
	m, now, calls := renewManager(t, true)
	m.identities["sso"] = &auth.Identity{CanExpire: true, Expires: now.Add(3 * time.Minute)}
	m.identities["ada"] = &auth.Identity{CanExpire: true, Expires: now.Add(2 * time.Minute)}
	m.identities["later"] = &auth.Identity{CanExpire: true, Expires: now.Add(30 * time.Minute)}
	m.renewOnce(context.Background())
	if *calls != 2 {
		t.Fatalf("只续期快过期的 profile：%d 次", *calls)
	}
	if id := m.identities["sso"]; id == nil || !id.Expires.Equal(now.Add(time.Hour)) {
		t.Fatalf("续期成功要更新过期时间：%+v", id)
	}
	if _, ok := m.identities["ada"]; ok {
		t.Fatal("续期失败要标成未登录")
	}
	if _, ok := m.identities["later"]; !ok {
		t.Fatal("还早的不动")
	}
}

func TestNoRenewWithoutAutoLogin(t *testing.T) {
	m, now, calls := renewManager(t, false)
	m.identities["sso"] = &auth.Identity{CanExpire: true, Expires: now.Add(3 * time.Minute)}
	m.identities["ada"] = &auth.Identity{CanExpire: true, Expires: now.Add(-time.Minute)}
	m.renewOnce(context.Background())
	if *calls != 0 {
		t.Fatal("没开自动登录时不续期")
	}
	if _, ok := m.identities["sso"]; !ok {
		t.Fatal("还没过期的保留")
	}
	if _, ok := m.identities["ada"]; ok {
		t.Fatal("已经过期的标成未登录")
	}
}

// 睡眠醒来：墙钟已经过了过期时间，下一次检查就要识别出来。
func TestRenewAfterSleep(t *testing.T) {
	m, now, _ := renewManager(t, false)
	m.identities["sso"] = &auth.Identity{CanExpire: true, Expires: now.Add(time.Hour)}
	*now = now.Add(3 * time.Hour)
	m.renewOnce(context.Background())
	if _, ok := m.identities["sso"]; ok {
		t.Fatal("按墙钟差值判断，睡眠期间过期的要识别出来")
	}
}
