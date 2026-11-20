package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"

	"ssm-tunnel/internal/core"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/rpc"
)

// Version 是 ssmt 的版本，构建时用 -ldflags 注入。
var Version = "dev"

var levelName = map[core.Level]string{core.Info: "info", core.Warn: "warn", core.Error: "error"}

// cmdServe 是给界面用的 JSON-RPC 服务（5.4）：stdin/stdout 每行一条消息，stderr 只用于日志。
// 不监听任何 socket；管道关闭时断开所有隧道并退出（core 生命周期跟随界面）。
func cmdServe(args []string) (int, error) {
	if len(args) != 1 || args[0] != "--stdio" {
		return ExitUsage, errors.New("用法：ssmt serve --stdio（给界面用，不面向用户）")
	}
	// 日志写进 LogDir/core.log（按大小轮转、脱敏）；stderr 只留给崩溃信息。
	log, closeLog := core.OpenLog("core")
	defer closeLog()
	cfgPath, err := paths.ConfigFile()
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
	env.Log = log
	log.Info("core 启动", "version", Version, "plugin", env.PluginPath, "pid", os.Getpid())
	defer log.Info("core 退出")

	conn := rpc.NewConn(os.Stdin, os.Stdout, log)
	hooks := core.Hooks{
		Emit: func(e core.Event) {
			switch {
			case e.Status != nil:
				conn.Notify("state.changed", map[string]any{"tunnel": e.Status})
			case e.AccountsChanged:
				conn.Notify("state.changed", map[string]any{"accounts": true})
			case e.Notify:
				conn.Notify("notify", map[string]any{"level": levelName[e.Level], "tunnel": e.Tunnel, "text": e.Text, "action": e.Action})
			default:
				conn.Notify("log", map[string]any{"level": levelName[e.Level], "tunnel": e.Tunnel, "text": e.Text})
			}
		},
		Confirm: func(ctx context.Context, c core.Confirmation) bool {
			var res struct {
				OK bool `json:"ok"`
			}
			if err := conn.Call(ctx, "confirm.request", c, &res); err != nil {
				log.Warn("确认请求失败", "err", err)
				return false
			}
			return res.OK
		},
		// ShowSecret 留空：RDP 密码只留在 core 的内存里，绝不经过 RPC（5.4）。
	}
	m := core.NewManager(env, cfgPath, core.WithLog(hooks, log))
	registerMethods(conn, m)

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go m.Run(ctx)
	go func() {
		// 静默续期上次登录过的 profile：失败只通知，不自动打开浏览器（4.2）。
		for name, err := range m.SilentLogin(ctx) {
			hooks.Emit(core.Event{Level: core.Warn, Notify: true, Action: "login", Text: fmt.Sprintf("%s 需要重新登录：%v", name, err)})
		}
	}()

	served := make(chan error, 1)
	go func() { served <- conn.Serve(ctx) }()
	select {
	case err = <-served: // 界面退出，管道关闭
	case <-ctx.Done():
	}
	m.Shutdown()
	if err != nil {
		return ExitSession, err
	}
	return ExitOK, nil
}

// rpcError 把 core 的错误转成 RPC 错误码。
func rpcError(err error) error {
	var ue *core.UsageError
	if errors.As(err, &ue) {
		return &rpc.Error{Code: rpc.CodeInvalidParams, Message: err.Error()}
	}
	var ce *core.CredentialsError
	if errors.As(err, &ce) {
		return &rpc.Error{Code: rpc.CodeNeedsLogin, Message: err.Error(), Data: map[string]string{"profile": ce.Profile}}
	}
	return err
}

