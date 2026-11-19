package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ssm"

	"ssm-tunnel/internal/atomicfile"
	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/discovery"
	"ssm-tunnel/internal/state"
	"ssm-tunnel/internal/tunnel"
)

// ScanResult 是一次实例发现的结果。
type ScanResult struct {
	Profile    string
	Regions    []string          // 实际扫描成功的 region
	Skipped    []string          // 无权访问（SCP 禁掉、opt-in 没开通）、静默跳过的 region
	Failed     map[string]string // 真正失败的 region 及原因
	AllRegions bool              // 这次扫的是账号里所有已启用的 region
	RegionNote string            // 给用户看的说明，比如没有 ec2:DescribeRegions 权限时退回了默认 region
	Found      []discovery.Instance
	Plan       *discovery.Plan
}

// ScanOptions 是扫描的选项。
type ScanOptions struct {
	// AllRegions：配置里写了 regions 也扫描所有已启用的 region（新实例开在别的 region 时用）。
	AllRegions bool
	// Progress 不为 nil 时报告进度，供界面显示"正在扫描 3/18 个 region"（4.3）。
	Progress func(ScanProgress)
	// Verified：调用方刚验证过这个 profile 的凭证（Manager 里有未过期的身份），跳过扫描前的身份检查，省 1～2 秒。
	Verified bool
}

// ScanProgress 是扫描进度。Stage：auth（验证凭证）、regions（列出 region）、scan（逐个 region 扫描）。
type ScanProgress struct {
	Stage  string `json:"stage"`
	Done   int    `json:"done"`
	Total  int    `json:"total"`
	Region string `json:"region,omitempty"`
}

func (o ScanOptions) report(p ScanProgress) {
	if o.Progress != nil {
		o.Progress(p)
	}
}

// CredentialsError 表示 profile 的凭证无效或过期。界面据此提示"需要先登录"并提供登录按钮。
type CredentialsError struct {
	Profile string
	Err     error
}

func (e *CredentialsError) Error() string {
	return fmt.Sprintf("%s 的凭证无效，请先登录：%v", e.Profile, e.Err)
}

func (e *CredentialsError) Unwrap() error { return e.Err }

func configuredRegions(cfg *config.Config, profile string) []string {
	for _, cp := range cfg.Profiles {
		if cp.Name == profile {
			return cp.Regions
		}
	}
	return nil
}

// regionsToScan 决定要扫的 region（4.3）：配置里写了 regions 就用它们；没写或者要求扫全部时，
// 用 ec2:DescribeRegions 列出账号里所有已启用的 region；没有这个权限时退回 profile 的默认 region。
func regionsToScan(ctx context.Context, cfg *config.Config, p auth.Profile, opts ScanOptions) (regions []string, all bool, note string, err error) {
	configured := configuredRegions(cfg, p.Name)
	if len(configured) > 0 && !opts.AllRegions {
		return configured, false, "", nil
	}
	home := p.Region
	if home == "" && len(configured) > 0 {
		home = configured[0]
	}
	if home == "" {
		home = "us-east-1" // 只用来调 DescribeRegions，任何已启用的 region 都可以
	}
	awsCfg, err := auth.LoadConfig(ctx, p.Name, home)
	if err != nil {
		return nil, false, "", err
	}
	list, lerr := discovery.ListRegions(ctx, ec2.NewFromConfig(awsCfg))
	if lerr == nil && len(list) > 0 {
		return list, true, "", nil
	}
	fallback := configured
	if len(fallback) == 0 && p.Region != "" {
		fallback = []string{p.Region}
	}
	if len(fallback) == 0 {
		return nil, false, "", &UsageError{fmt.Errorf("列不出账号里的 region（%v），profile %q 也没有默认 region；请在 config.yaml 里为它写 regions", lerr, p.Name)}
	}
	return fallback, false, fmt.Sprintf("没有 ec2:DescribeRegions 权限，只扫描了 %s；可以授权这个 action，或者在配置的 regions 里写上实例所在的 region",
		strings.Join(fallback, "、")), nil
}

// Scan 扫描 profile 的实例并生成写入计划（只读，不写任何文件）。
func Scan(ctx context.Context, env *Env, cfg *config.Config, profile string, opts ScanOptions) (*ScanResult, error) {
	prof, ok := auth.Find(env.Profiles, profile)
	if !ok {
		return nil, &UsageError{fmt.Errorf("~/.aws/config 里没有 profile %q", profile)}
	}
	if !prof.Allowed {
		return nil, &UsageError{fmt.Errorf("profile %q 不可用：%s", profile, prof.Reason)}
	}
	if !opts.Verified {
		opts.report(ScanProgress{Stage: "auth"})
		if _, err := auth.CheckIdentity(ctx, prof); err != nil {
			return nil, &CredentialsError{Profile: profile, Err: err}
		}
	}
	opts.report(ScanProgress{Stage: "regions"})
	regions, all, note, err := regionsToScan(ctx, cfg, prof, opts)
	if err != nil {
		return nil, err
	}
	done := 0
	opts.report(ScanProgress{Stage: "scan", Total: len(regions)})
	rr := discovery.ScanRegions(ctx, regions, func(r string) (discovery.Clients, error) {
		awsCfg, err := auth.LoadConfig(ctx, profile, r)
		if err != nil {
			return discovery.Clients{}, err
		}
		return discovery.Clients{EC2: ec2.NewFromConfig(awsCfg), SSM: ssm.NewFromConfig(awsCfg)}, nil
	}, func(r string) {
		done++ // ScanRegions 持锁调用，不需要再加锁
		opts.report(ScanProgress{Stage: "scan", Done: done, Total: len(regions), Region: r})
	})
	if opts.Verified && len(rr.Scanned) == 0 && len(rr.Failed) > 0 {
		// 跳过了身份检查而全部失败：多半是凭证刚失效，补查一次，好让界面提示登录而不是报一堆 region 错误。
		if _, err := auth.CheckIdentity(ctx, prof); err != nil {
			return nil, &CredentialsError{Profile: profile, Err: err}
		}
	}
	res := &ScanResult{Profile: profile, Regions: rr.Scanned, Skipped: rr.Skipped, Failed: rr.Failed,
		AllRegions: all, RegionNote: note, Found: rr.Found}
	st, _ := state.Load(env.StateDir)
	plan, err := discovery.Build(cfg, profile, res.Regions, res.Found, st.NameSeq, tunnel.PortFree)
	if err != nil {
		return nil, err
	}
	res.Plan = plan
	return res, nil
}

// Apply 把扫描结果写入配置。selected 为 nil 时写入全部新实例，否则只写入选中的实例 ID。
// 同时把这个 profile 下有隧道的 region 记进它的 regions，以后刷新只扫这些（4.3）。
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
		// 新隧道和 regions 在内存里一起拼好，一次原子写入。
		next, err := config.AppendTunnels(data, res.Profile, add)
		if err != nil {
			return err
		}
		parsed, err := config.Parse(next, config.Options{})
		if err != nil {
			return err
		}
		var used []string
		for _, t := range parsed.Tunnels() {
			if t.Profile == res.Profile {
				used = append(used, t.Region)
			}
		}
		if next, _, err = config.MergeRegions(next, res.Profile, used); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
			return err
		}
		if err := atomicfile.WritePreserving(cfgPath, next, 0o600); err != nil {
			return err
		}
		out, n = next, len(add)
		if plan.NameSeq > st.NameSeq {
			st.NameSeq = plan.NameSeq
			st.Save(env.StateDir)
		}
		newCfg, err = config.Parse(out, opts)
		return err
	})
	return out, newCfg, n, err
}
