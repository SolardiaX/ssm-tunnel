package config

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Error is a config error with a line number.
type Error struct {
	Line int
	Msg  string
}

func (e Error) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("line %d: %s", e.Line, e.Msg)
	}
	return e.Msg
}

// Errors are all config errors found in one load, sorted by line.
type Errors []Error

func (es Errors) Error() string {
	msgs := make([]string, len(es))
	for i, e := range es {
		msgs[i] = e.Error()
	}
	return strings.Join(msgs, "\n")
}

// Options supplies external information the config file itself cannot see. A nil field skips the corresponding check.
type Options struct {
	// ProfileExists reports whether the profile exists in ~/.aws/config and is of an allowed type (4.2).
	ProfileExists func(name string) bool
	// IsWindows reports whether the tunnel points at a Windows instance (PlatformName from discovery).
	// When nil, only tunnels with remote_port 3389 count as Windows.
	IsWindows func(id TunnelID) bool
}

var (
	reProfile = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	reTarget  = regexp.MustCompile(`^i-[0-9a-f]{8,17}$`)
	reRegion  = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-\d$`)
	reName    = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)
	reSSHUser = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	reRDPUser = regexp.MustCompile(`^ssmt-[a-z0-9._-]{1,15}$`)
	reGroup   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9 _-]{0,63}$`)
)

// Load reads and validates the config file.
func Load(path string, opts Options) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(data, opts)
}

// Parse parses and validates config content. On any error it returns Errors; the caller should keep using the last valid config.
func Parse(data []byte, opts Options) (*Config, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, syntaxError(err)
	}
	p := &parser{opts: opts}
	cfg := p.root(&doc)
	p.crossCheck(cfg)
	if len(p.errs) > 0 {
		sort.SliceStable(p.errs, func(i, j int) bool { return p.errs[i].Line < p.errs[j].Line })
		return nil, p.errs
	}
	return cfg, nil
}

type parser struct {
	opts Options
	errs Errors
}

func (p *parser) errorf(n *yaml.Node, format string, args ...any) {
	line := 0
	if n != nil {
		line = n.Line
	}
	p.errs = append(p.errs, Error{Line: line, Msg: fmt.Sprintf(format, args...)})
}

func deref(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

func isNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Tag == "!!null"
}

// fields holds the key/values of a mapping node, remembering each key's line.
type fields struct {
	vals map[string]*yaml.Node
	keys map[string]*yaml.Node
}

func (f fields) get(k string) *yaml.Node { return f.vals[k] }

// mapping checks that n is a mapping and reports unknown and duplicate keys. null counts as an empty mapping.
// Keys in rejected get a specific error message instead of a generic "unknown key".
func (p *parser) mapping(n *yaml.Node, where string, allowed []string, rejected map[string]string) fields {
	f := fields{vals: map[string]*yaml.Node{}, keys: map[string]*yaml.Node{}}
	n = deref(n)
	if n == nil || isNull(n) {
		return f
	}
	if n.Kind != yaml.MappingNode {
		p.errorf(n, "%s should be a mapping (key: value)", where)
		return f
	}
	ok := map[string]bool{}
	for _, k := range allowed {
		ok[k] = true
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		key := k.Value
		if msg, bad := rejected[key]; bad {
			p.errorf(k, "%s must not contain %s: %s", where, key, msg)
			continue
		}
		if !ok[key] {
			p.errorf(k, "%s has unknown key %q", where, key)
			continue
		}
		if prev, dup := f.keys[key]; dup {
			p.errorf(k, "%s has duplicate %s (first on line %d)", where, key, prev.Line)
			continue
		}
		f.keys[key] = k
		f.vals[key] = deref(v)
	}
	return f
}

func (p *parser) scalar(n *yaml.Node, key string) (string, bool) {
	if n.Kind != yaml.ScalarNode || isNull(n) {
		p.errorf(n, "%s should be a value", key)
		return "", false
	}
	return n.Value, true
}

func (p *parser) str(n *yaml.Node, key string) (string, bool) {
	return p.scalar(n, key)
}

func (p *parser) int(n *yaml.Node, key string) (int, bool) {
	s, ok := p.scalar(n, key)
	if !ok {
		return 0, false
	}
	v, err := strconv.Atoi(s)
	if err != nil || n.Tag != "!!int" {
		p.errorf(n, "%s should be an integer, got %q", key, s)
		return 0, false
	}
	return v, true
}

func (p *parser) bool(n *yaml.Node, key string) (bool, bool) {
	s, ok := p.scalar(n, key)
	if !ok {
		return false, false
	}
	if n.Tag != "!!bool" {
		p.errorf(n, "%s should be true or false, got %q", key, s)
		return false, false
	}
	v, _ := strconv.ParseBool(strings.ToLower(s))
	return v, true
}

