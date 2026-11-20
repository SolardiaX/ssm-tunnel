package config

import (
	"fmt"
	"reflect"
)

// Change is how one tunnel differs between the old and new config (matched by unique ID).
type Change struct {
	Old, New *Tunnel
	// Reconnect is true when connection parameters (local_port, ssh) changed; a connected tunnel
	// must be disconnected first and is not automatically reconnected with the new config.
	Reconnect bool
	// Renamed is true when the user should be warned that the SSH alias changes too, so targets saved in tools and scripts stop working.
	Renamed bool
	// RDPChanged means the rdp block changed. Connected tunnels are not re-provisioned; it takes
	// effect on the next connect. A changed os_user or group needs reconfirmation (see state.RDPNeedsConfirm).
	RDPChanged bool
}

// Diff is the difference between two configs (4.8).
type Diff struct {
	Added   []*Tunnel
	Removed []*Tunnel
	Changed []Change
	// SSHConfigAffected is true when ssh_config must be regenerated (4.10.2).
	SSHConfigAffected bool
}

// Empty reports whether the two configs have no tunnel-level differences.
func (d Diff) Empty() bool {
	return len(d.Added) == 0 && len(d.Removed) == 0 && len(d.Changed) == 0
}

// Summary is the sentence shown in the notification.
func (d Diff) Summary() string {
	return fmt.Sprintf("%d added / %d changed / %d removed", len(d.Added), len(d.Changed), len(d.Removed))
}

// Compare compares the old and new config by tunnel ID. Changes to defaults show up in each tunnel's effective values.
func Compare(old, new *Config) Diff {
	var d Diff
	oldByID := map[TunnelID]*Tunnel{}
	for _, t := range old.Tunnels() {
		oldByID[t.ID()] = t
	}
	seen := map[TunnelID]bool{}
	for _, n := range new.Tunnels() {
		id := n.ID()
		seen[id] = true
		o, ok := oldByID[id]
		if !ok {
			d.Added = append(d.Added, n)
			if n.SSH != nil {
				d.SSHConfigAffected = true
			}
			continue
		}
		c := Change{Old: o, New: n}
		c.Reconnect = o.LocalPort != n.LocalPort || !reflect.DeepEqual(o.SSH, n.SSH)
		c.Renamed = o.Name != n.Name
		c.RDPChanged = !reflect.DeepEqual(o.RDP, n.RDP)
		if c.Reconnect || c.Renamed || c.RDPChanged || o.IdleTimeout != n.IdleTimeout {
			d.Changed = append(d.Changed, c)
			if (o.SSH != nil || n.SSH != nil) && (c.Reconnect || c.Renamed) {
				d.SSHConfigAffected = true
			}
		}
	}
	for _, o := range old.Tunnels() {
		if !seen[o.ID()] {
			d.Removed = append(d.Removed, o)
			if o.SSH != nil {
				d.SSHConfigAffected = true
			}
		}
	}
	return d
}
