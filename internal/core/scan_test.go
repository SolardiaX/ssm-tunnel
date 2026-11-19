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
	os.WriteFile(cfgPath, []byte("profiles:\n  - profile: global   # 主账号\n    tunnels: []\n"), 0o600)
	env := &Env{StateDir: filepath.Join(dir, "state"), Secrets: &Secrets{}}
	inst := func(id, region string) discovery.Instance {
		return discovery.Instance{ID: id, Region: region, Name: id, State: "running", Registered: true,
			PlatformType: "Linux", PlatformName: "Ubuntu"}
	}
	res := &ScanResult{Profile: "global", Regions: []string{"ap-northeast-1", "eu-west-1", "us-west-2"},
		Found: []discovery.Instance{inst("i-0aaaaaaaaaaaaaaa1", "us-west-2"), inst("i-0aaaaaaaaaaaaaaa2", "ap-northeast-1")}}

	// 只勾选 us-west-2 的那台：regions 里只记 us-west-2。
	_, cfg, n, err := Apply(env, cfgPath, res, map[string]bool{"i-0aaaaaaaaaaaaaaa1": true}, config.Options{})
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if got := cfg.Profiles[0].Regions; strings.Join(got, ",") != "us-west-2" {
		t.Fatalf("应只记下有隧道的 region：%v", got)
	}
	data, _ := os.ReadFile(cfgPath)
	if !strings.HasPrefix(string(data), "profiles:\n  - profile: global   # 主账号\n    regions: [us-west-2]\n    tunnels:\n") {
		t.Fatalf("注释要保留，regions 紧跟在 profile 后面：\n%s", data)
	}

	// 再写入另一台：ap-northeast-1 接在后面，已有的顺序不变；没有实例的 eu-west-1 不记。
	_, cfg, n, err = Apply(env, cfgPath, res, nil, config.Options{})
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if got := cfg.Profiles[0].Regions; strings.Join(got, ",") != "us-west-2,ap-northeast-1" {
		t.Fatalf("%v", got)
	}
}
