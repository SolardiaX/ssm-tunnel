package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/ssm"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/plugin"
	"ssm-tunnel/internal/rdp"
	"ssm-tunnel/internal/state"
	"ssm-tunnel/internal/tunnel"
)

func cmdRDP(args []string) (int, error) {
	if len(args) < 2 || args[0] != "forget" {
		return ExitUsage, errors.New("用法：ssmt rdp forget <name> [--yes]")
	}
	name, yes := "", false
	for _, a := range args[1:] {
		switch {
		case a == "--yes" || a == "-y":
			yes = true
		case name == "" && !strings.HasPrefix(a, "-"):
			name = a
		default:
			return ExitUsage, fmt.Errorf("无法识别的参数 %q", a)
		}
	}
	cfg, err := loadConfig()
	if err != nil {
		return ExitUsage, err
	}
	t, ok := cfg.TunnelByName(name)
	if !ok {
		return ExitUsage, fmt.Errorf("配置里没有名为 %q 的隧道", name)
	}
	if t.RemotePort != 3389 && t.RDP == nil {
		return ExitUsage, fmt.Errorf("%s 不是 Windows 隧道", name)
	}
	pluginPath, err := plugin.Find()
	if err != nil {
		return ExitUsage, err
	}
	ctx := context.Background()
	awsCfg, err := auth.LoadConfig(ctx, t.Profile, t.Region)
	if err != nil {
		return ExitCredentials, err
	}
	run := rdp.SessionRunner(ssm.NewFromConfig(awsCfg), pluginPath, t.Profile, t.Region, t.Target, t.Name)
	users, err := rdp.List(ctx, run)
	if err != nil {
		return exitFor(tunnel.Classify(err)), fmt.Errorf("列出实例上的 ssmt- 账号失败：%w", err)
	}
	if len(users) == 0 {
		fmt.Printf("%s 上没有 ssmt- 账号\n", t.Target)
		return ExitOK, nil
	}
	fmt.Printf("将删除 %s 上的以下账号（只删 ssmt- 前缀的账号）：\n", t.Target)
	for _, u := range users {
		fmt.Println("  " + u)
	}
	// 删除账号是破坏性操作，每次都要确认（4.11）。
	if !yes {
		ok, err := confirm("确认删除？[y/N] ")
		if err != nil {
			return ExitUsage, err
		}
		if !ok {
			fmt.Println("已取消")
			return ExitOK, nil
		}
	}
	deleted, err := rdp.Delete(ctx, run, users)
	if err != nil {
		return ExitSession, err
	}
	fmt.Printf("已删除 %d 个账号\n", len(deleted))
	stateDir, _ := paths.StateDir()
	st, _ := state.Load(stateDir)
	delete(st.RDPConfirmed, t.ID().String())
	st.Save(stateDir)
	return ExitOK, nil
}
