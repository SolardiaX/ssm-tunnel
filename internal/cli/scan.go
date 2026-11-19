package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/core"
	"ssm-tunnel/internal/discovery"
	"ssm-tunnel/internal/paths"
)

func cmdScan(args []string) (int, error) {
	var name string
	apply, all := false, false
	for _, a := range args {
		switch {
		case a == "--apply":
			apply = true
		case a == "--all-regions":
			all = true
		case name == "" && !strings.HasPrefix(a, "-"):
			name = a
		default:
			return ExitUsage, fmt.Errorf("无法识别的参数 %q", a)
		}
	}
	if name == "" {
		return ExitUsage, errors.New("用法：ssmt scan <profile> [--all-regions] [--apply]")
	}
	cfgPath, err := paths.ConfigFile()
	if err != nil {
		return ExitUsage, err
	}
	cfg, err := loadConfig()
	if errors.Is(err, os.ErrNotExist) {
		cfg, err = config.Parse(nil, config.Options{})
	}
	if err != nil {
		return ExitUsage, err
	}
	stateDir, err := paths.StateDir()
	if err != nil {
		return ExitUsage, err
	}
	env, err := core.NewEnv(stateDir)
	if err != nil {
		return ExitUsage, err
	}
	fmt.Println("扫描中…（配置里没写 regions、或者加了 --all-regions 时，会扫描账号里所有已启用的 region）")
	res, err := core.Scan(context.Background(), env, cfg, name, core.ScanOptions{AllRegions: all})
	var ue *core.UsageError
	if errors.As(err, &ue) {
		return ExitUsage, err
	}
	if err != nil {
		return ExitCredentials, err
	}
	for r, e := range res.Failed {
		fmt.Fprintf(os.Stderr, "  %s 扫描失败：%s\n", r, e)
	}
	if res.RegionNote != "" {
		fmt.Fprintln(os.Stderr, "注意："+res.RegionNote)
	}
	printPlan(res.Plan, res.Regions)
	if n := len(res.Skipped); n > 0 {
		fmt.Printf("跳过了 %d 个无权访问的 region（%s）\n", n, strings.Join(res.Skipped, "、"))
	}
	if !res.AllRegions && res.RegionNote == "" {
		fmt.Println("只扫描了配置里写的 regions；新实例开在别的 region 时，加 --all-regions")
	}
	if len(res.Plan.New()) == 0 || !apply {
		if len(res.Plan.New()) > 0 {
			fmt.Println("加 --apply 才会写入 config.yaml（同时把有实例的 region 记进这个 profile 的 regions）")
		}
		return ExitOK, nil
	}
	_, newCfg, n, err := core.Apply(env, cfgPath, res, nil, configOptions())
	if err != nil {
		return ExitUsage, err
	}
	fmt.Printf("已写入 %d 台实例，有实例的 region 已记进 %s 的 regions\n", n, name)
	if newCfg != nil {
		core.RegenSSHConfig(newCfg, terminalHooks(nil))
	}
	return ExitOK, nil
}

func printPlan(p *discovery.Plan, scanned []string) {
	fmt.Printf("扫描了 %s，发现 %d 台实例，其中 %d 台是新的\n", strings.Join(scanned, "、"), len(p.Candidates), len(p.New()))
	for _, c := range p.Candidates {
		inst := c.Instance
		label := inst.Name
		if label == "" {
			label = "-"
		}
		switch {
		case c.Existing != nil:
			fmt.Printf("  = %-14s %s  %-15s %s\n", c.Existing.Name, inst.ID, inst.Region, c.Note)
		case !c.Writable:
			fmt.Printf("  ! %-14s %s  %-15s %s\n", label, inst.ID, inst.Region, c.Note)
		default:
			t := c.Tunnel
			remote := fmt.Sprint(t.RemotePort)
			if t.OSUser != "" {
				remote += " · " + t.OSUser
			}
			line := fmt.Sprintf("  + %-14s %s  %-15s %-22s %-16s %d", t.Name, inst.ID, inst.Region, platform(inst), remote, t.LocalPort)
			if inst.PingStatus != "" && inst.PingStatus != "Online" {
				line += "  " + inst.PingStatus
			}
			fmt.Println(line)
			if c.Note != "" {
				fmt.Printf("      %s\n", c.Note)
			}
		}
	}
	for _, t := range p.Gone {
		fmt.Printf("  - %-14s %s  实例已不存在（配置里保留，需要的话手工删除）\n", t.Name, t.Target)
	}
}

func platform(i discovery.Instance) string {
	s := strings.TrimSpace(i.PlatformName + " " + i.PlatformVer)
	if s == "" {
		s = i.PlatformType
	}
	return s
}
