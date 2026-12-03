package config

import (
	"os"
	"strings"
	"testing"
)

func parseBytes(t *testing.T, data []byte) *Config {
	t.Helper()
	c, err := Parse(data, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func idOf(t *testing.T, c *Config, name string) TunnelID {
	t.Helper()
	tn, ok := c.TunnelByName(name)
	if !ok {
		t.Fatalf("no tunnel %s", name)
	}
	return tn.ID()
}

func TestRemoveTunnels(t *testing.T) {
	data, _ := os.ReadFile("testdata/design-4.1.yaml")
	cfg := parseBytes(t, data)

	// The last item: its nested comments go with it, everything before stays byte for byte.
	out, err := RemoveTunnels(data, []TunnelID{idOf(t, cfg, "win-jump")})
	if err != nil {
		t.Fatal(err)
	}
	cut := strings.Index(string(data), "      - name: win-jump")
	if string(out) != string(data[:cut]) {
		t.Fatalf("removing the last tunnel should only drop its lines:\n%s", out)
	}

	// The first item: the next one is untouched, including its comments.
	out, err = RemoveTunnels(data, []TunnelID{idOf(t, cfg, "docker-test")})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "docker-test") || !strings.Contains(string(out), "      - name: win-jump\n") ||
		!strings.Contains(string(out), "# os_user: ssmt-win-jump") || !strings.Contains(string(out), "# public_key: ~/.ssh/my_key.pub") {
		t.Fatalf("wrong result:\n%s", out)
	}

	// All of a profile's tunnels: the list becomes "tunnels: []" and still parses.
	out, err = RemoveTunnels(data, []TunnelID{idOf(t, cfg, "docker-test"), idOf(t, cfg, "win-jump")})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(out), "    tunnels: []\n") || len(parseBytes(t, out).Tunnels()) != 0 {
		t.Fatalf("emptied list:\n%s", out)
	}

	// Unknown IDs are rejected rather than ignored.
	if _, err := RemoveTunnels(data, []TunnelID{{Profile: "global", Region: "ap-northeast-1", Target: "i-0000000000000000f", RemotePort: 22}}); err == nil {
		t.Fatal("removing a tunnel that is not in the config must fail")
	}
}

func TestRemoveTunnelsKeepsLayout(t *testing.T) {
	in := "profiles:\r\n" +
		"  - profile: dev\r\n" +
		"    tunnels:\r\n" +
		"      # web servers\r\n" +
		"      - name: web-1\r\n" +
		"        region: us-east-1\r\n" +
		"        target: i-0123456789abcdef0\r\n" +
		"        remote_port: 22\r\n" +
		"        local_port: 23001\r\n" +
		"\r\n" +
		"      # databases\r\n" +
		"      - name: db-1\r\n" +
		"        region: us-east-1\r\n" +
		"        target: i-0123456789abcdef1\r\n" +
		"        remote_port: 22\r\n" +
		"        local_port: 23002\r\n" +
		"  - profile: prod   # other profile\r\n" +
		"    tunnels:\r\n" +
		"      - name: web-9\r\n" +
		"        region: us-east-1\r\n" +
		"        target: i-0123456789abcdef9\r\n" +
		"        remote_port: 22\r\n" +
		"        local_port: 23009\r\n"
	cfg := parseBytes(t, []byte(in))
	out, err := RemoveTunnels([]byte(in), []TunnelID{idOf(t, cfg, "web-1"), idOf(t, cfg, "web-9")})
	if err != nil {
		t.Fatal(err)
	}
	want := "profiles:\r\n" +
		"  - profile: dev\r\n" +
		"    tunnels:\r\n" +
		"      # web servers\r\n" +
		"\r\n" +
		"      # databases\r\n" +
		"      - name: db-1\r\n" +
		"        region: us-east-1\r\n" +
		"        target: i-0123456789abcdef1\r\n" +
		"        remote_port: 22\r\n" +
		"        local_port: 23002\r\n" +
		"  - profile: prod   # other profile\r\n" +
		"    tunnels: []\r\n"
	if string(out) != want {
		t.Fatalf("got:\n%q\nwant:\n%q", out, want)
	}
}

func TestRemoveTunnelsFlowStyle(t *testing.T) {
	in := "profiles:\n  - profile: dev\n    tunnels: [{name: a, region: us-east-1, target: i-0123456789abcdef0, remote_port: 22, local_port: 23001}]\n"
	cfg := parseBytes(t, []byte(in))
	if _, err := RemoveTunnels([]byte(in), []TunnelID{idOf(t, cfg, "a")}); err != ErrUnsupportedLayout {
		t.Fatalf("flow-style lists are not edited: %v", err)
	}
}
