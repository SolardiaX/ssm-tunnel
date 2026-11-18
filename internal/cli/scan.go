package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ssm"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/core"
	"ssm-tunnel/internal/discovery"
	"ssm-tunnel/internal/filelock"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/state"
	"ssm-tunnel/internal/tunnel"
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
	files, err := auth.DefaultFiles()
	if err != nil {
		return ExitUsage, err
	}
	profiles, err := auth.LoadProfiles(files)
	if err != nil {
		return ExitUsage, err
	}
	prof, ok := auth.Find(profiles, name)
	if !ok {
		return ExitUsage, fmt.Errorf("%s 里没有 profile %q", files.Config, name)
	}

	var regions []string
	for _, p := range cfg.Profiles {
		if p.Name == name {
			regions = p.Regions
		}
	}
	if len(regions) == 0 && prof.Region != "" {
		regions = []string{prof.Region}
	}
	if len(regions) == 0 {
		return ExitUsage, fmt.Errorf("profile %q 没有默认 region，请在 config.yaml 里为它写 regions", name)
	}

	ctx := context.Background()
	if _, err := auth.CheckIdentity(ctx, prof); err != nil {
		return ExitCredentials, fmt.Errorf("%s 的凭证无效，先运行 ssmt login %s：%w", name, name, err)
	}

	fmt.Printf("扫描 %s …\n", strings.Join(regions, ", "))
	var found []discovery.Instance
	var scanned []string
	for _, r := range regions {
		awsCfg, err := auth.LoadConfig(ctx, name, r)
		if err != nil {
			return ExitCredentials, err
		}
		insts, err := discovery.ScanRegion(ctx, discovery.Clients{EC2: ec2.NewFromConfig(awsCfg), SSM: ssm.NewFromConfig(awsCfg)}, r)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  %s 扫描失败：%v\n", r, err)
			continue
		}
		found = append(found, insts...)
		scanned = append(scanned, r)
	}

	stateDir, err := paths.StateDir()
	if err != nil {
		return ExitUsage, err
	}
	st, _ := state.Load(stateDir)
	plan, err := discovery.Build(cfg, name, scanned, found, st.NameSeq, tunnel.PortFree)
	if err != nil {
		return ExitUsage, err
	}
	printPlan(plan, scanned)
	if len(plan.New()) == 0 || !apply {
		if len(plan.New()) > 0 {
			fmt.Println("加 --apply 才会写入 config.yaml")
		}
		return ExitOK, nil
	}

	// 写入前取共享状态锁，并在锁内重新读配置、重新生成计划：扫描期间配置可能被改过（4.9）。
	lockCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	lock, err := filelock.Acquire(lockCtx, filepath.Join(stateDir, filelock.FileName))
	if err != nil {
		return ExitUsage, err
	}
	defer lock.Release()
	if cfg, err = loadConfig(); errors.Is(err, os.ErrNotExist) {
		cfg, err = config.Parse(nil, config.Options{})
	}
	if err != nil {
		return ExitUsage, err
	}
	if plan, err = discovery.Build(cfg, name, scanned, found, st.NameSeq, tunnel.PortFree); err != nil {
		return ExitUsage, err
	}
	out, err := config.AppendToFile(cfgPath, name, plan.New())
	if err != nil {
		return ExitUsage, err
	}
	fmt.Printf("已写入 %d 台实例\n", len(plan.New()))
	if plan.NameSeq > st.NameSeq {
		st.NameSeq = plan.NameSeq
		if err := st.Save(stateDir); err != nil {
			fmt.Fprintln(os.Stderr, "注意：保存状态文件失败：", err)
		}
	}
	if newCfg, err := config.Parse(out, config.Options{}); err == nil {
		core.RegenSSHConfig(newCfg, terminalHooks(nil))
	}
	return ExitOK, nil
}

func printPlan(p *discovery.Plan, scanned []string) {
	newCount := len(p.New())
	fmt.Printf("发现 %d 台实例，其中 %d 台是新的\n", len(p.Candidates), newCount)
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
