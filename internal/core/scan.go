package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ssm"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/discovery"
	"ssm-tunnel/internal/state"
	"ssm-tunnel/internal/tunnel"
)

// ScanResult 是一次实例发现的结果。
type ScanResult struct {
	Profile string
	Regions []string // 实际扫描成功的 region
	Failed  map[string]string
	Found   []discovery.Instance
	Plan    *discovery.Plan
}

// Regions 返回扫描 profile 时要用的 region：配置里的 regions，没有就用 profile 的默认 region（4.3）。
func Regions(cfg *config.Config, p auth.Profile) []string {
	for _, cp := range cfg.Profiles {
		if cp.Name == p.Name && len(cp.Regions) > 0 {
			return cp.Regions
		}
	}
	if p.Region != "" {
		return []string{p.Region}
	}
	return nil
}

// Scan 扫描 profile 下各 region 的实例并生成写入计划（只读，不写任何文件）。
func Scan(ctx context.Context, env *Env, cfg *config.Config, profile string) (*ScanResult, error) {
	prof, ok := auth.Find(env.Profiles, profile)
	if !ok {
		return nil, &UsageError{fmt.Errorf("~/.aws/config 里没有 profile %q", profile)}
	}
	regions := Regions(cfg, prof)
	if len(regions) == 0 {
		return nil, &UsageError{fmt.Errorf("profile %q 没有默认 region，请在 config.yaml 里为它写 regions", profile)}
	}
	if _, err := auth.CheckIdentity(ctx, prof); err != nil {
		return nil, fmt.Errorf("%s 的凭证无效，请重新登录：%w", profile, err)
	}
	res := &ScanResult{Profile: profile, Failed: map[string]string{}}
	for _, r := range regions {
		awsCfg, err := auth.LoadConfig(ctx, profile, r)
		if err != nil {
			return nil, err
		}
		insts, err := discovery.ScanRegion(ctx, discovery.Clients{EC2: ec2.NewFromConfig(awsCfg), SSM: ssm.NewFromConfig(awsCfg)}, r)
		if err != nil {
			res.Failed[r] = err.Error()
			continue
		}
		res.Found = append(res.Found, insts...)
		res.Regions = append(res.Regions, r)
	}
	st, _ := state.Load(env.StateDir)
	plan, err := discovery.Build(cfg, profile, res.Regions, res.Found, st.NameSeq, tunnel.PortFree)
	if err != nil {
		return nil, err
	}
	res.Plan = plan
	return res, nil
}

// Apply 把扫描结果写入配置。selected 为 nil 时写入全部新实例，否则只写入选中的实例 ID。
// 在共享状态锁内重新读配置、重新生成计划：扫描期间配置可能被改过（4.9）。返回写入的内容和新配置。
func Apply(env *Env, cfgPath string, res *ScanResult, selected map[string]bool, opts config.Options) ([]byte, *config.Config, int, error) {
	var out []byte
	var newCfg *config.Config
	var n int
	err := WithStateLock(env.StateDir, func() error {
		data, err := os.ReadFile(cfgPath)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		cfg, err := config.Parse(data, opts)
		if err != nil {
			return err
		}
		st, _ := state.Load(env.StateDir)
		plan, err := discovery.Build(cfg, res.Profile, res.Regions, res.Found, st.NameSeq, tunnel.PortFree)
		if err != nil {
			return err
		}
		var add []config.NewTunnel
		for _, t := range plan.New() {
			if selected == nil || selected[t.Target] {
				add = append(add, t)
			}
		}
		if len(add) == 0 {
			return nil
		}
		if out, err = config.AppendToFile(cfgPath, res.Profile, add); err != nil {
			return err
		}
		n = len(add)
		if plan.NameSeq > st.NameSeq {
			st.NameSeq = plan.NameSeq
			st.Save(env.StateDir)
		}
		newCfg, err = config.Parse(out, opts)
		return err
	})
	return out, newCfg, n, err
}
