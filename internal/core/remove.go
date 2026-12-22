package core

import (
	"context"
	"os"

	"ssm-tunnel/internal/atomicfile"

	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/knownhosts"
	"ssm-tunnel/internal/msg"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/state"
)

// Removing tunnels from the config (4.3): an explicit, confirmed action, typically for tunnels whose instance no longer
// exists. Nothing removes tunnels on its own.

// RemoveResult is what RemoveTunnels did.
type RemoveResult struct {
	Removed  []string // names of the removed tunnels
	HostKeys int      // known_hosts entries removed
}

// RemoveTunnels removes the tunnels from the config file and, in the same step, the known_hosts entries of instances
// that no remaining tunnel uses (4.6): once a tunnel is gone from the config, "stale" can no longer find its entries.
// It runs under the shared state lock (4.9) and returns the written content and the new config.
func RemoveTunnels(env *Env, cfgPath string, ts []*config.Tunnel, opts config.Options) ([]byte, *config.Config, *RemoveResult, error) {
	ids := make([]config.TunnelID, 0, len(ts))
	for _, t := range ts {
		ids = append(ids, t.ID())
	}
	return removeWith(env, cfgPath, ts, opts, func(data []byte) ([]byte, error) { return config.RemoveTunnels(data, ids) })
}

// removeWith writes what edit makes of the config file, given that it removes exactly the tunnels ts (a profile
// removal takes its tunnels with it), and cleans up after them as RemoveTunnels does.
func removeWith(env *Env, cfgPath string, ts []*config.Tunnel, opts config.Options, edit func([]byte) ([]byte, error)) ([]byte, *config.Config, *RemoveResult, error) {
	var out []byte
	var newCfg *config.Config
	res := &RemoveResult{}
	ids := make([]config.TunnelID, 0, len(ts))
	for _, t := range ts {
		ids = append(ids, t.ID())
		res.Removed = append(res.Removed, t.Name)
	}
	err := WithStateLock(env.StateDir, func() error {
		data, err := os.ReadFile(cfgPath)
		if err != nil {
			return err
		}
		if out, err = edit(data); err != nil {
			return err
		}
		if err := atomicfile.WritePreserving(cfgPath, out, 0o600); err != nil {
			return err
		}
		if newCfg, err = config.Parse(out, opts); err != nil {
			return err
		}
		used := map[string]bool{}
		for _, t := range newCfg.Tunnels() {
			used[t.Target] = true
		}
		var targets []string
		for _, t := range ts {
			if !used[t.Target] {
				used[t.Target] = true // once
				targets = append(targets, t.Target)
			}
		}
		if len(targets) == 0 {
			return nil
		}
		kh, err := paths.KnownHosts()
		if err != nil {
			return nil // the config is written; known_hosts is best effort
		}
		if plan, err := knownhosts.Forget(kh, targets); err == nil && plan != nil {
			res.HostKeys = len(plan.Remove)
		}
		return nil
	})
	if err != nil {
		return nil, nil, nil, err
	}
	// Per-tunnel memory in the state file goes with the tunnel (last-write-wins, not under the lock, 4.9).
	st, _ := state.Load(env.StateDir)
	for _, id := range ids {
		delete(st.RDPConfirmed, id.String())
		delete(st.AccessDenied, "start-session/"+id.String())
	}
	st.Save(env.StateDir)
	return out, newCfg, res, nil
}

// GoneTunnels scans each profile that has tunnels and returns the tunnels whose instance no longer exists in a region
// that was scanned (4.3). skipped lists profiles and regions that could not be checked, so their tunnels are never
// reported as gone.
func GoneTunnels(ctx context.Context, env *Env, cfg *config.Config) (gone []*config.Tunnel, skipped map[string]msg.M) {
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
		gone = append(gone, res.Plan.Gone...)
	}
	return gone, skipped
}