func (p *parser) strList(n *yaml.Node, key string) ([]string, bool) {
	switch n.Kind {
	case yaml.ScalarNode:
		s, ok := p.str(n, key)
		if !ok {
			return nil, false
		}
		return []string{s}, true
	case yaml.SequenceNode:
		out := make([]string, 0, len(n.Content))
		good := true
		for _, item := range n.Content {
			s, ok := p.str(deref(item), key)
			good = good && ok
			out = append(out, s)
		}
		return out, good
	}
	p.errorf(n, "%s should be a value or a list", key)
	return nil, false
}

func (p *parser) duration(n *yaml.Node, key string) (time.Duration, bool) {
	s, ok := p.scalar(n, key)
	if !ok {
		return 0, false
	}
	d, err := parseDuration(s)
	if err != nil {
		p.errorf(n, "%s: %v", key, err)
		return 0, false
	}
	return d, true
}

// rawRDP holds the fields present in defaults.rdp or a tunnel rdp block; a nil pointer means not set.
type rawRDP struct {
	provision *bool
	osUser    *string
	groups    []string
	scramble  *bool
}

func (p *parser) rdpBlock(n *yaml.Node, where string, isDefaults bool) rawRDP {
	allowed := []string{"os_user", "group", "scramble_on_disconnect"}
	var rejected map[string]string
	if isDefaults {
		rejected = map[string]string{"provision_account": "this must be enabled explicitly per tunnel, so it is only allowed in a tunnel rdp block"}
	} else {
		allowed = append(allowed, "provision_account")
	}
	f := p.mapping(n, where, allowed, rejected)
	var r rawRDP
	if v := f.get("provision_account"); v != nil {
		if b, ok := p.bool(v, "provision_account"); ok {
			r.provision = &b
		}
	}
	if v := f.get("os_user"); v != nil {
		if s, ok := p.str(v, "rdp.os_user"); ok {
			if !reRDPUser.MatchString(s) || strings.HasSuffix(s, ".") {
				p.errorf(v, "invalid rdp.os_user %q: must be ssmt- followed by 1-15 [a-z0-9._-] characters, not ending in .", s)
			} else {
				r.osUser = &s
			}
		}
	}
	if v := f.get("group"); v != nil {
		if gs, ok := p.strList(v, "rdp.group"); ok {
			if len(gs) == 0 {
				p.errorf(v, "rdp.group must not be an empty list")
			}
			for _, g := range gs {
				if !reGroup.MatchString(g) {
					p.errorf(v, "invalid rdp.group entry %q: only [A-Za-z0-9 _-] starting with a letter, at most 64 characters", g)
				}
			}
			r.groups = gs
		}
	}
	if v := f.get("scramble_on_disconnect"); v != nil {
		if b, ok := p.bool(v, "scramble_on_disconnect"); ok {
			r.scramble = &b
		}
	}
	return r
}

type defaultsRaw struct {
	Defaults
	rdp rawRDP
}

func (p *parser) defaults(n *yaml.Node) defaultsRaw {
	d := defaultsRaw{Defaults: Defaults{
		PortBase:          DefaultPortBase,
		IdleTimeout:       DefaultIdleTimeout,
		StartupGrace:      DefaultStartupGrace,
		IdleSessionWindow: DefaultIdleSessionWindow,
		GenerateSSHConfig: true,
	}}
	if n == nil {
		return d
	}
	f := p.mapping(n, "defaults", []string{
		"port_base", "idle_timeout", "startup_grace", "idle_session_window",
		"generate_ssh_config", "notify_on_idle", "ssh", "rdp",
	}, nil)
	if v := f.get("port_base"); v != nil {
		if i, ok := p.int(v, "port_base"); ok {
			if i < 1024 || i > 65535 {
				p.errorf(v, "port_base must be between 1024 and 65535, got %d", i)
			} else {
				d.PortBase = i
			}
		}
	}
	for key, dst := range map[string]*time.Duration{
		"idle_timeout":        &d.IdleTimeout,
		"startup_grace":       &d.StartupGrace,
		"idle_session_window": &d.IdleSessionWindow,
	} {
		if v := f.get(key); v != nil {
			if x, ok := p.duration(v, key); ok {
				*dst = x
			}
		}
	}
	if v := f.get("generate_ssh_config"); v != nil {
		if b, ok := p.bool(v, "generate_ssh_config"); ok {
			d.GenerateSSHConfig = b
		}
	}
	if v := f.get("notify_on_idle"); v != nil {
		if b, ok := p.bool(v, "notify_on_idle"); ok {
			d.NotifyOnIdle = b
		}
	}
	if v := f.get("ssh"); v != nil {
		sf := p.mapping(v, "defaults.ssh", []string{"public_key", "key_rotation"}, nil)
		if pk := sf.get("public_key"); pk != nil {
			if s, ok := p.str(pk, "public_key"); ok {
				d.SSHPublicKey = s
			}
		}
		if kr := sf.get("key_rotation"); kr != nil {
			if x, ok := p.duration(kr, "key_rotation"); ok {
				d.SSHKeyRotation = x
			}
		}
	}
	if v := f.get("rdp"); v != nil {
		d.rdp = p.rdpBlock(v, "defaults.rdp", true)
	}
	return d
}

