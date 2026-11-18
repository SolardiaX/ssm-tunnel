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
	apply := false
	for _, a := range args {
		switch {
		case a == "--apply":
			apply = true
		case name == "" && !strings.HasPrefix(a, "-"):
			name = a
		default:
			return ExitUsage, fmt.Errorf("无法识别的参数 %q", a)
		}
	}
	if name == "" {
		return ExitUsage, errors.New("用法：ssmt scan <profile> [--apply]")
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
	res, err := core.Scan(context.Background(), env, cfg, name)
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
	printPlan(res.Plan, res.Regions)
	if len(res.Plan.New()) == 0 || !apply {
		if len(res.Plan.New()) > 0 {
			fmt.Println("加 --apply 才会写入 config.yaml")
		}
		return ExitOK, nil
	}
	_, newCfg, n, err := core.Apply(env, cfgPath, res, nil, configOptions())
	if err != nil {
		return ExitUsage, err
	}
	fmt.Printf("已写入 %d 台实例\n", n)
	if newCfg != nil {
		core.RegenSSHConfig(newCfg, terminalHooks(nil))
	}
	return ExitOK, nil
}

func printPlan(p *discovery.Plan, scanned []string) {
	fmt.Printf("扫描了 %s，发现 %d 台实例，其中 %d 台是新的\n", strings.Join(scanned, "、"), len(p.Candidates), len(p.New()))
	if len(p.Candidates) == 0 {
		// profile 的默认 region 和实例所在 region 经常不一致（4.3）。
		fmt.Printf("只扫描了 %s，可以在配置的 regions 里加入其他 region\n", strings.Join(scanned, "、"))
	}
	for _, c := range p.Candidates {
		inst := c.Instance
		label := inst.Name
		if label == "" {
			label = "-"
		}
		switch {
		case c.Existing != nil:
			fmt.Printf("  = %-14s %s  %s\n", c.Existing.Name, inst.ID, c.Note)
		case !c.Writable:
			fmt.Printf("  ! %-14s %s  %s\n", label, inst.ID, c.Note)
		default:
			t := c.Tunnel
			remote := fmt.Sprint(t.RemotePort)
			if t.OSUser != "" {
				remote += " · " + t.OSUser
			}
			line := fmt.Sprintf("  + %-14s %s  %-22s %-16s %d", t.Name, inst.ID, platform(inst), remote, t.LocalPort)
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
