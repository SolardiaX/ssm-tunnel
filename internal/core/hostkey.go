package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/knownhosts"
	"ssm-tunnel/internal/paths"
)

// HostKeyScope 是清理主机密钥记录的范围（4.6）。三种范围的实例 ID 都只来自 app 自己的配置。
type HostKeyScope string

const (
	ScopeTunnel HostKeyScope = "tunnel" // 一条隧道的实例（实例原地重装系统后用）
	ScopeAll    HostKeyScope = "all"    // 配置里所有隧道的实例
	ScopeStale  HostKeyScope = "stale"  // 配置里有、但实例在 AWS 上已不存在
)

// HostKeyTargets 返回要清理的实例 ID。stale 要逐个 profile 扫描，skipped 是没能扫描的 profile 及原因。
func HostKeyTargets(ctx context.Context, env *Env, cfg *config.Config, scope HostKeyScope, t *config.Tunnel) (ids []string, skipped map[string]string, err error) {
	seen := map[string]bool{}
	add := func(id string) {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	switch scope {
	case ScopeTunnel:
		if t == nil {
			return nil, nil, &UsageError{errors.New("需要指定隧道")}
		}
		add(t.Target)
	case ScopeAll:
		for _, t := range cfg.Tunnels() {
			add(t.Target)
		}
	case ScopeStale:
		skipped = map[string]string{}
		for _, p := range cfg.Profiles {
			if len(p.Tunnels) == 0 {
				continue
			}
			res, err := Scan(ctx, env, cfg, p.Name, ScanOptions{})
			if err != nil {
				skipped[p.Name] = err.Error()
				continue
			}
			for r, e := range res.Failed {
				skipped[p.Name+" · "+r] = e
			}
			for _, t := range res.Plan.Gone {
				add(t.Target)
			}
		}
	default:
		return nil, nil, &UsageError{fmt.Errorf("未知的范围 %q", scope)}
	}
	return ids, skipped, nil
}

// HostKeyPreview 列出将要删除的条目，不写任何文件。
func HostKeyPreview(ids []string) (*knownhosts.Plan, string, error) {
	path, err := paths.KnownHosts()
	if err != nil {
		return nil, "", err
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, "", err
	}
	plan, err := knownhosts.Prepare(data, ids)
	return plan, path, err
}

// HostKeyForget 在共享状态锁内删除条目（先备份，原子写入，4.6）。
func HostKeyForget(stateDir string, ids []string) (*knownhosts.Plan, string, error) {
	path, err := paths.KnownHosts()
	if err != nil {
		return nil, "", err
	}
	var plan *knownhosts.Plan
	err = WithStateLock(stateDir, func() error {
		var err error
		plan, err = knownhosts.Forget(path, ids)
		return err
	})
	return plan, path, err
}
