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
		t.Fatalf("设计文档 4.1 的示例应能通过校验：\n%v", err)
	}
	d := cfg.Defaults
	if d.PortBase != 23000 || d.IdleTimeout != 30*time.Second || d.StartupGrace != 120*time.Second ||
		d.IdleSessionWindow != 60*time.Second || !d.GenerateSSHConfig || d.NotifyOnIdle || d.SSHKeyRotation != 0 {
		t.Fatalf("defaults 解析不对：%+v", d)
	}
	if len(cfg.Profiles) != 1 || cfg.Profiles[0].Name != "global" ||
		!reflect.DeepEqual(cfg.Profiles[0].Regions, []string{"ap-northeast-1", "us-west-2"}) {
		t.Fatalf("profiles 解析不对：%+v", cfg.Profiles)
	}

	ssh, ok := cfg.TunnelByName("docker-test")
	if !ok {
		t.Fatal("缺少 docker-test")
	}
	if ssh.Profile != "global" || ssh.Target != "i-0a1b2c3d4e5f67890" || ssh.RemotePort != 22 ||
		ssh.LocalPort != 23001 || ssh.IdleTimeout != 30*time.Second || ssh.RDP != nil ||
		ssh.SSH == nil || ssh.SSH.OSUser != "ubuntu" {
		t.Fatalf("docker-test 解析不对：%+v ssh=%+v", ssh, ssh.SSH)
	}

	win, _ := cfg.TunnelByName("win-jump")
	if win.IdleTimeout != 5*time.Minute {
		t.Fatalf("隧道级 idle_timeout 应覆盖默认值：%v", win.IdleTimeout)
	}
	want := &TunnelRDP{ProvisionAccount: true, Groups: []string{"Remote Desktop Users"}, ScrambleOnDisconnect: true}
	if !reflect.DeepEqual(win.RDP, want) {
		t.Fatalf("win-jump 的 rdp 应继承 defaults.rdp：%+v", win.RDP)
	}
	if win.SSH != nil {
		t.Fatal("win-jump 不应有 ssh 块")
	}
}

func TestParse_Empty(t *testing.T) {
	cfg, err := Parse([]byte(""), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Defaults.PortBase != DefaultPortBase || len(cfg.Profiles) != 0 {
		t.Fatalf("空配置应得到默认值：%+v", cfg)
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
		t.Fatalf("a 应完全继承 defaults.rdp：%+v", a.RDP)
	}
	b, _ := cfg.TunnelByName("b")
	if !reflect.DeepEqual(b.RDP, &TunnelRDP{true, "ssmt-b", []string{"Administrators"}, true}) {
		t.Fatalf("b 的隧道级设置应覆盖默认值：%+v", b.RDP)
	}
	c, _ := cfg.TunnelByName("c")
	if c.RDP != nil {
		t.Fatal("没写 provision_account: true 时不应下发凭据（rdp 为 nil）")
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
		t.Fatalf("key_rotation 30d 解析不对：%v", cfg.Defaults.SSHKeyRotation)
	}
	a, _ := cfg.TunnelByName("a")
	b, _ := cfg.TunnelByName("b")
	c, _ := cfg.TunnelByName("c")
	if a.SSH.PublicKey != "~/.ssh/team.pub" || b.SSH.PublicKey != "~/.ssh/b.pub" {
		t.Fatalf("public_key 继承或覆盖不对：a=%q b=%q", a.SSH.PublicKey, b.SSH.PublicKey)
	}
	if c.SSH == nil || c.SSH.OSUser != "" {
		t.Fatalf("空的 ssh 块也表示 SSH 隧道，os_user 留空待用户填写：%+v", c.SSH)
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

// 每个用例都在 base 上加一段，期望在指定行报出包含指定文字的错误。
func TestParse_Invalid(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		line int
		want string
	}{
		{"name 有空格", strings.Replace(base, "name: a", "name: a b", 1), 5, "不合法"},
		{"name 以 i- 开头", strings.Replace(base, "name: a", "name: i-web", 1), 5, "i- 开头"},
		{"name 超过 32 字符", strings.Replace(base, "name: a", "name: "+strings.Repeat("x", 33), 1), 5, "最长 32"},
		{"target 不是实例 ID", strings.Replace(base, "i-0123456789abcdef0", "web-1", 1), 7, "实例 ID"},
		{"target 大写", strings.Replace(base, "i-0123456789abcdef0", "i-0123456789ABCDEF0", 1), 7, "实例 ID"},
		{"region 不合法", strings.Replace(base, "us-east-1", "useast1", 1), 6, "region"},
		{"local_port 3389", strings.Replace(base, "23001", "3389", 1), 9, "3389"},
		{"local_port 小于 1024", strings.Replace(base, "23001", "22", 1), 9, "1024"},
		{"local_port 不是整数", strings.Replace(base, "23001", `"23001"`, 1), 9, "整数"},
		{"缺少字段", strings.Replace(base, "        local_port: 23001\n", "", 1), 5, "缺少 local_port"},
		{"未知键", base + "        localport: 1\n", 10, `未知的键 "localport"`},
		{"重复键", base + "        local_port: 23002\n", 10, "重复出现"},
		{"profile 名不合法", strings.Replace(base, "profile: p", "profile: a/b", 1), 3, "profile 名"},
		{"ssh.os_user 不合法", base + "        ssh: {os_user: Root}\n", 10, "ssh.os_user"},
		{"ssh 里写 key_rotation", base + "        ssh: {key_rotation: 30d}\n", 10, "只在 defaults.ssh"},
		{"rdp 用在 Linux 隧道上", base + "        rdp: {provision_account: true}\n", 10, "Windows 隧道"},
		{"idle_timeout 不合法", base + "        idle_timeout: soon\n", 10, "时长"},
		{"idle_timeout 负数", base + "        idle_timeout: -5s\n", 10, "负数"},
		{"defaults 里写 provision_account", "defaults:\n  rdp:\n    provision_account: true\n" + base, 3, "逐条隧道显式开启"},
		{"port_base 太小", "defaults:\n  port_base: 80\n" + base, 2, "port_base"},
		{"bool 写成 yes", "defaults:\n  notify_on_idle: yes\n" + base, 2, "true 或 false"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.yaml), Options{})
			var es Errors
			if !errors.As(err, &es) {
				t.Fatalf("应返回 Errors，实际：%v", err)
			}
			for _, e := range es {
				if e.Line == tc.line && strings.Contains(e.Msg, tc.want) {
					return
				}
			}
			t.Fatalf("期望第 %d 行报出包含 %q 的错误，实际：\n%v", tc.line, tc.want, err)
		})
	}
}

