package config

import (
	"strings"
	"testing"
)

const diffBase = `
profiles:
  - profile: p
    tunnels:
      - {name: a, region: us-east-1, target: i-0123456789abcdef0, remote_port: 22, local_port: 23001, ssh: {os_user: ubuntu}}
      - {name: b, region: us-east-1, target: i-0123456789abcdef1, remote_port: 22, local_port: 23002, ssh: {os_user: ubuntu}}
      - {name: w, region: us-east-1, target: i-0123456789abcdef2, remote_port: 3389, local_port: 23003, rdp: {provision_account: true}}
      - {name: r, region: us-east-1, target: i-0123456789abcdef3, remote_port: 3389, local_port: 23004}
`

func mustParse(t *testing.T, y string) *Config {
	t.Helper()
	c, err := Parse([]byte(y), Options{})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func change(d Diff, name string) (Change, bool) {
	for _, c := range d.Changed {
		if c.New.Name == name {
			return c, true
		}
	}
	return Change{}, false
}

func TestCompare(t *testing.T) {
	old := mustParse(t, diffBase)
	if d := Compare(old, mustParse(t, diffBase)); !d.Empty() || d.SSHConfigAffected {
		t.Fatalf("相同配置不应有差异：%+v", d)
	}

	cases := []struct {
		name  string
		edit  func(string) string
		check func(*testing.T, Diff)
	}{
		{"改 local_port 要断开", func(s string) string { return strings.Replace(s, "23001", "23011", 1) }, func(t *testing.T, d Diff) {
			c, ok := change(d, "a")
			if !ok || !c.Reconnect || c.Renamed || !d.SSHConfigAffected {
				t.Fatalf("%+v", d)
			}
		}},
		{"改 ssh.os_user 要断开", func(s string) string {
			return strings.Replace(s, "local_port: 23002, ssh: {os_user: ubuntu}", "local_port: 23002, ssh: {os_user: admin}", 1)
		}, func(t *testing.T, d Diff) {
			if c, ok := change(d, "b"); !ok || !c.Reconnect {
				t.Fatalf("%+v", d)
			}
		}},
		{"改 name 直接生效但要提醒", func(s string) string { return strings.Replace(s, "name: a,", "name: a2,", 1) }, func(t *testing.T, d Diff) {
			c, ok := change(d, "a2")
			if !ok || c.Reconnect || !c.Renamed || !d.SSHConfigAffected {
				t.Fatalf("%+v", d)
			}
		}},
		{"改 idle_timeout 直接生效", func(s string) string { return "defaults: {idle_timeout: 5m}\n" + s }, func(t *testing.T, d Diff) {
			if len(d.Changed) != 4 || d.SSHConfigAffected {
				t.Fatalf("defaults 变化应体现在每条隧道上且不影响 ssh_config：%+v", d)
			}
			for _, c := range d.Changed {
				if c.Reconnect {
					t.Fatalf("idle_timeout 不应要求断开：%+v", c)
				}
			}
		}},
		{"改 rdp 不断开", func(s string) string { return "defaults: {rdp: {group: Administrators}}\n" + s }, func(t *testing.T, d Diff) {
			c, ok := change(d, "w")
			if !ok || c.Reconnect || !c.RDPChanged || len(d.Changed) != 1 || d.SSHConfigAffected {
				t.Fatalf("%+v", d)
			}
		}},
		{"改 remote_port 等于删一条加一条", func(s string) string {
			return strings.Replace(s, "remote_port: 22, local_port: 23002", "remote_port: 2222, local_port: 23002", 1)
		}, func(t *testing.T, d Diff) {
			if len(d.Added) != 1 || len(d.Removed) != 1 || d.Added[0].Name != "b" || !d.SSHConfigAffected {
				t.Fatalf("%+v", d)
			}
		}},
		{"删 RDP 隧道不影响 ssh_config", func(s string) string {
			return strings.Replace(s, "      - {name: r, region: us-east-1, target: i-0123456789abcdef3, remote_port: 3389, local_port: 23004}\n", "", 1)
		}, func(t *testing.T, d Diff) {
			if len(d.Removed) != 1 || d.SSHConfigAffected {
				t.Fatalf("%+v", d)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.check(t, Compare(old, mustParse(t, tc.edit(diffBase))))
		})
	}
}

func TestDiffSummary(t *testing.T) {
	d := Compare(mustParse(t, diffBase), mustParse(t, strings.Replace(diffBase, "23001", "23011", 1)))
	if d.Summary() != "新增 0 / 修改 1 / 删除 0" {
		t.Fatal(d.Summary())
	}
}