func registerMethods(conn *rpc.Conn, m *core.Manager) {
	var helloed atomic.Bool
	conn.Gate = func(method string) error {
		if method != "hello" && !helloed.Load() {
			return &rpc.Error{Code: rpc.CodeNeedsHello, Message: "先调用 hello 握手"}
		}
		return nil
	}
	type none struct{}
	type byID struct {
		ID string `json:"id"`
	}
	type byProfile struct {
		Profile string `json:"profile"`
	}
	handle := func(method string, f func(ctx context.Context, params json.RawMessage) (any, error)) {
		conn.Handle(method, func(ctx context.Context, p json.RawMessage) (any, error) {
			res, err := f(ctx, p)
			return res, rpcError(err)
		})
	}

	handle("hello", func(_ context.Context, p json.RawMessage) (any, error) {
		var in struct {
			Protocol int    `json:"protocol"`
			Client   string `json:"client"`
		}
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		if in.Protocol != rpc.ProtocolVersion {
			// core 和界面打包在一起，正常情况下版本总是一致的；不一致时拒绝工作并提示重新安装。
			return nil, &rpc.Error{Code: rpc.CodeVersion, Message: fmt.Sprintf(
				"协议版本不一致（界面 %d，core %d），请重新安装", in.Protocol, rpc.ProtocolVersion)}
		}
		helloed.Store(true)
		return map[string]any{"protocol": rpc.ProtocolVersion, "version": Version}, nil
	})
	handle("state.get", func(ctx context.Context, p json.RawMessage) (any, error) {
		if err := rpc.Decode(p, &none{}); err != nil {
			return nil, err
		}
		return map[string]any{"state": m.Snapshot(), "selfCheck": m.Check(ctx)}, nil
	})
	handle("profile.login", func(ctx context.Context, p json.RawMessage) (any, error) {
		var in struct {
			Profile string `json:"profile"`
			Force   bool   `json:"force"`
		}
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		id, err := m.Login(ctx, in.Profile, in.Force)
		if err != nil {
			return nil, err
		}
		return map[string]string{"accountId": id.Account}, nil
	})
	handle("profile.logout", func(_ context.Context, p json.RawMessage) (any, error) {
		var in byProfile
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		m.Logout(in.Profile)
		return none{}, nil
	})
	handle("discovery.scan", func(ctx context.Context, p json.RawMessage) (any, error) {
		var in struct {
			Profile    string `json:"profile"`
			AllRegions bool   `json:"allRegions"`
		}
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		// 扫描要几秒到十几秒（扫全部 region 时）：逐步推送进度，界面立即打开窗口显示（4.3）。
		progress := func(sp core.ScanProgress) {
			conn.Notify("scan.progress", struct {
				Profile string `json:"profile"`
				core.ScanProgress
			}{in.Profile, sp})
		}
		return m.Scan(ctx, in.Profile, core.ScanOptions{AllRegions: in.AllRegions, Progress: progress})
	})
	handle("discovery.apply", func(_ context.Context, p json.RawMessage) (any, error) {
		var in struct {
			ScanID      string   `json:"scanId"`
			InstanceIDs []string `json:"instanceIds"`
		}
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		n, err := m.Apply(in.ScanID, in.InstanceIDs)
		return map[string]int{"written": n}, err
	})
	handle("tunnel.connect", func(_ context.Context, p json.RawMessage) (any, error) {
		var in struct {
			ID            string `json:"id"`
			Force         bool   `json:"force"`
			NoIdleTimeout bool   `json:"noIdleTimeout"`
		}
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		return none{}, m.Connect(in.ID, core.ConnectOptions{Force: in.Force, NoIdleTimeout: in.NoIdleTimeout})
	})
	handle("tunnel.disconnect", func(_ context.Context, p json.RawMessage) (any, error) {
		var in byID
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		m.Disconnect("", in.ID)
		return none{}, nil
	})
	handle("tunnel.disconnectAll", func(_ context.Context, p json.RawMessage) (any, error) {
		if err := rpc.Decode(p, &none{}); err != nil {
			return nil, err
		}
		m.DisconnectAll()
		return none{}, nil
	})
	handle("tunnel.info", func(_ context.Context, p json.RawMessage) (any, error) {
		var in byID
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		return m.Info(in.ID)
	})
	handle("tunnel.details", func(ctx context.Context, p json.RawMessage) (any, error) {
		var in struct {
			ID      string `json:"id"`
			Refresh bool   `json:"refresh"`
		}
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		return m.Details(ctx, in.ID, in.Refresh)
	})
	handle("tunnel.copySecret", func(_ context.Context, p json.RawMessage) (any, error) {
		var in byID
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		return none{}, m.CopySecret(in.ID)
	})
	keyResult := func(stateDir string, rotate bool) (any, error) {
		if rotate {
			k, err := core.RotateKey(stateDir)
			if err != nil {
				return nil, err
			}
			return core.KeyInfo{Path: paths.ManagedKeyDisplay, Fingerprint: k.Fingerprint, PublicKey: k.Authorized}, nil
		}
		k, _, err := core.EnsureKey(stateDir)
		if err != nil {
			return nil, err
		}
		return core.KeyInfo{Path: paths.ManagedKeyDisplay, Fingerprint: k.Fingerprint, PublicKey: k.Authorized}, nil
	}
	for method, rotate := range map[string]bool{"sshkey.generate": false, "sshkey.rotate": true} {
		handle(method, func(_ context.Context, p json.RawMessage) (any, error) {
			if err := rpc.Decode(p, &none{}); err != nil {
				return nil, err
			}
			stateDir, err := paths.StateDir()
			if err != nil {
				return nil, err
			}
			return keyResult(stateDir, rotate)
		})
	}
	type byScope struct {
		Scope string `json:"scope"`
		ID    string `json:"id"`
	}
	scopeOf := func(in byScope) (core.HostKeyScope, error) {
		switch sc := core.HostKeyScope(in.Scope); sc {
		case core.ScopeTunnel, core.ScopeAll, core.ScopeStale:
			return sc, nil
		}
		return "", &rpc.Error{Code: rpc.CodeInvalidParams, Message: "scope 只能是 tunnel、all 或 stale"}
	}
	handle("hostkey.preview", func(ctx context.Context, p json.RawMessage) (any, error) {
		var in byScope
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		sc, err := scopeOf(in)
		if err != nil {
			return nil, err
		}
		return m.HostKeyPreview(ctx, sc, in.ID)
	})
	handle("hostkey.forget", func(ctx context.Context, p json.RawMessage) (any, error) {
		var in byScope
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		sc, err := scopeOf(in)
		if err != nil {
			return nil, err
		}
		return m.HostKeyForget(ctx, sc, in.ID)
	})
	handle("rdp.list", func(ctx context.Context, p json.RawMessage) (any, error) {
		var in byID
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		users, err := m.RDPList(ctx, in.ID)
		return map[string]any{"users": users}, err
	})
	handle("rdp.forget", func(ctx context.Context, p json.RawMessage) (any, error) {
		var in struct {
			ID    string   `json:"id"`
			Users []string `json:"users"`
		}
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		deleted, err := m.RDPForget(ctx, in.ID, in.Users)
		return map[string]any{"deleted": deleted}, err
	})
	handle("config.reload", func(_ context.Context, p json.RawMessage) (any, error) {
		if err := rpc.Decode(p, &none{}); err != nil {
			return nil, err
		}
		m.ReloadConfig()
		return none{}, nil
	})
	handle("config.path", func(_ context.Context, p json.RawMessage) (any, error) {
		if err := rpc.Decode(p, &none{}); err != nil {
			return nil, err
		}
		return map[string]string{"path": m.ConfigPath()}, nil
	})
	handle("settings.set", func(_ context.Context, p json.RawMessage) (any, error) {
		var in struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		}
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		return none{}, m.Settings(in.Key, in.Value)
	})
}
