package connectinfo

import (
	"bytes"
	"encoding/json"
	"regexp"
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

// Matches the example in design doc 4.10.1.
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
		"scp_command":    "scp -P 23001 -i ~/.ssh/ssm-tunnel/id_ed25519 -o HostKeyAlias=i-0a1b2c3d4e5f67890 -o HashKnownHosts=no <local-file> ubuntu@127.0.0.1:<remote-path>",
	}
	for k, v := range want {
		if got := value(info, k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	text := info.Text()
	if !strings.HasPrefix(text, "docker-test (global · ap-northeast-1 · i-0a1b2c3d4e5f67890)\n") ||
		!strings.Contains(text, "HostKeyAlias  i-0a1b2c3d4e5f67890\n") {
		t.Fatalf("wrong Copy All text:\n%s", text)
	}
}

func TestSSHMissingUser(t *testing.T) {
	info := Build(tunnel(t, "no-user"), "")
	if value(info, "user") != "<username>" || len(info.Warnings) == 0 {
		t.Fatalf("missing os_user should yield a placeholder and a warning: %+v", info)
	}
}

func TestRDP(t *testing.T) {
	info := Build(tunnel(t, "win-jump"), "")
	if info.Kind != "rdp" || value(info, "address") != "127.0.0.1:23002" || value(info, "rdp_user") != "" ||
		info.Remark == nil || info.Remark.Key != "info.remark.own_accounts" {
		t.Fatalf("%+v", info)
	}
	info = Build(tunnel(t, "win-prov"), "ssmt-alice")
	if value(info, "rdp_user") != "ssmt-alice" || info.Remark != nil {
		t.Fatalf("RDP user name should be shown when account provisioning is on: %+v", info)
	}
	if Build(tunnel(t, "win-jump"), "").RDPProvision || !Build(tunnel(t, "win-prov"), "").RDPProvision {
		t.Fatal("rdpProvision must follow rdp.provision_account (the UI offers deleting ssmt-* accounts only then)")
	}
}

func TestPlainTCP(t *testing.T) {
	info := Build(tunnel(t, "db"), "")
	if info.Kind != "tcp" || value(info, "address") != "127.0.0.1:23005" || value(info, "remote_port") != "5432" {
		t.Fatalf("%+v", info)
	}
}

func TestNeverContainsPassword(t *testing.T) {
	data, _ := json.Marshal(Build(tunnel(t, "win-prov"), "ssmt-alice"))
	// Check JSON keys only: the English note text legitimately mentions the word "password".
	if regexp.MustCompile(`"[a-z_]*password[a-z_]*"\s*:`).Match(bytes.ToLower(data)) {
		t.Fatalf("connection info must not contain a password field: %s", data)
	}
}

// The CJK strings are intentional test data: displayWidth must count CJK characters as two columns.
func TestDisplayWidth(t *testing.T) {
	if displayWidth("主机") != 4 || displayWidth("HostKeyAlias") != 12 || displayWidth("SSH 别名") != 8 {
		t.Fatal("wrong display width")
	}
}
