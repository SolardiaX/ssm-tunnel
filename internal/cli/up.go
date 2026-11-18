package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2instanceconnect"
	"github.com/aws/aws-sdk-go-v2/service/ssm"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/discovery"
	"ssm-tunnel/internal/filelock"
	"ssm-tunnel/internal/netwatch"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/plugin"
	"ssm-tunnel/internal/probe"
	"ssm-tunnel/internal/rdp"
	"ssm-tunnel/internal/session"
	"ssm-tunnel/internal/sshkey"
	"ssm-tunnel/internal/state"
	"ssm-tunnel/internal/tunnel"
)

func cmdUp(args []string) (int, error) {
	var name string
	noIdle, force := false, false
	for _, a := range args {
		switch {
		case a == "--no-idle-timeout":
			noIdle = true
		case a == "--force":
			force = true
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
	if t.SSH != nil && t.SSH.OSUser == "" {
		return ExitUsage, fmt.Errorf("隧道 %s 没有配置 ssh.os_user，推送公钥需要它；请在 config.yaml 里填写", name)
	}
	// 每次 ssmt up 启动时检查一次 ssh_config：纯 CLI 用户不跑 serve 也能拿到最新的片段（4.10.2）。
	regenSSHConfig(cfg)

	pluginPath, err := plugin.Find()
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
	prof, _ := auth.Find(profiles, t.Profile)

	// 第一次 Ctrl-C 优雅退出，第二次强制退出。
	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	// 第 1 步：检查凭证。
	id, err := auth.CheckIdentity(ctx, prof)
	if err != nil {
		return ExitCredentials, fmt.Errorf("%s 的凭证无效，先运行 ssmt login %s：%w", t.Profile, t.Profile, err)
	}
	awsCfg, err := auth.LoadConfig(ctx, t.Profile, t.Region)
	if err != nil {
		return ExitCredentials, err
	}
	ssmc := ssm.NewFromConfig(awsCfg)

	// 第 2 步：PingStatus 预检。它在 region 错误或实例未注册时只会返回含义模糊的 TargetNotConnected。
	ping, err := session.CheckPing(ctx, ssmc, t.Target)
	if err != nil {
		if r := tunnel.Classify(err); r == tunnel.ReasonAccessDenied || r == tunnel.ReasonCredentials {
			return ExitCredentials, fmt.Errorf("查询实例状态失败（%s）：%w", r, err)
		}
		fmt.Fprintln(os.Stderr, "注意：查询实例状态失败，继续尝试连接：", err)
	} else if msg := ping.Explain(t.Region); msg != "" {
		if !force {
			return ExitUnreachable, fmt.Errorf("%s；确定要尝试连接请加 --force", msg)
		}
		fmt.Fprintln(os.Stderr, "注意：", msg, "——按 --force 继续尝试")
	}

	stateDir, err := paths.StateDir()
	if err != nil {
		return ExitUsage, err
	}
	startupCleanup(ctx, stateDir)
	st, _ := state.Load(stateDir)
	if ping != nil && (discovery.Instance{AgentVersion: ping.AgentVersion}).OldAgent() &&
		st.MarkShown("old-agent/"+t.Target, time.Now()) {
		fmt.Println("注意：这台实例的 SSM Agent 版本较旧，同一时间只支持一条连接，多开终端或 RDP 重连可能失败。")
		st.Save(stateDir)
	}
	plan := prepareRDP(t, id, st, stateDir,
		rdp.SessionRunner(ssmc, pluginPath, t.Profile, t.Region, t.Target, t.Name), force)

	opts := tunnel.Options{
		LocalPort:         t.LocalPort,
		IdleTimeout:       t.IdleTimeout,
		StartupGrace:      cfg.Defaults.StartupGrace,
		IdleSessionWindow: cfg.Defaults.IdleSessionWindow,
	}
	if noIdle {
		opts.IdleTimeout = 0
	}
	tunnelID := t.ID().String()
	var proc *plugin.Process
	deps := tunnel.Deps{
		StartSession:     session.Starter(ssmc, t.Region, t.Target, t.RemotePort, t.Name),
		TerminateSession: session.Terminator(ssmc),
		StartPlugin: func(s *tunnel.Session) (tunnel.Proc, error) {
			p, err := plugin.Start(plugin.Spec{Path: pluginPath, Response: s.Response, Region: t.Region,
				Profile: t.Profile, Request: s.Request, Endpoint: s.Endpoint})
			proc = p
			return p, err
		},
		OnSessionID: func(sid string) {
			if sid == "" {
				state.RemovePID(stateDir, tunnelID)
				return
			}
			rec := state.PIDRecord{TunnelID: tunnelID, OwnerPID: os.Getpid(), Profile: t.Profile, Region: t.Region,
				SessionID: sid, StartedAt: time.Now().UTC()}
			if proc != nil {
				rec.PID, rec.PluginPort = proc.PID(), proc.Port()
			}
			// 会话 ID 要落到状态文件：进程被 SIGKILL 时跑不到 TerminateSession，下次启动靠它清理（4.5）。
			if err := state.WritePID(stateDir, rec); err != nil {
				fmt.Fprintln(os.Stderr, "注意：写进程记录失败：", err)
			}
		},
		OnEvent: printEvent,
	}
	if t.SSH != nil {
		push, err := keyPusher(ctx, awsCfg, t, stateDir, cfg.Defaults.SSHKeyRotation)
		if err != nil {
			return ExitUsage, err
		}
		deps.PushKey = push.Ensure
	}

	fmt.Printf("%s  %s  %s · %s (%s)\n", t.Name, t.Target, t.Region, t.Profile, id.Account)
	go func() {
		<-ctx.Done()
		stopSignals() // 再按一次 Ctrl-C 走默认行为：立即退出
		fmt.Println("\n正在断开…（再按一次 Ctrl-C 强制退出）")
	}()
	// 睡眠唤醒、网络变化时探测当前隧道（4.12、4.13）：判定已死就结束它，交给重试重新建立。
	var curMu sync.Mutex
	var cur *tunnel.Tunnel
	prober := &probe.Prober{PluginPort: func() int {
		curMu.Lock()
		defer curMu.Unlock()
		if cur == nil {
			return 0
		}
		return cur.PluginPort()
	}}
	if t.SSH != nil && (ping == nil || !(discovery.Instance{AgentVersion: ping.AgentVersion}).OldAgent()) {
		prober.EndToEnd = probe.SSHBanner
	}
	watcher := &netwatch.Watcher{OnTrigger: func(k netwatch.Kind) {
		curMu.Lock()
		tn := cur
		curMu.Unlock()
		if tn == nil {
			return
		}
		if s, _ := tn.Status(); s != tunnel.StateConnected {
			return
		}
		r := prober.Check(ctx)
		fmt.Printf("%s  %s，检查隧道：%s\n", time.Now().Format("15:04:05"), k, r.Reason)
		if r.Dead {
			tn.Stop(tunnel.ReasonPluginDied)
		}
	}}
	go watcher.Run(ctx)

	connects := 0
	onConnected := func(tn *tunnel.Tunnel) {
		curMu.Lock()
		cur = tn
		curMu.Unlock()
		connects++
		if connects == 1 && plan != nil {
			// 第 6 步：隧道已经可用，在后台下发凭据，失败只降级提示（4.5、4.11）。
			go plan.provision(ctx, stateDir)
		}
		if connects > 1 {
			fmt.Printf("%s  已重新连接 · plugin 端口 %d\n", time.Now().Format("15:04:05"), proc.Port())
			return
		}
		fmt.Printf("监听 127.0.0.1:%d 和 [::1]:%d · plugin 端口 %d\n", t.LocalPort, t.LocalPort, proc.Port())
		if t.SSH != nil {
			fmt.Printf("可以连接：ssh %s（需要 Include），或 ssh -p %d %s@127.0.0.1\n", t.Name, t.LocalPort, t.SSH.OSUser)
		}
		fmt.Println("等待连接…（Ctrl-C 断开）")
	}
	onRetry := func(e tunnel.RetryEvent) {
		fmt.Printf("%s  %d 秒后重试（第 %d/%d 次）\n", time.Now().Format("15:04:05"),
			int(e.Delay.Round(time.Second).Seconds()), e.Attempt, tunnel.MaxRetries)
	}
	r, err := tunnel.DefaultRetry().Run(ctx, func() *tunnel.Tunnel { return tunnel.New(opts, deps) }, onConnected, onRetry)
	if plan != nil && connects > 0 {
		// 优雅退出会等这一步完成（带超时）；强制退出不保证（4.11）。空闲断开也照样执行。
		plan.finish()
	}
	if r == tunnel.ReasonUserStop {
		return ExitOK, nil
	}
	return exitFor(r), err
}

// keyPusher 为 SSH 隧道准备公钥推送。app 管理的密钥不存在时生成一把（取共享状态锁）。
func keyPusher(ctx context.Context, awsCfg awsConfig, t *config.Tunnel, stateDir string, rotateEvery time.Duration) (*sshkey.Pusher, error) {
	p := &sshkey.Pusher{API: ec2instanceconnect.NewFromConfig(awsCfg), Target: t.Target, OSUser: t.SSH.OSUser}
	if t.SSH.PublicKey != "" {
		_, warns, err := sshkey.LoadUserKey(t.SSH.PublicKey)
		if err != nil {
			return nil, err
		}
		for _, w := range warns {
			fmt.Fprintln(os.Stderr, "注意：", w)
		}
		p.Source = sshkey.UserKey(t.SSH.PublicKey)
		return p, nil
	}
	dir, err := paths.SSHDir()
	if err != nil {
		return nil, err
	}
	store := &sshkey.Store{Dir: dir}
	if _, err := store.Load(); errors.Is(err, fs.ErrNotExist) {
		lctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		lock, err := filelock.Acquire(lctx, filepath.Join(stateDir, filelock.FileName))
		if err != nil {
			return nil, err
		}
		k, created, err := store.Ensure(keyComment())
		lock.Release()
		if err != nil {
			return nil, err
		}
		if created {
			fmt.Printf("已生成 app 管理的 SSH 密钥 %s（%s）\n", paths.ManagedKeyDisplay, k.Fingerprint)
			recordKey(stateDir, k)
		}
	} else if err != nil {
		return nil, err
	} else {
		maybeAutoRotate(store, rotateEvery)
	}
	p.Source = store.Use
	return p, nil
}

func printEvent(e tunnel.Event) {
	ts := time.Now().Format("15:04:05")
	switch e.Kind {
	case tunnel.EventKeyPushed:
		fmt.Printf("%s  新连接 · 已推送公钥 %s\n", ts, e.Fingerprint)
	case tunnel.EventKeyPushFailed:
		fmt.Printf("%s  公钥推送失败，已关闭这个连接：%v\n", ts, e.Err)
	case tunnel.EventConnClosed:
		fmt.Printf("%s  连接关闭 · 当前 %d 个连接\n", ts, e.Active)
	case tunnel.EventDialFailed:
		fmt.Printf("%s  连不上 plugin 的端口：%v\n", ts, e.Err)
	case tunnel.EventSessionChanged:
		fmt.Printf("%s  plugin 重建了会话 %s\n", ts, e.SessionID)
	case tunnel.EventStopped:
		msg := e.Reason.String()
		if e.Err != nil && !strings.Contains(e.Err.Error(), msg) {
			msg += "：" + e.Err.Error()
		}
		if msg != "" {
			fmt.Printf("%s  %s\n", ts, msg)
		}
	}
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

type awsConfig = aws.Config

// startupCleanup 清理上次崩溃或被强杀后留下的 plugin 进程和 AWS 侧会话（4.5）。失败不影响启动。
func startupCleanup(ctx context.Context, stateDir string) {
	term := func(ctx context.Context, profile, region, id string) error {
		if profile == "" || region == "" {
			return errors.New("记录里没有 profile 或 region")
		}
		c, err := auth.LoadConfig(ctx, profile, region)
		if err != nil {
			return err
		}
		return session.Terminator(ssm.NewFromConfig(c))(ctx, id)
	}
	res, err := session.Cleanup(ctx, stateDir, selfName(), term)
	if err != nil {
		fmt.Fprintln(os.Stderr, "注意：启动清理失败：", err)
		return
	}
	if n := len(res.KilledPlugins); n > 0 {
		fmt.Printf("已结束 %d 个上次残留的 session-manager-plugin 进程\n", n)
	}
	if n := len(res.Terminated); n > 0 {
		fmt.Printf("已结束 %d 个上次残留的 AWS 会话\n", n)
	}
	for _, k := range res.Kept {
		fmt.Fprintln(os.Stderr, "注意：残留会话暂时清理不了，留到下次：", k)
	}
}