func TestParse_SyntaxErrorHasLine(t *testing.T) {
	_, err := Parse([]byte("defaults:\n  port_base: 23000\n  idle_timeout: [30s\n"), Options{})
	var es Errors
	if !errors.As(err, &es) || es[0].Line == 0 || !strings.Contains(es[0].Msg, "YAML 语法错误") {
		t.Fatalf("语法错误也应带行号：%v", err)
	}
	if !IsConfigError(err) {
		t.Fatal("语法错误应算配置错误")
	}
}

func TestParse_RDPValidation(t *testing.T) {
	win := strings.Replace(base, "remote_port: 22", "remote_port: 3389", 1)
	cases := []struct {
		name, rdp, want string
	}{
		{"os_user 没有 ssmt- 前缀", "{provision_account: true, os_user: administrator}", "ssmt-"},
		{"os_user 以 . 结尾", "{provision_account: true, os_user: ssmt-dev.}", "不能以 . 结尾"},
		{"os_user 超长", "{provision_account: true, os_user: ssmt-0123456789abcdef}", "1–15"},
		{"group 不合法", "{provision_account: true, group: [\"Admins;rm\"]}", "rdp.group"},
		{"group 空列表", "{provision_account: true, group: []}", "空列表"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(win+"        rdp: "+tc.rdp+"\n"), Options{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("期望包含 %q 的错误，实际：%v", tc.want, err)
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
		{"name 重复", "a", "i-0123456789abcdef1", "23002", "name \"a\""},
		{"local_port 重复", "b", "i-0123456789abcdef1", "23001", "local_port 23001 已被 a 使用"},
		{"唯一标识重复", "b", "i-0123456789abcdef0", "23002", "同一个实例和端口"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			y := base + sprintf(second, tc.n, tc.target, tc.port)
			_, err := Parse([]byte(y), Options{})
			var es Errors
			if !errors.As(err, &es) || es[0].Line != 10 || !strings.Contains(es[0].Msg, tc.want) {
				t.Fatalf("期望第 10 行报出包含 %q 的错误，实际：%v", tc.want, err)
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
		t.Fatalf("应一次报出全部错误并按行号排序，实际：%v", err)
	}
}

func TestParse_Options(t *testing.T) {
	_, err := Parse([]byte(base), Options{ProfileExists: func(string) bool { return false }})
	if err == nil || !strings.Contains(err.Error(), "~/.aws/config") {
		t.Fatalf("ProfileExists 返回 false 时应报错：%v", err)
	}

	y := base + "        rdp: {provision_account: true}\n"
	cfg, err := Parse([]byte(y), Options{IsWindows: func(id TunnelID) bool { return id.Target == "i-0123456789abcdef0" }})
	if err != nil {
		t.Fatalf("实例平台是 Windows 时，非 3389 端口也可以写 rdp 块：%v", err)
	}
	if a, _ := cfg.TunnelByName("a"); a.RDP == nil {
		t.Fatal("rdp 应生效")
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
			t.Errorf("parseDuration(%q) = %v, %v；期望 %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "30", "-1s", "-1d", "1.5d", "d", "99999999999d"} {
		if _, err := parseDuration(in); err == nil {
			t.Errorf("parseDuration(%q) 应报错", in)
		}
	}
}
