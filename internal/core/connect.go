package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/ssm"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/discovery"
	"ssm-tunnel/internal/netwatch"
	"ssm-tunnel/internal/plugin"
	"ssm-tunnel/internal/probe"
	"ssm-tunnel/internal/rdp"
	"ssm-tunnel/internal/session"
	"ssm-tunnel/internal/state"
	"ssm-tunnel/internal/tunnel"
)

// Env 是进程级的环境。
type Env struct {
	StateDir   string
	PluginPath string
	Profiles   []auth.Profile
	Secrets    *Secrets
	// Log 是 core 的日志（转发层、清理等内部事件）。为 nil 时丢弃。
	Log *slog.Logger
}

// NewEnv 查找 plugin、读取 profile。
func NewEnv(stateDir string) (*Env, error) {
	pluginPath, err := plugin.Find()
	if err != nil {
		return nil, err
	}
	files, err := auth.DefaultFiles()
	if err != nil {
		return nil, err
	}
	profiles, err := auth.LoadProfiles(files)
	if err != nil {
		return nil, err
	}
	return &Env{StateDir: stateDir, PluginPath: pluginPath, Profiles: profiles, Secrets: &Secrets{}}, nil
}

// ConnectOptions 是一次连接的选项。
type ConnectOptions struct {
	NoIdleTimeout bool
	// Force：PingStatus 不是 Online、或者之前记住了 RDP 的 AccessDenied 时仍然尝试（4.5、4.11）。
	Force bool
}

// UsageError 表示配置或参数错误（不是连接失败）。
type UsageError struct{ Err error }

func (e *UsageError) Error() string { return e.Err.Error() }
func (e *UsageError) Unwrap() error { return e.Err }

// NeedsForce 表示预检没通过，用户确认后可以加 Force 重试。
type NeedsForce struct{ Msg string }

func (e *NeedsForce) Error() string { return e.Msg }

