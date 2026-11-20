package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/discovery"
)

func TestApplyRecordsRegions(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	os.WriteFile(cfgPath, []byte("profiles:\n  - profile: global   # main account\n    tunnels: []\n"), 0o600)
	env := &Env{StateDir: filepath.Join(dir, "state"), Secrets: &Secrets{}}
	inst := func(id, region string) discovery.Instance {
		return discovery.Instance{ID: id, Region: region, Name: id, State: "running", Registered: true,
			PlatformType: "Linux", PlatformName: "Ubuntu"}
	}
	res := &ScanResult{Profile: "global", Regions: []string{"ap-northeast-1", "eu-west-1", "us-west-2"},
		Found: []discovery.Instance{inst("i-0aaaaaaaaaaaaaaa1", "us-west-2"), inst("i-0aaaaaaaaaaaaaaa2", "ap-northeast-1")}}

	// Select only the us-west-2 instance: regions records only us-west-2.
	_, cfg, n, err := Apply(env, cfgPath, res, map[string]bool{"i-0aaaaaaaaaaaaaaa1": true}, config.Options{})
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if got := cfg.Profiles[0].Regions; strings.Join(got, ",") != "us-west-2" {
		t.Fatalf("only regions with tunnels should be recorded: %v", got)
	}
	data, _ := os.ReadFile(cfgPath)
	if !strings.HasPrefix(string(data), "profiles:\n  - profile: global   # main account\n    regions: [us-west-2]\n    tunnels:\n") {
		t.Fatalf("comments must be kept and regions must follow profile directly:\n%s", data)
	}

	// Write another one: ap-northeast-1 is appended, existing order unchanged; eu-west-1 has no instances and is not recorded.
	_, cfg, n, err = Apply(env, cfgPath, res, nil, config.Options{})
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if got := cfg.Profiles[0].Regions; strings.Join(got, ",") != "us-west-2,ap-northeast-1" {
		t.Fatalf("%v", got)
	}
}
