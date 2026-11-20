package config

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParse_DesignExample(t *testing.T) {
	data, err := os.ReadFile("testdata/design-4.1.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse(data, Options{})
	if err != nil {
		t.Fatalf("design doc 4.1 example should validate:\n%v", err)
	}
	d := cfg.Defaults
	if d.PortBase != 23000 || d.IdleTimeout != 30*time.Second || d.StartupGrace != 120*time.Second ||
		d.IdleSessionWindow != 60*time.Second || !d.GenerateSSHConfig || d.NotifyOnIdle || d.SSHKeyRotation != 0 {
		t.Fatalf("wrong defaults: %+v", d)
	}
	if len(cfg.Profiles) != 1 || cfg.Profiles[0].Name != "global" ||
		!reflect.DeepEqual(cfg.Profiles[0].Regions, []string{"ap-northeast-1", "us-west-2"}) {
		t.Fatalf("wrong profiles: %+v", cfg.Profiles)
	}

	ssh, ok := cfg.TunnelByName("docker-test")
	if !ok {
		t.Fatal("missing docker-test")
	}
	if ssh.Profile != "global" || ssh.Target != "i-0a1b2c3d4e5f67890" || ssh.RemotePort != 22 ||
		ssh.LocalPort != 23001 || ssh.IdleTimeout != 30*time.Second || ssh.RDP != nil ||
		ssh.SSH == nil || ssh.SSH.OSUser != "ubuntu" {
		t.Fatalf("wrong docker-test: %+v ssh=%+v", ssh, ssh.SSH)
	}

	win, _ := cfg.TunnelByName("win-jump")
	if win.IdleTimeout != 5*time.Minute {
		t.Fatalf("tunnel idle_timeout should override the default: %v", win.IdleTimeout)
	}
	want := &TunnelRDP{ProvisionAccount: true, Groups: []string{"Remote Desktop Users"}, ScrambleOnDisconnect: true}
	if !reflect.DeepEqual(win.RDP, want) {
		t.Fatalf("win-jump rdp should inherit defaults.rdp: %+v", win.RDP)
	}
	if win.SSH != nil {
		t.Fatal("win-jump should not have an ssh block")
	}
}

func TestParse_Empty(t *testing.T) {
	cfg, err := Parse([]byte(""), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Defaults.PortBase != DefaultPortBase || len(cfg.Profiles) != 0 {
		t.Fatalf("empty config should yield defaults: %+v", cfg)
	}
}

func TestParse_RDPMerge(t *testing.T) {
	cfg, err := Parse([]byte(`
defaults:
  rdp:
    os_user: ssmt-devuser
    group: [Remote Desktop Users, Administrators]
    scramble_on_disconnect: false
profiles:
  - profile: p
    tunnels:
      - {name: a, region: us-east-1, target: i-0123456789abcdef0, remote_port: 3389, local_port: 23001,
         rdp: {provision_account: true}}
      - {name: b, region: us-east-1, target: i-0123456789abcdef1, remote_port: 3389, local_port: 23002,
         rdp: {provision_account: true, os_user: ssmt-b, group: Administrators, scramble_on_disconnect: true}}
      - {name: c, region: us-east-1, target: i-0123456789abcdef2, remote_port: 3389, local_port: 23003,
         rdp: {os_user: ssmt-c}}
`), Options{})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := cfg.TunnelByName("a")
	if !reflect.DeepEqual(a.RDP, &TunnelRDP{true, "ssmt-devuser", []string{"Remote Desktop Users", "Administrators"}, false}) {
		t.Fatalf("a should fully inherit defaults.rdp: %+v", a.RDP)
	}
	b, _ := cfg.TunnelByName("b")
	if !reflect.DeepEqual(b.RDP, &TunnelRDP{true, "ssmt-b", []string{"Administrators"}, true}) {
		t.Fatalf("b tunnel settings should override defaults: %+v", b.RDP)
	}
	c, _ := cfg.TunnelByName("c")
	if c.RDP != nil {
		t.Fatal("without provision_account: true no credentials should be provisioned (rdp is nil)")
	}
}

func TestParse_SSHPublicKeyOverride(t *testing.T) {
	cfg, err := Parse([]byte(`
defaults:
  ssh: {public_key: ~/.ssh/team.pub, key_rotation: 30d}
profiles:
  - profile: p
    tunnels:
      - {name: a, region: us-east-1, target: i-0123456789abcdef0, remote_port: 22, local_port: 23001, ssh: {os_user: ubuntu}}
      - {name: b, region: us-east-1, target: i-0123456789abcdef1, remote_port: 22, local_port: 23002, ssh: {public_key: ~/.ssh/b.pub}}
      - {name: c, region: us-east-1, target: i-0123456789abcdef2, remote_port: 22, local_port: 23003, ssh: }
`), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Defaults.SSHKeyRotation != 30*24*time.Hour {
		t.Fatalf("wrong key_rotation for 30d: %v", cfg.Defaults.SSHKeyRotation)
	}
	a, _ := cfg.TunnelByName("a")
	b, _ := cfg.TunnelByName("b")
	c, _ := cfg.TunnelByName("c")
	if a.SSH.PublicKey != "~/.ssh/team.pub" || b.SSH.PublicKey != "~/.ssh/b.pub" {
		t.Fatalf("wrong public_key inheritance or override: a=%q b=%q", a.SSH.PublicKey, b.SSH.PublicKey)
	}
	if c.SSH == nil || c.SSH.OSUser != "" {
		t.Fatalf("an empty ssh block still means an SSH tunnel, with os_user left for the user to fill in: %+v", c.SSH)
	}
}

const base = `
profiles:
  - profile: p
    tunnels:
      - name: a
        region: us-east-1
        target: i-0123456789abcdef0
        remote_port: 22
        local_port: 23001
`

// Each case modifies base and expects an error containing the given text on the given line.
func TestParse_Invalid(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		line int
		want string
	}{
		{"name with space", strings.Replace(base, "name: a", "name: a b", 1), 5, "invalid name"},
		{"name starts with i-", strings.Replace(base, "name: a", "name: i-web", 1), 5, "must not start with i-"},
		{"name over 32 characters", strings.Replace(base, "name: a", "name: "+strings.Repeat("x", 33), 1), 5, "at most 32"},
		{"target not an instance ID", strings.Replace(base, "i-0123456789abcdef0", "web-1", 1), 7, "instance ID"},
		{"target uppercase", strings.Replace(base, "i-0123456789abcdef0", "i-0123456789ABCDEF0", 1), 7, "instance ID"},
		{"invalid region", strings.Replace(base, "us-east-1", "useast1", 1), 6, "region"},
		{"local_port 3389", strings.Replace(base, "23001", "3389", 1), 9, "3389"},
		{"local_port below 1024", strings.Replace(base, "23001", "22", 1), 9, "1024"},
		{"local_port not an integer", strings.Replace(base, "23001", `"23001"`, 1), 9, "integer"},
		{"missing field", strings.Replace(base, "        local_port: 23001\n", "", 1), 5, "missing local_port"},
		{"unknown key", base + "        localport: 1\n", 10, `unknown key "localport"`},
		{"duplicate key", base + "        local_port: 23002\n", 10, "duplicate"},
		{"invalid profile name", strings.Replace(base, "profile: p", "profile: a/b", 1), 3, "profile name"},
		{"invalid ssh.os_user", base + "        ssh: {os_user: Root}\n", 10, "ssh.os_user"},
		{"key_rotation in ssh", base + "        ssh: {key_rotation: 30d}\n", 10, "only meaningful in defaults.ssh"},
		{"rdp on a Linux tunnel", base + "        rdp: {provision_account: true}\n", 10, "Windows tunnels"},
		{"invalid idle_timeout", base + "        idle_timeout: soon\n", 10, "invalid duration"},
		{"negative idle_timeout", base + "        idle_timeout: -5s\n", 10, "negative"},
		{"provision_account in defaults", "defaults:\n  rdp:\n    provision_account: true\n" + base, 3, "enabled explicitly per tunnel"},
		{"port_base too small", "defaults:\n  port_base: 80\n" + base, 2, "port_base"},
		{"bool written as yes", "defaults:\n  notify_on_idle: yes\n" + base, 2, "true or false"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml), Options{})
			var es Errors
			if !errors.As(err, &es) {
				t.Fatalf("should return Errors, got: %v", err)
			}
			for _, e := range es {
				if e.Line == tc.line && strings.Contains(e.Msg, tc.want) {
					return
				}
			}
			t.Fatalf("want an error on line %d containing %q, got:\n%v", tc.line, tc.want, err)
		})
	}
}