// Connect 建立一条隧道并一直运行到它结束（4.5 的完整流程）：凭证 → PingStatus 预检 → 启动清理 →
// 双栈监听 → StartSession → plugin → 接受连接；可重试的失败自动重建；睡眠唤醒、网络变化时探测存活。
// 阻塞直到隧道以不可重试的原因结束，或 ctx 取消（ReasonUserStop）。
func Connect(ctx context.Context, env *Env, cfg *config.Config, t *config.Tunnel, opts ConnectOptions, h Hooks) (tunnel.Reason, error) {
	tid := t.ID().String()
	status := TunnelStatus{ID: tid, Name: t.Name, LocalPort: t.LocalPort, State: "connecting"}
	var statusMu sync.Mutex
	publish := func(mut func(*TunnelStatus)) {
		statusMu.Lock()
		mut(&status)
		s := status
		statusMu.Unlock()
		h.emit(Event{Tunnel: t.Name, Status: &s})
	}
	say := func(lv Level, notify bool, format string, a ...any) {
		h.emit(Event{Tunnel: t.Name, Level: lv, Notify: notify, Text: fmt.Sprintf(format, a...)})
	}
	fail := func(r tunnel.Reason, err error) (tunnel.Reason, error) {
		publish(func(s *TunnelStatus) {
			s.State, s.Reason, s.LastError = stateFor(r), r.String(), err.Error()
		})
		var nf *NeedsForce
		if !errors.As(err, &nf) { // NeedsForce 由调用方决定怎么提示（CLI 提示 --force，界面提供"仍然尝试连接"）
			e := Event{Tunnel: t.Name, Level: Error, Notify: true, Text: err.Error()}
			if r == tunnel.ReasonCredentials {
				e.Action = "login" // 通知里带上"重新登录"按钮（5.4）
			}
			h.emit(e)
		}
		return r, err
	}
	publish(func(*TunnelStatus) {})

	if t.SSH != nil && t.SSH.OSUser == "" {
		return fail(tunnel.ReasonNone, &UsageError{fmt.Errorf("隧道 %s 没有配置 ssh.os_user，推送公钥需要它；请在 config.yaml 里填写", t.Name)})
	}
	prof, ok := auth.Find(env.Profiles, t.Profile)
	if !ok {
		return fail(tunnel.ReasonNone, &UsageError{fmt.Errorf("~/.aws/config 里没有 profile %q", t.Profile)})
	}

	// 第 1 步：检查凭证。
	id, err := auth.CheckIdentity(ctx, prof)
	if err != nil {
		return fail(tunnel.ReasonCredentials, fmt.Errorf("%s 的凭证无效，请重新登录：%w", t.Profile, err))
	}
	if h.OnIdentity != nil {
		h.OnIdentity(t.Profile, id)
	}
	awsCfg, err := auth.LoadConfig(ctx, t.Profile, t.Region)
	if err != nil {
		return fail(tunnel.ReasonCredentials, err)
	}
	ssmc := ssm.NewFromConfig(awsCfg)

	// 第 2 步：PingStatus 预检。它在 region 错误或实例未注册时只会返回含义模糊的 TargetNotConnected。
	ping, err := session.CheckPing(ctx, ssmc, t.Target)
	if err != nil {
		if r := tunnel.Classify(err); r == tunnel.ReasonAccessDenied || r == tunnel.ReasonCredentials {
			return fail(r, fmt.Errorf("查询实例状态失败：%w", err))
		}
		say(Warn, false, "查询实例状态失败，继续尝试连接：%v", err)
	} else if msg := ping.Explain(t.Region); msg != "" {
		// 只是提前给出更清楚的提示，不是保证：提供"仍然尝试连接"，不能把用户堵死。
		if !opts.Force {
			return fail(tunnel.ReasonTargetNotConnected, &NeedsForce{msg})
		}
		say(Warn, false, "%s——仍然尝试连接", msg)
	}
	oldAgent := ping != nil && (discovery.Instance{AgentVersion: ping.AgentVersion}).OldAgent()

	StartupCleanup(ctx, env.StateDir, h)
	st, _ := state.Load(env.StateDir)
	if oldAgent && st.MarkShown("old-agent/"+t.Target, time.Now()) {
		say(Warn, true, "这台实例的 SSM Agent 版本较旧，同一时间只支持一条连接，多开终端或 RDP 重连可能失败")
		st.Save(env.StateDir)
	}
	plan := prepareRDP(ctx, t, id, st, env.StateDir,
		rdp.SessionRunner(ssmc, env.PluginPath, t.Profile, t.Region, t.Target, t.Name), opts.Force, h)

	topts := tunnel.Options{
		LocalPort:         t.LocalPort,
		IdleTimeout:       t.IdleTimeout,
		StartupGrace:      cfg.Defaults.StartupGrace,
		IdleSessionWindow: cfg.Defaults.IdleSessionWindow,
	}
	if opts.NoIdleTimeout {
		topts.IdleTimeout = 0
	}
	var procMu sync.Mutex
	var proc *plugin.Process
	currentProc := func() *plugin.Process { procMu.Lock(); defer procMu.Unlock(); return proc }
	deps := tunnel.Deps{
		StartSession:     session.Starter(ssmc, t.Region, t.Target, t.RemotePort, t.Name),
		TerminateSession: session.Terminator(ssmc),
		StartPlugin: func(s *tunnel.Session) (tunnel.Proc, error) {
			p, err := plugin.Start(plugin.Spec{Path: env.PluginPath, Response: s.Response, Region: t.Region,
				Profile: t.Profile, Request: s.Request, Endpoint: s.Endpoint})
			procMu.Lock()
			proc = p
			procMu.Unlock()
			return p, err
		},
		OnSessionID: func(sid string) {
			if sid == "" {
				state.RemovePID(env.StateDir, tid)
				return
			}
			rec := state.PIDRecord{TunnelID: tid, OwnerPID: os.Getpid(), Profile: t.Profile, Region: t.Region,
				SessionID: sid, StartedAt: time.Now().UTC()}
			if p := currentProc(); p != nil {
				rec.PID, rec.PluginPort = p.PID(), p.Port()
			}
			// 会话 ID 要落到状态文件：进程被 SIGKILL 时跑不到 TerminateSession，下次启动靠它清理（4.5）。
			if err := state.WritePID(env.StateDir, rec); err != nil {
				say(Warn, false, "写进程记录失败：%v", err)
			}
		},
		OnEvent: func(e tunnel.Event) { tunnelEvent(e, say, publish) },
		Log:     env.Log,
	}
	if t.SSH != nil {
		push, err := keyPusher(awsCfg, t, env.StateDir, cfg.Defaults.SSHKeyRotation, h)
		if err != nil {
			return fail(tunnel.ReasonNone, &UsageError{err})
		}
		deps.PushKey = push.Ensure
	}

	say(Info, false, "%s  %s · %s (%s)", t.Target, t.Region, t.Profile, id.Account)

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
	if t.SSH != nil && !oldAgent {
		prober.EndToEnd = probe.SSHBanner
	}
	wctx, stopWatch := context.WithCancel(ctx)
	defer stopWatch()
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
		r := prober.Check(wctx)
		say(Info, false, "%s，检查隧道：%s", k, r.Reason)
		if r.Dead {
			tn.Stop(tunnel.ReasonPluginDied)
		}
	}}
	go watcher.Run(wctx)

	connects := 0
	onConnected := func(tn *tunnel.Tunnel) {
		curMu.Lock()
		cur = tn
		curMu.Unlock()
		connects++
		port := tn.PluginPort()
		if connects > 1 {
			say(Info, false, "已重新连接 · plugin 端口 %d", port)
		} else {
			say(Info, false, "监听 127.0.0.1:%d 和 [::1]:%d · plugin 端口 %d", t.LocalPort, t.LocalPort, port)
		}
		publish(func(s *TunnelStatus) { s.State, s.PluginPort, s.Reason, s.LastError = "connected", port, "", "" })
		if connects > 1 {
			return
		}
		if plan != nil {
			// 第 6 步：隧道已经可用，在后台下发凭据，失败只降级提示（4.5、4.11）。
			go plan.provision(ctx, env, tid, h, publish)
		}
	}
	onRetry := func(e tunnel.RetryEvent) {
		publish(func(s *TunnelStatus) { s.State, s.Reason = "retrying", e.Reason.String() })
		say(Warn, false, "%s，%d 秒后重试（第 %d/%d 次）", e.Reason, int(e.Delay.Round(time.Second).Seconds()), e.Attempt, tunnel.MaxRetries)
	}
	r, err := tunnel.DefaultRetry().Run(ctx, func() *tunnel.Tunnel { return tunnel.New(topts, deps) }, onConnected, onRetry)
	stopWatch()
	env.Secrets.clear(tid)
	if plan != nil && connects > 0 {
		// 优雅退出会等这一步完成（带超时）；强制退出不保证（4.11）。空闲断开也照样执行。
		plan.finish(h)
	}
	publish(func(s *TunnelStatus) {
		s.State, s.Active, s.PluginPort, s.RDPReady = stateFor(r), 0, 0, false
		s.Reason = r.String()
		if err != nil {
			s.LastError = err.Error()
		}
	})
	if r.IsError() {
		say(Error, true, "%s", errText(r, err))
	} else if r != tunnel.ReasonUserStop && r != tunnel.ReasonShutdown {
		// 本地空闲断开是用户预期内的，默认不发通知（notify_on_idle）；服务端空闲断开往往出乎意料
		// （比如 idle_timeout 设为 0 也挡不住），总是通知并提示可以调大服务端超时（4.7）。
		notify := r == tunnel.ReasonServerIdle || (r == tunnel.ReasonIdle && cfg.Defaults.NotifyOnIdle)
		say(Info, notify, "%s", r)
	}
	return r, err
}

