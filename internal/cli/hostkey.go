package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ssm-tunnel/internal/filelock"
	"ssm-tunnel/internal/knownhosts"
	"ssm-tunnel/internal/paths"
)

const hostkeyUsage = "用法：ssmt hostkey forget <name> | --all [--yes] | --stale"

func cmdHostkey(args []string) (int, error) {
	if len(args) == 0 || args[0] != "forget" {
		return ExitUsage, errors.New(hostkeyUsage)
	}
	var name string
	all, stale, yes := false, false, false
	for _, a := range args[1:] {
		switch {
		case a == "--all":
			all = true
		case a == "--stale":
			stale = true
		case a == "--yes" || a == "-y":
			yes = true
		case name == "" && !strings.HasPrefix(a, "-"):
			name = a
		default:
			return ExitUsage, fmt.Errorf("无法识别的参数 %q\n%s", a, hostkeyUsage)
		}
	}
	modes := 0
	for _, b := range []bool{name != "", all, stale} {
		if b {
			modes++
		}
	}
	if modes != 1 {
		return ExitUsage, errors.New(hostkeyUsage)
	}
	if stale {
		return ExitUsage, errors.New("`ssmt hostkey forget --stale` 需要实例发现的结果，尚未实现")
	}

	cfg, err := loadConfig()
	if err != nil {
		return ExitUsage, err
	}
	var ids []string
	if name != "" {
		t, ok := cfg.TunnelByName(name)
		if !ok {
			return ExitUsage, fmt.Errorf("配置里没有名为 %q 的隧道", name)
		}
		ids = []string{t.Target}
	} else {
		seen := map[string]bool{}
		for _, t := range cfg.Tunnels() {
			if !seen[t.Target] {
				seen[t.Target] = true
				ids = append(ids, t.Target)
			}
		}
	}
	khPath, err := paths.KnownHosts()
	if err != nil {
		return ExitUsage, err
	}

	if all {
		data, err := os.ReadFile(khPath)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return ExitUsage, err
		}
		preview, err := knownhosts.Prepare(data, ids)
		if err != nil {
			return ExitUsage, err
		}
		if len(preview.Remove) == 0 {
			fmt.Printf("%s 里没有配置中实例的记录，无需清理\n", khPath)
			return ExitOK, nil
		}
		fmt.Printf("将从 %s 删除以下 %d 条记录：\n", khPath, len(preview.Remove))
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

	stateDir, err := paths.StateDir()
	if err != nil {
		return ExitUsage, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	lock, err := filelock.Acquire(ctx, filepath.Join(stateDir, filelock.FileName))
	if err != nil {
		return ExitUsage, err
	}
	defer lock.Release()

	plan, err := knownhosts.Forget(khPath, ids)
	if err != nil {
		return ExitUsage, err
	}
	if len(plan.Remove) == 0 {
		fmt.Println("没有需要删除的记录")
	} else {
		fmt.Printf("已删除 %d 条记录，原文件备份在 %s\n", len(plan.Remove), khPath+knownhosts.BackupSuffix)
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
