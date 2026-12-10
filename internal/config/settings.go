package config

import (
	"strconv"
	"strings"
	"time"
)

// Value is one editable setting as the settings window shows it: the effective value, and whether the config file
// sets it (otherwise it is inherited from the defaults or built in).
type Value struct {
	Value any  `json:"value"`
	Set   bool `json:"set"`
}

// SettingsView lists every editable setting (see editable) with its effective value.
type SettingsView struct {
	Defaults map[string]Value `json:"defaults"`
	Profiles []ProfileValues  `json:"profiles"`
}

// ProfileValues are the settings of one profile and its tunnels.
type ProfileValues struct {
	Profile string           `json:"profile"`
	Values  map[string]Value `json:"values"`
	Tunnels []TunnelValues   `json:"tunnels"`
}

// TunnelValues are the settings of one tunnel; the identity fields are shown, not edited.
type TunnelValues struct {
	ID         string           `json:"id"`
	Region     string           `json:"region"`
	Target     string           `json:"target"`
	RemotePort int              `json:"remotePort"`
	Values     map[string]Value `json:"values"`
}

// Settings builds the view of data, whose parsed form is cfg. Durations are formatted with FormatDuration.
func Settings(data []byte, cfg *Config) (*SettingsView, error) {
	flat, err := flatten(data)
	if err != nil {
		return nil, err
	}
	isSet := func(scope, id, key string) bool { _, ok := flat[flatKey(scope, id, key)]; return ok }
	raw := func(scope, id, key string) (string, bool) { v, ok := flat[flatKey(scope, id, key)]; return v, ok }

	d := cfg.Defaults
	def := func(key string, v any) Value { return Value{Value: v, Set: isSet(ScopeDefaults, "", key)} }
	// The rdp defaults are not part of Defaults (they only matter merged into a tunnel), so they come from the file.
	rdpUser, _ := raw(ScopeDefaults, "", "rdp.os_user")
	rdpGroups := []string{DefaultRDPGroup}
	if g, ok := raw(ScopeDefaults, "", "rdp.group"); ok {
		rdpGroups = listValue(g)
	}
	rdpScramble := true
	if s, ok := raw(ScopeDefaults, "", "rdp.scramble_on_disconnect"); ok {
		rdpScramble = s == "true"
	}
	v := &SettingsView{Defaults: map[string]Value{
		"port_base":                  def("port_base", d.PortBase),
		"idle_timeout":               def("idle_timeout", FormatDuration(d.IdleTimeout)),
		"startup_grace":              def("startup_grace", FormatDuration(d.StartupGrace)),
		"idle_session_window":        def("idle_session_window", FormatDuration(d.IdleSessionWindow)),
		"generate_ssh_config":        def("generate_ssh_config", d.GenerateSSHConfig),
		"notify_on_idle":             def("notify_on_idle", d.NotifyOnIdle),
		"ssh.public_key":             def("ssh.public_key", d.SSHPublicKey),
		"ssh.key_rotation":           def("ssh.key_rotation", FormatDuration(d.SSHKeyRotation)),
		"rdp.os_user":                def("rdp.os_user", rdpUser),
		"rdp.group":                  def("rdp.group", rdpGroups),
		"rdp.scramble_on_disconnect": def("rdp.scramble_on_disconnect", rdpScramble),
	}}
	for _, p := range cfg.Profiles {
		regions := p.Regions
		if regions == nil {
			regions = []string{}
		}
		pv := ProfileValues{Profile: p.Name, Values: map[string]Value{
			"regions": {Value: regions, Set: isSet(ScopeProfile, p.Name, "regions")},
		}}
		for i := range p.Tunnels {
			t := &p.Tunnels[i]
			id := t.ID().String()
			val := func(key string, v any) Value { return Value{Value: v, Set: isSet(ScopeTunnel, id, key)} }
			sshUser, sshKey := "", d.SSHPublicKey
			if t.SSH != nil {
				sshUser, sshKey = t.SSH.OSUser, t.SSH.PublicKey
			}
			user, groups, scramble := rdpUser, rdpGroups, rdpScramble
			if s, ok := raw(ScopeTunnel, id, "rdp.os_user"); ok {
				user = s
			}
			if s, ok := raw(ScopeTunnel, id, "rdp.group"); ok {
				groups = listValue(s)
			}
			if s, ok := raw(ScopeTunnel, id, "rdp.scramble_on_disconnect"); ok {
				scramble = s == "true"
			}
			pv.Tunnels = append(pv.Tunnels, TunnelValues{ID: id, Region: t.Region, Target: t.Target, RemotePort: t.RemotePort,
				Values: map[string]Value{
					"name":                       val("name", t.Name),
					"local_port":                 val("local_port", t.LocalPort),
					"idle_timeout":               val("idle_timeout", FormatDuration(t.IdleTimeout)),
					"ssh":                        val("ssh", t.SSH != nil),
					"ssh.os_user":                val("ssh.os_user", sshUser),
					"ssh.public_key":             val("ssh.public_key", sshKey),
					"rdp.provision_account":      val("rdp.provision_account", t.RDP != nil),
					"rdp.os_user":                val("rdp.os_user", user),
					"rdp.group":                  val("rdp.group", groups),
					"rdp.scramble_on_disconnect": val("rdp.scramble_on_disconnect", scramble),
				}})
		}
		v.Profiles = append(v.Profiles, pv)
	}
	return v, nil
}

func listValue(canon string) []string {
	s := strings.TrimSuffix(strings.TrimPrefix(canon, "["), "]")
	if s == canon || s == "" {
		if canon == "[]" {
			return []string{}
		}
		return []string{canon} // a single string is a one-item list
	}
	return strings.Split(s, "\x1f")
}

// FormatDuration writes a duration the way the config does: 0, whole days as 30d, otherwise the shortest Go form
// (5m, 1h30m, 90s).
func FormatDuration(d time.Duration) string {
	switch {
	case d == 0:
		return "0"
	case d%(24*time.Hour) == 0:
		return strconv.FormatInt(int64(d/(24*time.Hour)), 10) + "d"
	}
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// ParseDuration parses a duration as the config accepts it (see parseDuration), for checks before an edit.
func ParseDuration(s string) (time.Duration, error) { return parseDuration(s) }