func errText(r tunnel.Reason, err error) string {
	msg := r.String()
	if err != nil && !strings.Contains(err.Error(), msg) {
		msg += "：" + err.Error()
	}
	return msg
}

// stateFor 把结束原因映射成菜单里的状态（4.4）。本地空闲断开和服务端空闲断开要区分显示（4.7）。
func stateFor(r tunnel.Reason) string {
	switch r {
	case tunnel.ReasonNone, tunnel.ReasonUserStop, tunnel.ReasonShutdown:
		return "disconnected"
	case tunnel.ReasonIdle:
		return "idle"
	case tunnel.ReasonServerIdle:
		return "server_idle"
	case tunnel.ReasonAccessDenied:
		return "no_access"
	}
	return "error"
}

func tunnelEvent(e tunnel.Event, say func(Level, bool, string, ...any), publish func(func(*TunnelStatus))) {
	switch e.Kind {
	case tunnel.EventConnected:
		// 会话 ID 不是秘密：记下来，可以和 CloudTrail 里的 StartSession / TerminateSession 对应。
		say(Info, false, "SSM 会话 %s 已建立", e.SessionID)
	case tunnel.EventKeyPushed:
		say(Info, false, "新连接 · 公钥已就绪 %s（45 秒内的连接复用同一次推送）", e.Fingerprint)
		now := time.Now().Format(time.RFC3339)
		publish(func(s *TunnelStatus) { s.LastKeyPush = now })
	case tunnel.EventKeyPushFailed:
		// 公钥推送失败要单独提示具体原因，不要让用户只看到 Permission denied (publickey)（4.6）。
		say(Error, true, "公钥推送失败，已关闭这个连接：%v", e.Err)
	case tunnel.EventConnOpened:
		publish(func(s *TunnelStatus) { s.Active = e.Active })
	case tunnel.EventConnClosed:
		publish(func(s *TunnelStatus) { s.Active = e.Active })
		say(Info, false, "连接关闭 · 当前 %d 个连接", e.Active)
	case tunnel.EventDialFailed:
		say(Warn, false, "连不上 plugin 的端口：%v", e.Err)
	case tunnel.EventSessionChanged:
		say(Info, false, "plugin 重建了会话 %s", e.SessionID)
	}
}

// StartupCleanup 清理上次崩溃或被强杀后留下的 plugin 进程和 AWS 侧会话（4.5）。失败不影响启动。
func StartupCleanup(ctx context.Context, stateDir string, h Hooks) {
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
	res, err := session.Cleanup(ctx, stateDir, SelfName(), term)
	if err != nil {
		h.emit(Event{Level: Warn, Text: "启动清理失败：" + err.Error()})
		return
	}
	if n := len(res.KilledPlugins); n > 0 {
		h.emit(Event{Text: fmt.Sprintf("已结束 %d 个上次残留的 session-manager-plugin 进程", n)})
	}
	if n := len(res.Terminated); n > 0 {
		h.emit(Event{Text: fmt.Sprintf("已结束 %d 个上次残留的 AWS 会话", n)})
	}
	for _, k := range res.Kept {
		h.emit(Event{Level: Warn, Text: "残留会话暂时清理不了，留到下次：" + k})
	}
}

// SelfName 是当前 ssmt 可执行文件的名字，用来确认进程记录的主人确实是 ssmt（防 pid 复用）。
func SelfName() string {
	exe, err := os.Executable()
	if err != nil {
		return "ssmt"
	}
	return strings.TrimSuffix(filepath.Base(exe), ".exe")
}
