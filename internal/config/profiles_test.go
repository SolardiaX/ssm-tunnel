package config

import (
	"strings"
	"testing"
)

const profilesYAML = `# my tunnels
defaults:
  port_base: 23000

profiles:
  # the dev account
  - profile: dev
    regions: [us-east-1]
    tunnels:
      - name: web-1
        region: us-east-1
        target: i-0123456789abcdef0
        remote_port: 22
        local_port: 23001   # keep

  # production
  - profile: prod
    tunnels: []
`

func TestAddProfile(t *testing.T) {
	out, err := AddProfile([]byte(profilesYAML), "staging", []string{"eu-west-1", "ap-northeast-1"})
	if err != nil {
		t.Fatal(err)
	}
	want := profilesYAML + "  - profile: staging\n    regions: [eu-west-1, ap-northeast-1]\n    tunnels: []\n"
	if string(out) != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
	if out, err = AddProfile([]byte(profilesYAML), "qa", nil); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(out), "    tunnels: []\n  - profile: qa\n    tunnels: []\n") {
		t.Fatalf("got\n%s", out)
	}
	for _, empty := range []string{"", "# nothing yet\n", "profiles: []\n"} {
		out, err := AddProfile([]byte(empty), "dev", nil)
		if err != nil {
			t.Fatalf("%q: %v", empty, err)
		}
		cfg, err := Parse(out, Options{})
		if err != nil || len(cfg.Profiles) != 1 || cfg.Profiles[0].Name != "dev" {
			t.Fatalf("%q: got\n%s\n%v", empty, out, err)
		}
	}
	for _, bad := range []string{"dev", "bad name", ""} {
		if _, err := AddProfile([]byte(profilesYAML), bad, nil); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := AddProfile([]byte(profilesYAML), "qa", []string{"nowhere"}); err == nil {
		t.Error("a bad region accepted")
	}
}

func TestRemoveProfile(t *testing.T) {
	out, err := RemoveProfile([]byte(profilesYAML), "dev")
	if err != nil {
		t.Fatal(err)
	}
	want := `# my tunnels
defaults:
  port_base: 23000

profiles:
  # the dev account

  # production
  - profile: prod
    tunnels: []
`
	if string(out) != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
	if out, err = RemoveProfile([]byte(profilesYAML), "prod"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(out), "local_port: 23001   # keep\n\n  # production\n") {
		t.Fatalf("got\n%s", out)
	}
	if out, err = RemoveProfile(out, "dev"); err != nil {
		t.Fatal(err)
	}
	if cfg, err := Parse(out, Options{}); err != nil || len(cfg.Profiles) != 0 || !strings.Contains(string(out), "profiles: []\n") {
		t.Fatalf("got\n%s\n%v", out, err)
	}
	if _, err := RemoveProfile([]byte(profilesYAML), "qa"); err == nil {
		t.Error("removing a missing profile succeeded")
	}
}
