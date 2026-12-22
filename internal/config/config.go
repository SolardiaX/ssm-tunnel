// Package config loads, validates, writes and hot-reloads the config file (design doc 4.1, 4.3, 4.8).
//
// Key points:
//   - The config file is the only source of configuration; the app writes it only on an explicit user
//     action: confirming scan results (appending new instances), removing tunnels, or saving settings
//     (Edit, one key at a time).
//   - Writes use the yaml.v3 Node API to keep comments and field order; a temp file is written
//     first and then renamed.
//   - When the config is invalid, the last valid config stays in use and the error line is reported.
//   - Hot reload watches the config file's directory with fsnotify, debounced by 500ms (4.8).
//
// Load / Parse return a config with **defaults already resolved**: every value on a tunnel is the
// effective value, so callers never need to consult defaults again.
package config

import (
	"fmt"
	"time"
)

// Default values (4.1).
const (
	DefaultPortBase          = 23000
	DefaultIdleTimeout       = 30 * time.Second
	DefaultStartupGrace      = 120 * time.Second
	DefaultIdleSessionWindow = 60 * time.Second
	DefaultRDPGroup          = "Remote Desktop Users"
)

// Config is the whole configuration.
type Config struct {
	Defaults Defaults
	Profiles []Profile
}

// Defaults corresponds to the defaults block in the config.
type Defaults struct {
	PortBase          int
	IdleTimeout       time.Duration // 0 means the app never disconnects on its own (does not prevent the server-side idle timeout, see 4.7)
	StartupGrace      time.Duration
	IdleSessionWindow time.Duration
	GenerateSSHConfig bool
	NotifyOnIdle      bool
	SSHPublicKey      string        // empty means use the app-managed key
	SSHKeyRotation    time.Duration // 0 means no automatic rotation
}

// Profile corresponds to one entry in profiles.
type Profile struct {
	Name    string   // profile name in ~/.aws/config
	Regions []string // empty means use the profile's default region
	Tunnels []Tunnel
}

// Tunnel is the effective configuration of one tunnel.
type Tunnel struct {
	Profile     string
	Name        string // also the Host alias in the SSH config snippet
	Region      string
	Target      string // instance ID
	RemotePort  int
	LocalPort   int
	IdleTimeout time.Duration
	SSH         *TunnelSSH // nil means no public key is pushed
	RDP         *TunnelRDP // nil means the instance is never touched
	Line        int        // starting line of this tunnel in the config file, for messages
}

// TunnelSSH is the effective configuration of an SSH tunnel.
type TunnelSSH struct {
	OSUser    string // empty means the scan could not infer it; the user is prompted on connect (4.3)
	PublicKey string // empty means use the app-managed key
}

// TunnelRDP is the effective configuration for RDP credential provisioning (4.11).
type TunnelRDP struct {
	ProvisionAccount     bool
	OSUser               string // empty means derive it from the AWS caller identity
	Groups               []string
	ScrambleOnDisconnect bool
}

// TunnelID uniquely identifies a tunnel. Hot reload uses it to tell whether a tunnel was added, changed or removed (4.1).
type TunnelID struct {
	Profile    string
	Region     string
	Target     string
	RemotePort int
}

func (id TunnelID) String() string {
	return fmt.Sprintf("%s/%s/%s:%d", id.Profile, id.Region, id.Target, id.RemotePort)
}

// ID returns the tunnel's unique identifier.
func (t *Tunnel) ID() TunnelID {
	return TunnelID{Profile: t.Profile, Region: t.Region, Target: t.Target, RemotePort: t.RemotePort}
}

// Tunnels returns all tunnels in config file order.
func (c *Config) Tunnels() []*Tunnel {
	var out []*Tunnel
	for i := range c.Profiles {
		for j := range c.Profiles[i].Tunnels {
			out = append(out, &c.Profiles[i].Tunnels[j])
		}
	}
	return out
}

// TunnelByName looks up a tunnel by name.
func (c *Config) TunnelByName(name string) (*Tunnel, bool) {
	for _, t := range c.Tunnels() {
		if t.Name == name {
			return t, true
		}
	}
	return nil, false
}
