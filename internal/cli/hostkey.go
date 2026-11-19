package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/core"
	"ssm-tunnel/internal/knownhosts"
	"ssm-tunnel/internal/paths"
)

const hostkeyUsage = "用法：ssmt hostkey forget <name> | --all | --stale [--yes]"

func cmdHostkey(args []string) (int, error) {
	if len(args) == 0 || args[0] != "forget" {
		return ExitUsage, errors.New(hostkeyUsage)
	}
	var name string
	var scope core.HostKeyScope
	yes := false
	for _, a := range args[1:] {
		switch {
		case a == "--all" && scope == "":
			scope = core.ScopeAll
		case a == "--stale" && scope == "":
			scope = core.ScopeStale
		case a == "--yes" || a == "-y":
			yes = true
		case name == "" && scope == "" && !strings.HasPrefix(a, "-"):
			name, scope = a, core.ScopeTunnel
		default:
			return ExitUsage, fmt.Errorf("无法识别的参数 %q\n%s", a, hostkeyUsage)
		}
	}
	if scope == "" {
		return ExitUsage, errors.New(hostkeyUsage)
	}
	cfg, err := loadConfig()
	if err != nil {
		return ExitUsage, err
	}
	var t *config.Tunnel
	if scope == core.ScopeTunnel {
		var ok bool
		if t, ok = cfg.TunnelByName(name); !ok {
			return ExitUsage, fmt.Errorf("配置里没有名为 %q 的隧道", name)
		}
	}
	stateDir, err := paths.StateDir()
	if err != nil {
		return ExitUsage, err
	}
	var env *core.Env
	if scope == core.ScopeStale {
		if env, err = core.NewEnv(stateDir); err != nil {
			return ExitUsage, err
		}
	}
	ids, skipped, err := core.HostKeyTargets(context.Background(), env, cfg, scope, t)
	if err != nil {
		return ExitUsage, err
	}
	for p, why := range skipped {
		fmt.Fprintf(os.Stderr, "注意：%s 没能扫描，那里的实例不判定：%s\n", p, why)
	}
	if len(ids) == 0 {
		if len(skipped) > 0 {
			fmt.Printf("没有找到已不存在的实例，但有 %d 处没能扫描（见上面的提示）\n", len(skipped))
			return ExitCredentials, nil
		}
		fmt.Println("配置里的实例都还在，无需清理")
		return ExitOK, nil
	}

	// --all 和 --stale 先列出条目再确认；单台实例（重装系统后）直接删。
	if scope != core.ScopeTunnel {
		preview, path, err := core.HostKeyPreview(ids)
		if err != nil {
			return ExitUsage, err
		}
		if len(preview.Remove) == 0 {
			fmt.Printf("%s 里没有这些实例的记录，无需清理\n", path)
			return ExitOK, nil
		}
		fmt.Printf("将从 %s 删除以下 %d 条记录：\n", path, len(preview.Remove))
		for _, e := range preview.Remove {
			fmt.Printf("  第 %d 行  %s  %s\n", e.Line, e.Host, e.KeyType)
		}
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
	}
	plan, path, err := core.HostKeyForget(stateDir, ids)
	if err != nil {
		return ExitUsage, err
	}
	if len(plan.Remove) == 0 {
		fmt.Println("没有需要删除的记录")
	} else {
		fmt.Printf("已删除 %d 条记录，原文件备份在 %s\n", len(plan.Remove), path+knownhosts.BackupSuffix)
	}
	if plan.Hashed > 0 {
		fmt.Printf("另有 %d 条哈希形式的记录（HashKnownHosts），无法判断是否属于这些实例，需要时请用 ssh-keygen -R 手工处理\n", plan.Hashed)
	}
	return ExitOK, nil
}

// confirm 在终端上询问是/否。标准输入不是终端时拒绝，要求显式传 --yes。
func confirm(prompt string) (bool, error) {
	if fi, err := os.Stdin.Stat(); err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false, errors.New("标准输入不是终端，无法确认；确定要执行请加 --yes")
	}
	fmt.Print(prompt)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		fmt.Println() // 没读到回答（EOF），按取消处理
		return false, nil
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true, nil
	}
	return false, nil
}

// staleTargets 逐个 profile 扫描，返回配置里有、但实例已不存在的实例 ID。凭证无效的 profile 跳过并提示。
func staleTargets(cfg *config.Config) ([]string, int, error) {
	stateDir, err := paths.StateDir()
	if err != nil {
		return nil, 0, err
	}
	env, err := core.NewEnv(stateDir)
	if err != nil {
		return nil, 0, err
	}
	seen := map[string]bool{}
	var ids []string
	skipped := 0
	for _, p := range cfg.Profiles {
		if len(p.Tunnels) == 0 {
			continue
		}
		res, err := core.Scan(context.Background(), env, cfg, p.Name)
		if err != nil {
			fmt.Fprintf(os.Stderr, "注意：跳过 %s：%v\n", p.Name, err)
			skipped++
			continue
		}
		for r, e := range res.Failed {
			fmt.Fprintf(os.Stderr, "注意：%s 的 %s 扫描失败，那里的实例不判定：%s\n", p.Name, r, e)
		}
		for _, t := range res.Plan.Gone {
			if !seen[t.Target] {
				seen[t.Target] = true
				ids = append(ids, t.Target)
				fmt.Printf("  %s（%s）的实例 %s 已不存在\n", t.Name, t.Profile, t.Target)
			}
		}
	}
	return ids, skipped, nil
}