func (p *parser) root(doc *yaml.Node) *Config {
	cfg := &Config{}
	var top *yaml.Node
	if len(doc.Content) > 0 {
		top = doc.Content[0]
	}
	f := p.mapping(top, "config file top level", []string{"defaults", "profiles"}, nil)
	d := p.defaults(f.get("defaults"))
	cfg.Defaults = d.Defaults

	pn := f.get("profiles")
	if pn == nil || isNull(pn) {
		return cfg
	}
	if pn.Kind != yaml.SequenceNode {
		p.errorf(pn, "profiles should be a list")
		return cfg
	}
	for _, item := range pn.Content {
		cfg.Profiles = append(cfg.Profiles, p.profile(deref(item), d))
	}
	return cfg
}

func (p *parser) profile(n *yaml.Node, d defaultsRaw) Profile {
	f := p.mapping(n, "profile", []string{"profile", "regions", "tunnels"}, nil)
	var pr Profile
	if v := f.get("profile"); v == nil {
		p.errorf(n, "missing profile name")
	} else if s, ok := p.str(v, "profile"); ok {
		switch {
		case !reProfile.MatchString(s):
			p.errorf(v, "invalid profile name %q: only [A-Za-z0-9._-] allowed", s)
		case p.opts.ProfileExists != nil && !p.opts.ProfileExists(s):
			p.errorf(v, "profile %q does not exist in ~/.aws/config or its type is not allowed", s)
		}
		pr.Name = s
	}
	if v := f.get("regions"); v != nil && !isNull(v) {
		if rs, ok := p.strList(v, "regions"); ok {
			for _, r := range rs {
				if !reRegion.MatchString(r) {
					p.errorf(v, "invalid region %q", r)
				}
			}
			pr.Regions = rs
		}
	}
	if v := f.get("tunnels"); v != nil && !isNull(v) {
		if v.Kind != yaml.SequenceNode {
			p.errorf(v, "tunnels should be a list")
		} else {
			for _, item := range v.Content {
				pr.Tunnels = append(pr.Tunnels, p.tunnel(deref(item), pr.Name, d))
			}
		}
	}
	return pr
}

