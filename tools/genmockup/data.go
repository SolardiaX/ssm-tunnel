package main

import "strings"

// ---------------------------------------------------------------------------- fictional sample data

const (
	keyFP         = "SHA256:Zm9vYmFyYmF6cXV4ZXhhbXBsZWtleQ"
	appVersion    = "0.3.0"
	appCommit     = "abc1234"
	pluginVersion = "1.2.896.0" // the session-manager-plugin source release compiled into ssmt
	macOS         = "26.1.0 · arm64"
)

// account is one AWS profile as the core reports it.
type account struct {
	profile, kind string
	allowed       bool
	loggedIn      bool
	expired       bool
	inConfig      bool
	accountID     string
	left          *int // seconds of credentials left; nil when unknown
	reason        *msg // why the profile can't be used
}

func secs(n int) *int { return &n }

var accounts = []*account{
	{profile: "dev", kind: "sso", allowed: true, loggedIn: true, accountID: "123456789012", left: secs(7*3600 + 120), inConfig: true},
	{profile: "prod", kind: "sso", allowed: true, loggedIn: true, accountID: "210987654321", left: secs(45*60 + 10), inConfig: true},
	{profile: "sandbox", kind: "sso", allowed: true, inConfig: true},
	{profile: "staging", kind: "process", allowed: true},
	{profile: "legacy", kind: "static", reason: newMsg("profile.reason.static_keys")},
}

// instance is the cached EC2 / SSM view of a tunnel's target.
type instance struct {
	state         string
	notRegistered bool // registered with SSM is known to be false
	ping          string
	oldAgent      bool
	gone          bool
}

func online() *instance { return &instance{state: "running", ping: "Online"} }

// tunnel is one configured tunnel with its runtime state.
type tunnel struct {
	id, name, state string
	port, active    int
	kind, user      string
	rport           int // remote port; only set for plain TCP tunnels (SSH is 22, RDP 3389)
	target          string
	rdpReady        bool
	noProvision     bool // RDP tunnel without rdpProvision
	instance        *instance
	lastError       *msg
}

// tun fills the defaults: disconnected SSH tunnel as ec2-user, and a
// made-up instance ID derived from the tunnel ID.
func tun(t tunnel) *tunnel {
	if t.state == "" {
		t.state = "disconnected"
	}
	if t.kind == "" {
		t.kind = "ssh"
	}
	if t.user == "" {
		t.user = "ec2-user"
	}
	if t.target == "" {
		last := t.id[len(t.id)-1:]
		t.target = "i-0123456789abcdef" + string("0123456789ab"[strings.Index("123456789aw", last)])
	}
	return &t
}

// remote is the port on the instance (TunnelStatus.remotePort).
func (t *tunnel) remote() int {
	switch t.kind {
	case "ssh":
		return 22
	case "rdp":
		return 3389
	}
	return t.rport
}

func (t *tunnel) running() bool {
	return t.state == "connected" || t.state == "connecting" || t.state == "retrying"
}

func (t *tunnel) gone() bool { return t.instance != nil && t.instance.gone }

func (t *tunnel) oldAgent() bool { return t.instance != nil && t.instance.oldAgent }

type group struct {
	profile, region string
	ids             []string
}

var (
	tunnels = []*tunnel{
		tun(tunnel{id: "t1", name: "web-1", state: "connected", port: 23001, active: 2, instance: online()}),
		tun(tunnel{id: "t2", name: "win-jump", state: "connected", port: 23002, active: 1, kind: "rdp", user: "ssmt-dev", rdpReady: true, instance: online()}),
		tun(tunnel{id: "t3", name: "db-1", state: "idle", port: 23003, instance: online()}),
		tun(tunnel{id: "t4", name: "bastion", state: "connecting", port: 23004}),
		tun(tunnel{id: "t5", name: "build-1", port: 23005, user: "ubuntu", instance: &instance{state: "running", ping: "Online", oldAgent: true}}),
		tun(tunnel{id: "t6", name: "batch-1", port: 23006, instance: &instance{state: "running", notRegistered: true}}),
		tun(tunnel{id: "t7", name: "legacy-1", port: 23007, instance: &instance{state: "running", ping: "ConnectionLost"}}),
		tun(tunnel{id: "t8", name: "api-1", state: "no_access", port: 23101}),
		tun(tunnel{id: "t9", name: "api-2", state: "error", port: 23102, lastError: newMsg("reason.port_in_use")}),
		tun(tunnel{id: "ta", name: "old-box", port: 23103, instance: &instance{gone: true}}),
		// A Windows tunnel without RDP provisioning (shown only in the submenu gallery, not in the menu).
		tun(tunnel{id: "tw", name: "win-ops", port: 23002, kind: "rdp", user: "Administrator", noProvision: true, instance: online()}),
		// A plain TCP tunnel to web-1's instance (an HTTP service on 8080; shown only in the submenu gallery).
		tun(tunnel{id: "th", name: "web-1-http", state: "connected", port: 23010, active: 1, kind: "tcp", rport: 8080,
			target: "i-0123456789abcdef0", instance: online()}),
	}
	groups = []group{
		{"dev", "ap-northeast-1", []string{"t1", "t2", "t3", "t4"}},
		{"dev", "us-west-2", []string{"t5", "t6", "t7"}},
		{"prod", "ap-northeast-1", []string{"t8", "t9", "ta"}},
	}
	regionOf  = map[string]string{"tw": "ap-northeast-1", "th": "ap-northeast-1"}
	profileOf = map[string]string{"tw": "dev", "th": "dev"}
	byID      = map[string]*tunnel{}
	byName    = map[string]*tunnel{}
)

func init() {
	for _, g := range groups {
		for _, id := range g.ids {
			regionOf[id] = g.region
			profileOf[id] = g.profile
		}
	}
	for _, t := range tunnels {
		byID[t.id] = t
		byName[t.name] = t
	}
}

func regionFor(id string) string {
	if r, ok := regionOf[id]; ok {
		return r
	}
	return "ap-northeast-1"
}

func profileFor(id string) string {
	if p, ok := profileOf[id]; ok {
		return p
	}
	return "dev"
}

var (
	warnings    = []*msg{newMsg("check.aws_files_mismatch", "cli", "~/.aws/work-config", "app", "~/.aws/config")}
	configError = newMsg("error", "error", "yaml: line 12: did not find expected key")
)

// systemText holds values the app formats with system formatters (RelativeDateTimeFormatter,
// DateFormatter) or gets from the system.
var systemText = map[string]map[string]string{
	"en": {"ago1": "1 min. ago", "ago2": "2 min. ago", "launched": "Nov 3, 2026 at 9:41 AM", "sys_lang": "en"},
	"zh": {"ago1": "1分钟前", "ago2": "2分钟前", "launched": "2026年11月3日 09:41", "sys_lang": "zh-Hans"},
}