func TestParse_SyntaxErrorHasLine(t *testing.T) {
	_, err := Parse([]byte("defaults:\n  port_base: 23000\n  idle_timeout: [30s\n"), Options{})
	var es Errors
	if !errors.As(err, &es) || es[0].Line == 0 || !strings.Contains(es[0].Msg, "YAML syntax error") {
		t.Fatalf("syntax errors should carry a line number too: %v", err)
	}
	if !IsConfigError(err) {
		t.Fatal("a syntax error should count as a config error")
	}
}

func TestParse_RDPValidation(t *testing.T) {
	win := strings.Replace(base, "remote_port: 22", "remote_port: 3389", 1)
	cases := []struct {
		name, rdp, want string
	}{
		{"os_user without ssmt- prefix", "{provision_account: true, os_user: administrator}", "ssmt-"},
		{"os_user ending in .", "{provision_account: true, os_user: ssmt-dev.}", "not ending in ."},
		{"os_user too long", "{provision_account: true, os_user: ssmt-0123456789abcdef}", "1-15"},
		{"invalid group", "{provision_account: true, group: [\"Admins;rm\"]}", "rdp.group"},
		{"empty group list", "{provision_account: true, group: []}", "empty list"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(win+"        rdp: "+tc.rdp+"\n"), Options{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want an error containing %q, got: %v", tc.want, err)
			}
		})
	}
}