func (p *parser) tunnel(n *yaml.Node, profile string, d defaultsRaw) Tunnel {
	t := Tunnel{Profile: profile, IdleTimeout: d.IdleTimeout, Line: n.Line}
	f := p.mapping(n, "tunnel", []string{
		"name", "region", "target", "remote_port", "local_port", "idle_timeout", "ssh", "rdp",
	}, nil)
	for _, req := range []string{"name", "region", "target", "remote_port", "local_port"} {
		if f.get(req) == nil {
			p.errorf(n, "tunnel is missing %s", req)
		}
	}
	if v := f.get("name"); v != nil {
		if s, ok := p.str(v, "name"); ok {
			switch {
			case !reName.MatchString(s):
				p.errorf(v, "invalid name %q: only [A-Za-z0-9._-], no spaces, at most 32 characters", s)
			case strings.HasPrefix(s, "i-"):
				p.errorf(v, "name %q must not start with i- to avoid confusion with instance IDs", s)
			}
			t.Name = s
		}
	}
	if v := f.get("region"); v != nil {
		if s, ok := p.str(v, "region"); ok {
			if !reRegion.MatchString(s) {
				p.errorf(v, "invalid region %q", s)
			}
			t.Region = s
		}
	}
	if v := f.get("target"); v != nil {
		if s, ok := p.str(v, "target"); ok {
			if !reTarget.MatchString(s) {
				p.errorf(v, "invalid target %q: must be an instance ID (i- followed by 8-17 lowercase hex digits)", s)
			}
			t.Target = s
		}
	}
	if v := f.get("remote_port"); v != nil {
		if i, ok := p.int(v, "remote_port"); ok {
			if i < 1 || i > 65535 {
				p.errorf(v, "remote_port must be between 1 and 65535, got %d", i)
			}
			t.RemotePort = i
		}
	}
	if v := f.get("local_port"); v != nil {
		if i, ok := p.int(v, "local_port"); ok {
			switch {
			case i == 3389:
				p.errorf(v, "local_port must not be 3389: mstsc refuses to connect to local port 3389")
			case i < 1024 || i > 65535:
				p.errorf(v, "local_port must be between 1024 and 65535, got %d", i)
			}
			t.LocalPort = i
		}
	}
	if v := f.get("idle_timeout"); v != nil {
		if x, ok := p.duration(v, "idle_timeout"); ok {
			t.IdleTimeout = x
		}
	}
	if v := f.get("ssh"); v != nil {
		sf := p.mapping(v, "tunnel.ssh", []string{"os_user", "public_key"},
			map[string]string{"key_rotation": "only meaningful in defaults.ssh"})
		s := &TunnelSSH{PublicKey: d.SSHPublicKey}
		if u := sf.get("os_user"); u != nil {
			if name, ok := p.str(u, "ssh.os_user"); ok {
				if !reSSHUser.MatchString(name) {
					p.errorf(u, "invalid ssh.os_user %q", name)
				}
				s.OSUser = name
			}
		}
		if pk := sf.get("public_key"); pk != nil {
			if path, ok := p.str(pk, "ssh.public_key"); ok {
				s.PublicKey = path
			}
		}
		t.SSH = s
	}
	if v := f.get("rdp"); v != nil {
		r := p.rdpBlock(v, "tunnel.rdp", false)
		isWin := t.RemotePort == 3389
		if p.opts.IsWindows != nil {
			isWin = isWin || p.opts.IsWindows(t.ID())
		}
		if !isWin {
			p.errorf(v, "rdp block is only allowed on Windows tunnels (remote_port 3389, or a Windows instance platform)")
		}
		if r.provision != nil && *r.provision {
			t.RDP = mergeRDP(d.rdp, r)
		}
	}
	return t
}

func mergeRDP(def, t rawRDP) *TunnelRDP {
	out := &TunnelRDP{ProvisionAccount: true, Groups: []string{DefaultRDPGroup}, ScrambleOnDisconnect: true}
	for _, r := range []rawRDP{def, t} {
		if r.osUser != nil {
			out.OSUser = *r.osUser
		}
		if r.groups != nil {
			out.Groups = r.groups
		}
		if r.scramble != nil {
			out.ScrambleOnDisconnect = *r.scramble
		}
	}
	return out
}

// crossCheck checks cross-tunnel constraints: name, local_port and tunnel ID must all be unique.
func (p *parser) crossCheck(cfg *Config) {
	names := map[string]*Tunnel{}
	ports := map[int]*Tunnel{}
	ids := map[TunnelID]*Tunnel{}
	for _, t := range cfg.Tunnels() {
		if t.Name != "" {
			if prev, dup := names[t.Name]; dup {
				p.errs = append(p.errs, Error{Line: t.Line, Msg: fmt.Sprintf("name %q duplicates the tunnel on line %d; name becomes the SSH alias and must be unique", t.Name, prev.Line)})
			} else {
				names[t.Name] = t
			}
		}
		if t.LocalPort != 0 {
			if prev, dup := ports[t.LocalPort]; dup {
				p.errs = append(p.errs, Error{Line: t.Line, Msg: fmt.Sprintf("local_port %d is already used by %s", t.LocalPort, prev.Name)})
			} else {
				ports[t.LocalPort] = t
			}
		}
		if t.Target != "" && t.Region != "" && t.RemotePort != 0 {
			if prev, dup := ids[t.ID()]; dup {
				p.errs = append(p.errs, Error{Line: t.Line, Msg: fmt.Sprintf("points to the same instance and port as %s (%s)", prev.Name, t.ID())})
			} else {
				ids[t.ID()] = t
			}
		}
	}
}

var reYAMLLine = regexp.MustCompile(`^yaml: line (\d+): (.*)$`)

// syntaxError converts a yaml.v3 syntax error into Errors with a line number.
func syntaxError(err error) Errors {
	msg := err.Error()
	if m := reYAMLLine.FindStringSubmatch(msg); m != nil {
		line, _ := strconv.Atoi(m[1])
		return Errors{{Line: line, Msg: "YAML syntax error: " + m[2]}}
	}
	return Errors{{Msg: "YAML syntax error: " + strings.TrimPrefix(msg, "yaml: ")}}
}

// IsConfigError reports whether err is a config content error (as opposed to a file read failure).
func IsConfigError(err error) bool {
	var es Errors
	return errors.As(err, &es)
}
