package config

import (
	"os"
	"strings"
	"testing"
	"time"
)

const (
	dockerTest = "global/ap-northeast-1/i-0a1b2c3d4e5f67890:22"
	winJump    = "global/ap-northeast-1/i-05c3e9a7b1d2f4e68:3389"
)

func designConfig(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("testdata/design-4.1.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func mustEdit(t *testing.T, data string, cs ...SettingChange) string {
	t.Helper()
	out, err := Edit([]byte(data), cs)
	if err != nil {
		t.Fatalf("edit %v: %v", cs, err)
	}
	if _, err := Parse(out, Options{}); err != nil {
		t.Fatalf("edited config does not parse: %v\n%s", err, out)
	}
	return string(out)
}

// replaceOnce replaces old by new exactly once in s, failing the test if old is not there exactly once.
func replaceOnce(t *testing.T, s, old, new string) string {
	t.Helper()
	if n := strings.Count(s, old); n != 1 {
		t.Fatalf("%q occurs %d times in the fixture", old, n)
	}
	return strings.Replace(s, old, new, 1)
}

func TestEdit_DesignExample(t *testing.T) {
	src := designConfig(t)
	cases := []struct {
		name    string
		changes []SettingChange
		want    func(string) string
	}{
		{"change a default, keeping its comment",
			[]SettingChange{{Scope: ScopeDefaults, Key: "idle_timeout", Value: "45m"}},
			func(s string) string {
				return replaceOnce(t, s, "  idle_timeout: 30s         # disconnect", "  idle_timeout: 45m         # disconnect")
			}},
		{"change an int and a bool",
			[]SettingChange{
				{Scope: ScopeDefaults, Key: "port_base", Value: 24000},
				{Scope: ScopeDefaults, Key: "notify_on_idle", Value: true},
			},
			func(s string) string {
				s = replaceOnce(t, s, "port_base: 23000 ", "port_base: 24000 ")
				return replaceOnce(t, s, "notify_on_idle: false ", "notify_on_idle: true ")
			}},
		{"duration 0 is quoted as a string",
			[]SettingChange{{Scope: ScopeDefaults, Key: "idle_timeout", Value: "0"}},
			func(s string) string {
				return replaceOnce(t, s, "  idle_timeout: 30s         #", `  idle_timeout: "0"         #`)
			}},
		{"removing the last key of defaults.ssh removes the block with its comments",
			[]SettingChange{{Scope: ScopeDefaults, Key: "ssh.key_rotation", Value: nil}},
			func(s string) string {
				start := strings.Index(s, "  ssh:\n")
				end := strings.Index(s, "  rdp:")
				return s[:start] + s[end:]
			}},
		{"a new nested default goes at the end of its block",
			[]SettingChange{{Scope: ScopeDefaults, Key: "ssh.public_key", Value: "~/.ssh/my_key.pub"}},
			func(s string) string {
				return replaceOnce(t, s, "0 means no automatic rotation (default)\n",
					"0 means no automatic rotation (default)\n    public_key: ~/.ssh/my_key.pub\n")
			}},
		{"a list default",
			[]SettingChange{{Scope: ScopeDefaults, Key: "rdp.group", Value: []string{"Remote Desktop Users", "Administrators"}}},
			func(s string) string {
				return replaceOnce(t, s, "    group: Remote Desktop Users    #", "    group: [Remote Desktop Users, Administrators]    #")
			}},
		{"tunnel ssh user",
			[]SettingChange{{Scope: ScopeTunnel, ID: dockerTest, Key: "ssh.os_user", Value: "ec2-user"}},
			func(s string) string { return replaceOnce(t, s, "os_user: ubuntu\n", "os_user: ec2-user\n") }},
		{"removing the tunnel's ssh user keeps ssh: {}",
			[]SettingChange{{Scope: ScopeTunnel, ID: dockerTest, Key: "ssh.os_user", Value: nil}},
			func(s string) string {
				s = replaceOnce(t, s, "          os_user: ubuntu\n", "")
				return replaceOnce(t, s, "        ssh:                # SSH tunnels only", "        ssh: {}                # SSH tunnels only")
			}},
		{"rename and move a tunnel",
			[]SettingChange{
				{Scope: ScopeTunnel, ID: dockerTest, Key: "name", Value: "docker-dev"},
				{Scope: ScopeTunnel, ID: dockerTest, Key: "local_port", Value: 23101},
			},
			func(s string) string {
				s = replaceOnce(t, s, "- name: docker-test   #", "- name: docker-dev   #")
				return replaceOnce(t, s, "local_port: 23001\n", "local_port: 23101\n")
			}},
		{"remove a tunnel override",
			[]SettingChange{{Scope: ScopeTunnel, ID: winJump, Key: "idle_timeout", Value: nil}},
			func(s string) string {
				return replaceOnce(t, s, "        idle_timeout: 5m    # can be set per tunnel\n", "")
			}},
		{"add a tunnel override",
			[]SettingChange{{Scope: ScopeTunnel, ID: dockerTest, Key: "idle_timeout", Value: "2h"}},
			func(s string) string {
				return replaceOnce(t, s, "          # public_key: ...  per-tunnel override of defaults.ssh.public_key\n",
					"          # public_key: ...  per-tunnel override of defaults.ssh.public_key\n        idle_timeout: 2h\n")
			}},
		{"a tunnel rdp setting",
			[]SettingChange{{Scope: ScopeTunnel, ID: winJump, Key: "rdp.scramble_on_disconnect", Value: false}},
			func(s string) string {
				return replaceOnce(t, s, "(see 4.11)\n          # os_user: ssmt-win-jump",
					"(see 4.11)\n          scramble_on_disconnect: false\n          # os_user: ssmt-win-jump")
			}},
		{"profile regions",
			[]SettingChange{{Scope: ScopeProfile, ID: "global", Key: "regions", Value: []string{"us-east-1"}}},
			func(s string) string {
				return replaceOnce(t, s, "regions: [ap-northeast-1, us-west-2]      #", "regions: [us-east-1]      #")
			}},
		{"removing something not set changes nothing",
			[]SettingChange{{Scope: ScopeTunnel, ID: dockerTest, Key: "rdp.os_user", Value: nil}},
			func(s string) string { return s }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got, want := mustEdit(t, src, c.changes...), c.want(src); got != want {
				t.Fatalf("got:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func TestEdit_EffectiveValues(t *testing.T) {
	out := mustEdit(t, designConfig(t),
		SettingChange{Scope: ScopeDefaults, Key: "idle_timeout", Value: "10m"},
		SettingChange{Scope: ScopeTunnel, ID: winJump, Key: "idle_timeout", Value: nil},
		SettingChange{Scope: ScopeTunnel, ID: winJump, Key: "rdp.os_user", Value: "ssmt-jump"},
	)
	cfg, err := Parse([]byte(out), Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tn := range cfg.Tunnels() {
		if tn.IdleTimeout != 10*time.Minute {
			t.Errorf("%s idle timeout %v, want the new default", tn.Name, tn.IdleTimeout)
		}
	}
	w, _ := cfg.TunnelByName("win-jump")
	if w.RDP == nil || w.RDP.OSUser != "ssmt-jump" {
		t.Fatalf("rdp %+v", w.RDP)
	}
}

func TestEdit_FlowStyle(t *testing.T) {
	src := "profiles:\n  - profile: dev\n    tunnels:\n" +
		"      - {name: web-1, region: us-east-1, target: i-0123456789abcdef0, remote_port: 22, local_port: 23001, ssh: {os_user: ubuntu}}  # keep\n"
	id := "dev/us-east-1/i-0123456789abcdef0:22"
	got := mustEdit(t, src, SettingChange{Scope: ScopeTunnel, ID: id, Key: "ssh.os_user", Value: nil})
	want := strings.Replace(src, "ssh: {os_user: ubuntu}", "ssh: {}", 1)
	if got != want {
		t.Fatalf("got:\n%s", got)
	}
	got = mustEdit(t, got, SettingChange{Scope: ScopeTunnel, ID: id, Key: "idle_timeout", Value: "0"})
	want = strings.Replace(want, "ssh: {}}", `ssh: {}, idle_timeout: "0"}`, 1)
	if got != want {
		t.Fatalf("got:\n%s", got)
	}
	got = mustEdit(t, got, SettingChange{Scope: ScopeTunnel, ID: id, Key: "ssh", Value: nil})
	if strings.Contains(got, "ssh") || !strings.HasSuffix(got, "}  # keep\n") {
		t.Fatalf("got:\n%s", got)
	}
}

func TestEdit_Layouts(t *testing.T) {
	tunnels := "profiles:\n  - profile: dev\n    tunnels:\n      - name: web-1\n        region: us-east-1\n" +
		"        target: i-0123456789abcdef0\n        remote_port: 22\n        local_port: 23001\n"
	id := "dev/us-east-1/i-0123456789abcdef0:22"
	cases := []struct {
		name, src string
		change    SettingChange
		want      string
	}{
		{"defaults are added above profiles", tunnels,
			SettingChange{Scope: ScopeDefaults, Key: "port_base", Value: 24000},
			"defaults:\n  port_base: 24000\n" + tunnels},
		{"defaults in an empty file", "",
			SettingChange{Scope: ScopeDefaults, Key: "rdp.group", Value: []string{"Users"}},
			"defaults:\n  rdp:\n    group: [Users]\n"},
		{"a nested key under an empty block", "defaults:\n  ssh:\n  port_base: 23000\n",
			SettingChange{Scope: ScopeDefaults, Key: "ssh.key_rotation", Value: "30d"},
			"defaults:\n  ssh:\n    key_rotation: 30d\n  port_base: 23000\n"},
		{"turn on key push", tunnels,
			SettingChange{Scope: ScopeTunnel, ID: id, Key: "ssh", Value: Block{}},
			tunnels + "        ssh: {}\n"},
		{"a nested tunnel key creates its block", tunnels,
			SettingChange{Scope: ScopeTunnel, ID: id, Key: "ssh.os_user", Value: "ec2-user"},
			tunnels + "        ssh:\n          os_user: ec2-user\n"},
		{"turn off key push", tunnels + "        ssh:\n          os_user: ec2-user\n",
			SettingChange{Scope: ScopeTunnel, ID: id, Key: "ssh", Value: nil},
			tunnels},
		{"removing the only default removes defaults", "defaults:\n  port_base: 24000\n" + tunnels,
			SettingChange{Scope: ScopeDefaults, Key: "port_base", Value: nil},
			tunnels},
		{"a quoted value", "defaults:\n  idle_timeout: \"5m\" # five\n",
			SettingChange{Scope: ScopeDefaults, Key: "idle_timeout", Value: "6m"},
			"defaults:\n  idle_timeout: 6m # five\n"},
		{"a block list becomes a flow list", "defaults:\n  rdp:\n    group:\n      - A\n      - B\n    scramble_on_disconnect: true\n",
			SettingChange{Scope: ScopeDefaults, Key: "rdp.group", Value: []string{"C"}},
			"defaults:\n  rdp:\n    group: [C]\n    scramble_on_disconnect: true\n"},
		{"CRLF is kept", strings.ReplaceAll("defaults:\n  port_base: 23000\n", "\n", "\r\n"),
			SettingChange{Scope: ScopeDefaults, Key: "notify_on_idle", Value: true},
			strings.ReplaceAll("defaults:\n  port_base: 23000\n  notify_on_idle: true\n", "\n", "\r\n")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := mustEdit(t, c.src, c.change); got != c.want {
				t.Fatalf("got:\n%q\nwant:\n%q", got, c.want)
			}
		})
	}
}

func TestEdit_Rejects(t *testing.T) {
	src := designConfig(t)
	for _, c := range []SettingChange{
		{Scope: ScopeTunnel, ID: dockerTest, Key: "target", Value: "i-0123456789abcdef0"}, // identity
		{Scope: ScopeTunnel, ID: dockerTest, Key: "remote_port", Value: 2222},             // identity
		{Scope: ScopeDefaults, Key: "rdp.provision_account", Value: true},                 // per tunnel only (4.1)
		{Scope: ScopeDefaults, Key: "port_base", Value: "24000"},                          // wrong kind
		{Scope: ScopeTunnel, ID: "global/ap-northeast-1/i-0000000000000000:22", Key: "name", Value: "x"},
		{Scope: ScopeProfile, ID: "nope", Key: "regions", Value: []string{"us-east-1"}},
		{Scope: ScopeDefaults, Key: "ssh.public_key", Value: "a\nb"},
	} {
		if _, err := Edit([]byte(src), []SettingChange{c}); err == nil {
			t.Errorf("%v: expected an error", c)
		}
	}
	if _, err := Edit([]byte("defaults: [\n"), []SettingChange{{Scope: ScopeDefaults, Key: "port_base", Value: 1}}); err == nil {
		t.Error("an invalid config must not be edited")
	}
}
