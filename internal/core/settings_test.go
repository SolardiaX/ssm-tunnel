package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/msg"
	"ssm-tunnel/internal/testenv"
)

const settingsCfg = `# my tunnels
profiles:
  - profile: dev
    tunnels:
      - name: web-1     # the web box
        region: us-east-1
        target: i-0123456789abcdef0
        remote_port: 22
        local_port: 23001
        ssh:
          os_user: ec2-user
`

func settingsManager(t *testing.T) (*Manager, string) {
	t.Helper()
	dir := t.TempDir()
	testenv.Home(t, dir)
	cfgPath := filepath.Join(dir, "config.yaml")
	os.WriteFile(cfgPath, []byte(settingsCfg), 0o600)
	env := &Env{StateDir: filepath.Join(dir, "state"), Secrets: &Secrets{},
		Profiles: []auth.Profile{{Name: "dev", Kind: auth.KindSSO, Allowed: true}}}
	os.MkdirAll(env.StateDir, 0o700)
	return NewManager(env, cfgPath, Hooks{}), cfgPath
}

func TestUpdateConfig(t *testing.T) {
	m, cfgPath := settingsManager(t)
	v, err := m.ConfigView()
	if err != nil || v.Error != nil {
		t.Fatalf("view: %v %v", err, v.Error)
	}
	id := v.Profiles[0].Tunnels[0].ID
	if got := v.Profiles[0].Tunnels[0].Values["name"]; got.Value != "web-1" || !got.Set {
		t.Fatalf("name %+v", got)
	}
	rename := []config.SettingChange{
		{Scope: config.ScopeTunnel, ID: id, Key: "name", Value: "web-2"},
		{Scope: config.ScopeDefaults, Key: "idle_timeout", Value: "10m"},
	}

	// A dry run reports the rename and writes nothing.
	eff, err := m.UpdateConfig(v.Revision, rename, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(eff.Renamed) != 1 || eff.Renamed[0] != (Rename{Old: "web-1", New: "web-2"}) {
		t.Fatalf("effects %+v", eff)
	}
	if data, _ := os.ReadFile(cfgPath); string(data) != settingsCfg {
		t.Fatal("dry run wrote the file")
	}

	// Saving writes in place and makes the new config current.
	eff, err = m.UpdateConfig(v.Revision, rename, false)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(cfgPath)
	want := "# my tunnels\ndefaults:\n  idle_timeout: 10m\n" +
		strings.Replace(strings.TrimPrefix(settingsCfg, "# my tunnels\n"), "name: web-1 ", "name: web-2 ", 1)
	if string(data) != want {
		t.Fatalf("file:\n%s\nwant:\n%s", data, want)
	}
	if eff.Revision != revision(data) {
		t.Fatal("wrong revision after saving")
	}
	if snap := m.Snapshot(); snap.Tunnels[0].Name != "web-2" {
		t.Fatalf("not applied: %+v", snap.Tunnels[0])
	}

	// The old revision is refused now.
	if _, err := m.UpdateConfig(v.Revision, rename, false); !errors.As(err, new(ConflictError)) {
		t.Fatalf("want a conflict, got %v", err)
	}
	// An invalid value is refused with the reason, and nothing is written.
	_, err = m.UpdateConfig(eff.Revision, []config.SettingChange{{Scope: config.ScopeTunnel, ID: id, Key: "local_port", Value: 3389}}, false)
	var inv *InvalidChangeError
	if !errors.As(err, &inv) || !strings.Contains(inv.Message().Args["error"].(string), "3389") {
		t.Fatalf("want an invalid change, got %v", err)
	}
	if again, _ := os.ReadFile(cfgPath); string(again) != string(data) {
		t.Fatal("an invalid change was written")
	}
}

func TestConfigViewWithErrors(t *testing.T) {
	m, cfgPath := settingsManager(t)
	os.WriteFile(cfgPath, []byte("profiles: [\n"), 0o600)
	v, err := m.ConfigView()
	if err != nil {
		t.Fatal(err)
	}
	if v.Error == nil || v.Error.Key != "config.fix_first" || v.SettingsView != nil {
		t.Fatalf("%+v", v)
	}
}

func TestAddPortMapping(t *testing.T) {
	m, cfgPath := settingsManager(t)
	from := m.Snapshot().Tunnels[0].ID
	got, err := m.AddPortMapping(PortMapping{From: from, RemotePort: 8080})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "web-1-8080" || got.LocalPort == 0 || got.LocalPort == 23001 {
		t.Fatalf("%+v", got)
	}
	data, _ := os.ReadFile(cfgPath)
	if !strings.HasPrefix(string(data), settingsCfg) || !strings.Contains(string(data), "remote_port: 8080") ||
		strings.Count(string(data), "ssh:") != 1 {
		t.Fatalf("file:\n%s", data)
	}
	if n := len(m.Snapshot().Tunnels); n != 2 {
		t.Fatalf("%d tunnels after adding", n)
	}
	// SSH on another port, with the key push and the user of the tunnel it came from.
	if _, err := m.AddPortMapping(PortMapping{From: from, RemotePort: 2222, Name: "web-ssh2", PushKey: true}); err != nil {
		t.Fatal(err)
	}
	cfg, _ := config.Load(cfgPath, config.Options{})
	if tn, ok := cfg.TunnelByName("web-ssh2"); !ok || tn.SSH == nil || tn.SSH.OSUser != "ec2-user" {
		t.Fatalf("%+v", tn)
	}
	// The same port twice is refused.
	if _, err := m.AddPortMapping(PortMapping{From: from, RemotePort: 8080}); err == nil || !strings.Contains(err.Error(), "web-1-8080") {
		t.Fatalf("want a duplicate error, got %v", err)
	}
	if _, err := m.AddPortMapping(PortMapping{From: from, RemotePort: 0}); err == nil {
		t.Fatal("port 0 must be refused")
	}
}

func TestMappingName(t *testing.T) {
	taken := map[string]bool{"web-1-8080": true}
	if got := mappingName("web-1", 8080, taken); got != "web-1-8080-2" {
		t.Fatal(got)
	}
	long := strings.Repeat("a", 32)
	if got := mappingName(long, 5432, nil); len(got) > 32 || !strings.HasSuffix(got, "-5432") {
		t.Fatal(got)
	}
}

func TestAddRemoveProfile(t *testing.T) {
	m, cfgPath := settingsManager(t)
	m.env.Profiles = append(m.env.Profiles, auth.Profile{Name: "staging", Kind: auth.KindSSO, Allowed: true},
		auth.Profile{Name: "keys", Kind: auth.KindStatic, Reason: msg.New("profile.reason.static_keys")})
	if err := m.AddProfile("staging", []string{"eu-west-1"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(cfgPath)
	if want := settingsCfg + "  - profile: staging\n    regions: [eu-west-1]\n    tunnels: []\n"; string(data) != want {
		t.Fatalf("file:\n%s", data)
	}
	inConfig := map[string]bool{}
	for _, a := range m.Snapshot().Accounts {
		inConfig[a.Profile] = a.InConfig
	}
	if !inConfig["staging"] {
		t.Fatal("the added profile is not in the snapshot's config profiles")
	}
	for _, bad := range []string{"staging", "keys", "nowhere"} {
		if err := m.AddProfile(bad, nil); err == nil {
			t.Errorf("adding %s succeeded", bad)
		}
	}
	res, err := m.RemoveProfile("dev")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 1 || res.Removed[0] != "web-1" {
		t.Fatalf("%+v", res)
	}
	data, _ = os.ReadFile(cfgPath)
	if strings.Contains(string(data), "dev") || !strings.HasPrefix(string(data), "# my tunnels\nprofiles:\n  - profile: staging") {
		t.Fatalf("file:\n%s", data)
	}
	if n := len(m.Snapshot().Tunnels); n != 0 {
		t.Fatalf("%d tunnels left", n)
	}
	if _, err := m.RemoveProfile("dev"); err == nil {
		t.Fatal("removing it twice succeeded")
	}
}
