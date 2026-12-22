package config

import (
	"reflect"
	"testing"
	"time"
)

func TestFormatDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "0", 30 * time.Second: "30s", 5 * time.Minute: "5m", 90 * time.Minute: "1h30m", 2 * time.Hour: "2h",
		90 * time.Second: "1m30s", 30 * 24 * time.Hour: "30d",
	} {
		if got := FormatDuration(d); got != want {
			t.Errorf("%v: got %q, want %q", d, got, want)
		}
		if back, err := ParseDuration(want); err != nil || back != d {
			t.Errorf("%q does not parse back to %v", want, d)
		}
	}
}

func TestSettings_DesignExample(t *testing.T) {
	data := []byte(designConfig(t))
	cfg, err := Parse(data, Options{})
	if err != nil {
		t.Fatal(err)
	}
	v, err := Settings(data, cfg)
	if err != nil {
		t.Fatal(err)
	}
	check := func(where string, got Value, want any, set bool) {
		t.Helper()
		if !reflect.DeepEqual(got.Value, want) || got.Set != set {
			t.Errorf("%s: got %#v, want %#v set=%v", where, got, want, set)
		}
	}
	check("idle_timeout", v.Defaults["idle_timeout"], "30s", true)
	check("ssh.public_key", v.Defaults["ssh.public_key"], "", false)
	check("rdp.group", v.Defaults["rdp.group"], []string{"Remote Desktop Users"}, true)
	check("rdp.os_user", v.Defaults["rdp.os_user"], "", false)
	if len(v.Profiles) != 1 || len(v.Profiles[0].Tunnels) != 2 {
		t.Fatalf("%+v", v.Profiles)
	}
	check("regions", v.Profiles[0].Values["regions"], []string{"ap-northeast-1", "us-west-2"}, true)
	dt, wj := v.Profiles[0].Tunnels[0], v.Profiles[0].Tunnels[1]
	if dt.ID != dockerTest || dt.RemotePort != 22 {
		t.Fatalf("%+v", dt)
	}
	check("docker-test idle_timeout", dt.Values["idle_timeout"], "30s", false)
	check("docker-test ssh", dt.Values["ssh"], true, true)
	check("docker-test ssh.os_user", dt.Values["ssh.os_user"], "ubuntu", true)
	check("docker-test rdp", dt.Values["rdp.provision_account"], false, false)
	check("win-jump idle_timeout", wj.Values["idle_timeout"], "5m", true)
	check("win-jump rdp", wj.Values["rdp.provision_account"], true, true)
	check("win-jump rdp.group", wj.Values["rdp.group"], []string{"Remote Desktop Users"}, false)
	check("win-jump ssh", wj.Values["ssh"], false, false)
	// Every editable key is in the view, and nothing else.
	for scope, keys := range editable {
		var got map[string]Value
		switch scope {
		case ScopeDefaults:
			got = v.Defaults
		case ScopeProfile:
			got = v.Profiles[0].Values
		case ScopeTunnel:
			got = dt.Values
		}
		if len(got) != len(keys) {
			t.Errorf("%s: %d values for %d editable keys", scope, len(got), len(keys))
		}
		for k := range keys {
			if _, ok := got[k]; !ok {
				t.Errorf("%s: %s missing", scope, k)
			}
		}
	}
}
