package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"ssm-tunnel/internal/atomicfile"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/msg"
	"ssm-tunnel/internal/tunnel"
)

// Adding a port mapping (4.3, "Port mappings"): another tunnel to an instance the config already has, for a port
// other than the one discovery set up (a web server on 8080, a database on 5432, SSH on 2222). It uses the same
// AWS-StartPortForwardingSession document as every tunnel, so it needs no new permissions.

// PortMapping is what the user asked for. Empty name and zero local port are chosen by the core.
type PortMapping struct {
	From       string // ID of an existing tunnel to the same instance
	RemotePort int
	LocalPort  int
	Name       string
	PushKey    bool   // write an ssh block: push the public key before each connection (SSH servers only)
	OSUser     string // the login user for PushKey; empty takes the one of From
}

// AddedTunnel is the tunnel AddPortMapping wrote.
type AddedTunnel struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	LocalPort int    `json:"localPort"`
}

// AddPortMapping appends a tunnel for From's instance and makes the new config current. It runs under the shared
// state lock (4.9) and writes like instance discovery does (appended text, nothing else changes).
func (m *Manager) AddPortMapping(p PortMapping) (*AddedTunnel, error) {
	if p.RemotePort < 1 || p.RemotePort > 65535 {
		return nil, &UsageError{msg.Errorf("tunnel.bad_remote_port")}
	}
	var out []byte
	var old, newCfg *config.Config
	var added config.NewTunnel
	var from *config.Tunnel
	err := WithStateLock(m.env.StateDir, func() error {
		data, err := readConfig(m.cfgPath)
		if err != nil {
			return err
		}
		if old, err = config.Parse(data, m.configOptions()); err != nil {
			return &UsageError{msg.Errorf("config.fix_first", "error", err.Error())}
		}
		for _, t := range old.Tunnels() {
			if t.ID().String() == p.From {
				from = t
			}
		}
		if from == nil {
			return &UsageError{msg.Errorf("tunnel.not_found", "id", p.From)}
		}
		names, ports := map[string]bool{}, map[int]bool{}
		for _, t := range old.Tunnels() {
			names[t.Name], ports[t.LocalPort] = true, true
			if t.Profile == from.Profile && t.Region == from.Region && t.Target == from.Target && t.RemotePort == p.RemotePort {
				return &UsageError{msg.Errorf("tunnel.mapping_exists", "name", t.Name, "port", p.RemotePort)}
			}
		}
		added = config.NewTunnel{Name: p.Name, Region: from.Region, Target: from.Target, RemotePort: p.RemotePort, LocalPort: p.LocalPort}
		if added.Name == "" {
			added.Name = mappingName(from.Name, p.RemotePort, names)
		}
		switch {
		case added.LocalPort == 0:
			if added.LocalPort = freePort(old.Defaults.PortBase, ports); added.LocalPort == 0 {
				return &UsageError{msg.Errorf("tunnel.no_free_port", "base", old.Defaults.PortBase)}
			}
		case !ports[added.LocalPort] && !tunnel.PortFree(added.LocalPort):
			return &UsageError{msg.Errorf("tunnel.port_taken", "port", added.LocalPort)}
		}
		if p.PushKey {
			added.SSH, added.OSUser = true, p.OSUser
			if added.OSUser == "" && from.SSH != nil {
				added.OSUser = from.SSH.OSUser
			}
		}
		next, err := config.AppendTunnels(data, from.Profile, []config.NewTunnel{added})
		if err != nil {
			return &InvalidChangeError{err}
		}
		if newCfg, err = config.Parse(next, m.configOptions()); err != nil {
			return &InvalidChangeError{err}
		}
		if err := os.MkdirAll(filepath.Dir(m.cfgPath), 0o700); err != nil {
			return err
		}
		out = next
		return atomicfile.WritePreserving(m.cfgPath, out, 0o600)
	})
	if err != nil {
		return nil, err
	}
	m.watcher.NoteWritten(out, newCfg) // our own write (4.8)
	m.applyConfig(newCfg, config.Compare(old, newCfg), true)
	id := config.TunnelID{Profile: from.Profile, Region: added.Region, Target: added.Target, RemotePort: added.RemotePort}
	m.hooks.emit(Event{Tunnel: added.Name, Text: fmt.Sprintf("Added port mapping %s for port %d", added.Name, added.RemotePort)})
	return &AddedTunnel{ID: id.String(), Name: added.Name, LocalPort: added.LocalPort}, nil
}

// mappingName is "<name of the tunnel it was added from>-<port>", made unique and kept within 32 characters.
func mappingName(from string, port int, taken map[string]bool) string {
	suffix := "-" + strconv.Itoa(port)
	base := from
	if len(base)+len(suffix) > 32 {
		base = strings.TrimRight(base[:32-len(suffix)], "-.")
	}
	name := base + suffix
	for k := 2; taken[name]; k++ {
		extra := "-" + strconv.Itoa(k)
		b := base
		if len(b)+len(suffix)+len(extra) > 32 {
			b = strings.TrimRight(b[:32-len(suffix)-len(extra)], "-.")
		}
		name = b + suffix + extra
	}
	return name
}

// freePort is the first port from base that no tunnel uses and that is free now (never 3389, see 7.1); 0 if none.
func freePort(base int, used map[int]bool) int {
	for p := base; p <= 65535; p++ {
		if p != 3389 && !used[p] && tunnel.PortFree(p) {
			return p
		}
	}
	return 0
}
