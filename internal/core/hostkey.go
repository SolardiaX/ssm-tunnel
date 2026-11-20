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

	"ssm-tunnel/internal/msg"
)

// HostKeyScope is the scope for clearing host key entries (4.6). In all three scopes instance IDs come only from the app's own config.
type HostKeyScope string

const (
	ScopeTunnel HostKeyScope = "tunnel" // the instance of one tunnel (after reinstalling the instance's OS in place)
	ScopeAll    HostKeyScope = "all"    // the instances of all tunnels in the config
	ScopeStale  HostKeyScope = "stale"  // in the config but no longer present in AWS
)

// HostKeyTargets returns the instance IDs to clear. stale scans profile by profile; skipped lists the profiles that could not be scanned and why.
func HostKeyTargets(ctx context.Context, env *Env, cfg *config.Config, scope HostKeyScope, t *config.Tunnel) (ids []string, skipped map[string]msg.M, err error) {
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
			return nil, nil, &UsageError{errors.New("a tunnel must be specified")}
		}
		add(t.Target)
	case ScopeAll:
		for _, t := range cfg.Tunnels() {
			add(t.Target)
		}
	case ScopeStale:
		skipped = map[string]msg.M{}
		for _, p := range cfg.Profiles {
			if len(p.Tunnels) == 0 {
				continue
			}
			res, err := Scan(ctx, env, cfg, p.Name, ScanOptions{})
			if err != nil {
				skipped[p.Name] = msg.From(err)
				continue
			}
			for r, e := range res.Failed {
				skipped[p.Name+" · "+r] = msg.New(msg.KeyError, "error", e)
			}
			for _, t := range res.Plan.Gone {
				add(t.Target)
			}
		}
	default:
		return nil, nil, &UsageError{fmt.Errorf("unknown scope %q", scope)}
	}
	return ids, skipped, nil
}

// HostKeyPreview lists the entries that would be removed without writing any file.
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

// HostKeyForget removes the entries under the shared state lock (backup first, atomic write, 4.6).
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
