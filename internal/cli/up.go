package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/core"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/tunnel"
)

// terminalHooks 把 core 的事件打印到终端，确认在终端里问，RDP 密码直接显示（CLI 阶段，4.11）。
func terminalHooks(t *config.Tunnel) core.Hooks {
	var once sync.Once
	return core.Hooks{
		Emit: func(e core.Event) {
			if e.Status != nil {
				if e.Status.State == "connected" && t != nil {
					once.Do(func() {
						if t.SSH != nil {
							fmt.Printf("可以连接：ssh %s（需要 Include），或 ssh -p %d %s@127.0.0.1\n", t.Name, t.LocalPort, t.SSH.OSUser)
						}
						fmt.Println("等待连接…（Ctrl-C 断开）")
					})
				}
				return
			}
			ts := time.Now().Format("15:04:05")
			switch e.Level {
			case core.Warn:
				fmt.Fprintf(os.Stderr, "%s  注意：%s\n", ts, e.Text)
			case core.Error:
				fmt.Fprintf(os.Stderr, "%s  %s\n", ts, e.Text)
			default:
				fmt.Printf("%s  %s\n", ts, e.Text)
			}
		},
		Confirm: func(_ context.Context, c core.Confirmation) bool {
			fmt.Printf("\n%s\n%s\n", c.Title, c.Body)
			ok, err := confirm("确认？[y/N] ")
			if err != nil {
				fmt.Fprintln(os.Stderr, "注意：", err)
			}
			return ok
		},
		ShowSecret: func(_, user, pw string) {
			// CLI 阶段不用剪贴板：密码只在 ssmt up 的前台输出里出现一次（4.11、5.5）。
			fmt.Printf("  RDP 用户名  %s\n  RDP 密码    %s\n  断开时密码会自动失效；不要让 RDP 客户端记住它\n", user, pw)
		},
	}
}

func cmdUp(args []string) (int, error) {
	var name string
	var opts core.ConnectOptions
	for _, a := range args {
		switch {
		case a == "--no-idle-timeout":
			opts.NoIdleTimeout = true
		case a == "--force":
			opts.Force = true
		case name == "" && !strings.HasPrefix(a, "-"):
			name = a
		default:
			return ExitUsage, fmt.Errorf("无法识别的参数 %q", a)
		}
	}
	if name == "" {
		return ExitUsage, errors.New("用法：ssmt up <name> [--no-idle-timeout] [--force]")
	}
	cfg, err := loadConfig()
	if err != nil {
		return ExitUsage, err
	}
	t, ok := cfg.TunnelByName(name)
	if !ok {
		return ExitUsage, fmt.Errorf("配置里没有名为 %q 的隧道", name)
	}
	stateDir, err := paths.StateDir()
	if err != nil {
		return ExitUsage, err
	}
	env, err := core.NewEnv(stateDir)
	if err != nil {
		return ExitUsage, err
	}
	log, closeLog := core.OpenLog("up-" + t.Name)
	defer closeLog()
	env.Log = log
	log.Info("ssmt up 启动", "tunnel", t.Name, "target", t.Target, "region", t.Region, "profile", t.Profile, "pid", os.Getpid())
	h := core.WithLog(terminalHooks(t), log)
	// 每次 ssmt up 启动时检查一次 ssh_config：纯 CLI 用户不跑 serve 也能拿到最新的片段（4.10.2）。
	core.RegenSSHConfig(cfg, h)

	// 第一次 Ctrl-C 优雅退出，第二次强制退出。
	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	finished := make(chan struct{})
	defer close(finished)
	go func() {
		select {
		case <-ctx.Done():
			stopSignals() // 再按一次 Ctrl-C 走默认行为：立即退出
			fmt.Println("\n正在断开…（再按一次 Ctrl-C 强制退出）")
		case <-finished: // 隧道自己结束了（比如空闲断开），不是用户按了 Ctrl-C
		}
	}()

	fmt.Println(t.Name)
	r, err := core.Connect(ctx, env, cfg, t, opts, h)
	var ue *core.UsageError
	var nf *core.NeedsForce
	switch {
	case errors.As(err, &ue):
		return ExitUsage, err
	case errors.As(err, &nf):
		return ExitUnreachable, fmt.Errorf("%s；确定要尝试连接请加 --force", nf.Msg)
	case r == tunnel.ReasonUserStop:
		return ExitOK, nil
	case r.IsError():
		return exitFor(r), errors.New("") // 原因已经打印过了
	}
	return exitFor(r), nil
}

// exitFor 把结束原因映射到退出码（5.5）。空闲断开或服务端断开也以非 0 退出。
func exitFor(r tunnel.Reason) int {
	switch r {
	case tunnel.ReasonNone, tunnel.ReasonUserStop, tunnel.ReasonShutdown:
		return ExitOK
	case tunnel.ReasonCredentials, tunnel.ReasonAccessDenied:
		return ExitCredentials
	case tunnel.ReasonTargetNotConnected:
		return ExitUnreachable
	case tunnel.ReasonPortInUse:
		return ExitUsage
	}
	return ExitSession
}
