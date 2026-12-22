package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/aws/aws-sdk-go-v2/service/ec2"

	"ssm-tunnel/internal/atomicfile"
	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/discovery"
	"ssm-tunnel/internal/msg"
)

// Adding and removing profiles from the app (4.1, "Editing from the app"): the Settings window's Accounts page. A
// profile's regions are changed with UpdateConfig (scope "profile", key "regions").

// AddProfile adds a profile from ~/.aws/config to the config file, with no tunnels yet, so it shows in the menu and
// can be scanned (4.3). It runs under the shared state lock (4.9).
func (m *Manager) AddProfile(name string, regions []string) error {
	p, ok := auth.Find(m.env.Profiles, name)
	if !ok {
		return &UsageError{msg.Errorf("profile.not_found", "profile", name)}
	}
	if !p.Allowed {
		return &UsageError{msg.Errorf("profile.unavailable", "profile", name, "reason", p.Reason)}
	}
	var out []byte
	var old, newCfg *config.Config
	err := WithStateLock(m.env.StateDir, func() error {
		data, err := readConfig(m.cfgPath)
		if err != nil {
			return err
		}
		if old, err = config.Parse(data, m.configOptions()); err != nil {
			return &UsageError{msg.Errorf("config.fix_first", "error", err.Error())}
		}
		for _, cp := range old.Profiles {
			if cp.Name == name {
				return &UsageError{msg.Errorf("profile.in_config", "profile", name)}
			}
		}
		if out, err = config.AddProfile(data, name, regions); err != nil {
			return &InvalidChangeError{err}
		}
		if newCfg, err = config.Parse(out, m.configOptions()); err != nil {
			return &InvalidChangeError{err}
		}
		if err := os.MkdirAll(filepath.Dir(m.cfgPath), 0o700); err != nil {
			return err
		}
		return atomicfile.WritePreserving(m.cfgPath, out, 0o600)
	})
	if err != nil {
		return err
	}
	m.watcher.NoteWritten(out, newCfg) // our own write (4.8)
	m.applyConfig(newCfg, config.Compare(old, newCfg), true)
	m.hooks.emit(Event{Text: fmt.Sprintf("Added profile %s", name)})
	return nil
}

// RemoveProfile removes a profile and its tunnels from the config file, after disconnecting them, and the known_hosts
// entries no remaining tunnel uses, as RemoveTunnels does (4.3). Send it only after the user confirmed.
func (m *Manager) RemoveProfile(name string) (*RemoveResult, error) {
	m.mu.Lock()
	cfg := m.cfg
	m.mu.Unlock()
	if cfg == nil {
		return nil, &UsageError{msg.Errorf("profile.not_in_config", "profile", name)}
	}
	found := false
	var ts []*config.Tunnel
	for i := range cfg.Profiles {
		if cfg.Profiles[i].Name == name {
			found = true
			for j := range cfg.Profiles[i].Tunnels {
				ts = append(ts, &cfg.Profiles[i].Tunnels[j])
			}
		}
	}
	if !found {
		return nil, &UsageError{msg.Errorf("profile.not_in_config", "profile", name)}
	}
	for _, t := range ts {
		m.Disconnect(t.Name, t.ID().String())
	}
	out, newCfg, res, err := removeWith(m.env, m.cfgPath, ts, m.configOptions(), func(data []byte) ([]byte, error) {
		out, err := config.RemoveProfile(data, name)
		if err != nil {
			return nil, &InvalidChangeError{err}
		}
		return out, nil
	})
	if err != nil {
		return nil, err
	}
	m.watcher.NoteWritten(out, newCfg) // our own write (4.8)
	m.mu.Lock()
	for _, t := range ts {
		delete(m.status, t.ID().String())
		delete(m.instances, t.ID().String())
	}
	m.mu.Unlock()
	m.applyConfig(newCfg, config.Compare(cfg, newCfg), true)
	m.hooks.emit(Event{Text: fmt.Sprintf("Removed profile %s and %d tunnel(s)", name, len(ts))})
	return res, nil
}

// ListRegions lists the regions enabled in the profile's account, for the regions picker (ec2:DescribeRegions, which
// discovery already needs, 4.3). Invalid or expired credentials give a CredentialsError, so the UI can offer to sign
// in; without the permission the UI falls back to the regions it knows.
func (m *Manager) ListRegions(ctx context.Context, profile string) ([]string, error) {
	p, ok := auth.Find(m.env.Profiles, profile)
	if !ok {
		return nil, &UsageError{msg.Errorf("profile.not_found", "profile", profile)}
	}
	if !p.Allowed {
		return nil, &UsageError{msg.Errorf("profile.unavailable", "profile", profile, "reason", p.Reason)}
	}
	home := p.Region
	if home == "" {
		home = "us-east-1" // only used to call DescribeRegions; any enabled region works
	}
	awsCfg, err := auth.LoadConfig(ctx, p.Name, home)
	if err != nil {
		return nil, &CredentialsError{Profile: profile, Err: err}
	}
	list, err := discovery.ListRegions(ctx, ec2.NewFromConfig(awsCfg))
	if err == nil {
		return list, nil
	}
	// Tell "not signed in" from "not allowed": only the first is fixed by signing in.
	if _, ierr := auth.CheckIdentity(ctx, p); ierr != nil {
		return nil, &CredentialsError{Profile: profile, Err: ierr}
	}
	return nil, &UsageError{msg.Wrap(err, "regions.list_failed", "profile", profile)}
}
