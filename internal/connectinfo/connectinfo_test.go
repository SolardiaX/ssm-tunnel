package connectinfo

import (
	"encoding/json"
	"strings"
	"testing"

	"ssm-tunnel/internal/config"
)

const sample = `
profiles:
  - profile: global
    tunnels:
      - {name: docker-test, region: ap-northeast-1, target: i-0a1b2c3d4e5f67890, remote_port: 22, local_port: 23001, ssh: {os_user: ubuntu}}
      - {name: win-jump, region: ap-northeast-1, target: i-05c3e9a7b1d2f4e68, remote_port: 3389, local_port: 23002}
      - {name: win-prov, region: ap-northeast-1, target: i-05c3e9a7b1d2f4e69, remote_port: 3389, local_port: 23003, rdp: {provision_account: true}}
      - {name: no-user, region: ap-northeast-1, target: i-05c3e9a7b1d2f4e60, remote_port: 22, local_port: 23004, ssh: }
      - {name: db, region: ap-northeast-1, target: i-05c3e9a7b1d2f4e61, remote_port: 5432, local_port: 23005}
`

func tunnel(t *testing.T, name string) *config.Tunnel {
	t.Helper()
	cfg, err := config.Parse([]byte(sample), config.Options{})
	if err != nil {
		t.Fatal(err)
	}
	tn, ok := cfg.TunnelByName(name)
	if !ok {
		t.Fatal(name)
	}
	return tn
}

func value(info *Info, key string) string {
	for _, it := range info.Items {
		if it.Key == key {
			return it.Value
		}
	}
	return ""
}

// 和设计文档 4.10.1 的样例一致。
func TestSSH(t *testing.T) {
	info := Build(tunnel(t, "docker-test"), "")
	if info.Kind != "ssh" {
		t.Fatal(info.Kind)
	}
	want := map[string]string{
		"host":           "127.0.0.1",
		"port":           "23001",
		"user":           "ubuntu",
		"identity_file":  "~/.ssh/ssm-tunnel/id_ed25519",
		"ssh_alias":      "docker-test",
		"host_key_alias": "i-0a1b2c3d4e5f67890",
		"ssh_command":    "ssh -p 23001 -i ~/.ssh/ssm-tunnel/id_ed25519 -o HostKeyAlias=i-0a1b2c3d4e5f67890 -o HashKnownHosts=no ubuntu@127.0.0.1",
		"scp_command":    "scp -P 23001 -i ~/.ssh/ssm-tunnel/id_ed25519 -o HostKeyAlias=i-0a1b2c3d4e5f67890 -o HashKnownHosts=no <本地文件> ubuntu@127.0.0.1:<远程路径>",
	}
	for k, v := range want {
		if got := value(info, k); got != v {
			t.Errorf("%s = %q，期望 %q", k, got, v)
		}
	}
	text := info.Text()
	if !strings.HasPrefix(text, "docker-test（global · ap-northeast-1 · i-0a1b2c3d4e5f67890）\n") ||
		!strings.Contains(text, "HostKeyAlias  i-0a1b2c3d4e5f67890\n") {
		t.Fatalf("复制全部的文本不对：\n%s", text)
	}
}

func TestSSHMissingUser(t *testing.T) {
	info := Build(tunnel(t, "no-user"), "")
	if value(info, "user") != "<用户名>" || len(info.Warnings) == 0 {
		t.Fatalf("没配 os_user 时应给出占位和提示：%+v", info)
	}
}

func TestRDP(t *testing.T) {
	info := Build(tunnel(t, "win-jump"), "")
	if info.Kind != "rdp" || value(info, "address") != "127.0.0.1:23002" || value(info, "rdp_user") != "" ||
		!strings.Contains(info.Remark, "app 不参与") {
		t.Fatalf("%+v", info)
	}
	info = Build(tunnel(t, "win-prov"), "ssmt-alice")
	if value(info, "rdp_user") != "ssmt-alice" || info.Remark != "" {
		t.Fatalf("开了凭据下发时应显示 RDP 用户名：%+v", info)
	}
}

func TestPlainTCP(t *testing.T) {
	info := Build(tunnel(t, "db"), "")
	if info.Kind != "tcp" || value(info, "address") != "127.0.0.1:23005" {
		t.Fatalf("%+v", info)
	}
}

func TestNeverContainsPassword(t *testing.T) {
	data, _ := json.Marshal(Build(tunnel(t, "win-prov"), "ssmt-alice"))
	if strings.Contains(strings.ToLower(string(data)), "password") {
		t.Fatalf("连接信息里不能有密码字段：%s", data)
	}
}

func TestDisplayWidth(t *testing.T) {
	if displayWidth("主机") != 4 || displayWidth("HostKeyAlias") != 12 || displayWidth("SSH 别名") != 8 {
		t.Fatal("显示宽度计算不对")
	}
}