func TestParse_CrossTunnelUniqueness(t *testing.T) {
	second := `      - name: %s
        region: us-east-1
        target: %s
        remote_port: 22
        local_port: %s
`
	cases := []struct {
		name, n, target, port, want string
	}{
		{"duplicate name", "a", "i-0123456789abcdef1", "23002", "name \"a\""},
		{"duplicate local_port", "b", "i-0123456789abcdef1", "23001", "local_port 23001 is already used by a"},
		{"duplicate tunnel ID", "b", "i-0123456789abcdef0", "23002", "same instance and port"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			y := base + sprintf(second, tc.n, tc.target, tc.port)
			_, err := Parse([]byte(y), Options{})
			var es Errors
			if !errors.As(err, &es) || es[0].Line != 10 || !strings.Contains(es[0].Msg, tc.want) {
				t.Fatalf("want an error on line 10 containing %q, got: %v", tc.want, err)
			}
		})
	}
}

func sprintf(format string, args ...string) string {
	for _, a := range args {
		format = strings.Replace(format, "%s", a, 1)
	}
	return format
}

func TestParse_MultipleErrorsSorted(t *testing.T) {
	y := strings.NewReplacer("name: a", "name: i-a", "23001", "3389").Replace(base)
	_, err := Parse([]byte(y), Options{})
	var es Errors
	if !errors.As(err, &es) || len(es) != 2 || es[0].Line != 5 || es[1].Line != 9 {
		t.Fatalf("all errors should be reported at once, sorted by line, got: %v", err)
	}
}

func TestParse_Options(t *testing.T) {
	_, err := Parse([]byte(base), Options{ProfileExists: func(string) bool { return false }})
	if err == nil || !strings.Contains(err.Error(), "~/.aws/config") {
		t.Fatalf("should fail when ProfileExists returns false: %v", err)
	}

	y := base + "        rdp: {provision_account: true}\n"
	cfg, err := Parse([]byte(y), Options{IsWindows: func(id TunnelID) bool { return id.Target == "i-0123456789abcdef0" }})
	if err != nil {
		t.Fatalf("an rdp block is allowed on a non-3389 port when the instance platform is Windows: %v", err)
	}
	if a, _ := cfg.TunnelByName("a"); a.RDP == nil {
		t.Fatal("rdp should take effect")
	}
}

func TestParseDuration(t *testing.T) {
	ok := map[string]time.Duration{
		"0": 0, "30s": 30 * time.Second, "5m": 5 * time.Minute, "2h": 2 * time.Hour,
		"30d": 30 * 24 * time.Hour, "1h30m": 90 * time.Minute, "0s": 0,
	}
	for in, want := range ok {
		got, err := parseDuration(in)
		if err != nil || got != want {
			t.Errorf("parseDuration(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "30", "-1s", "-1d", "1.5d", "d", "99999999999d"} {
		if _, err := parseDuration(in); err == nil {
			t.Errorf("parseDuration(%q) should fail", in)
		}
	}
}
