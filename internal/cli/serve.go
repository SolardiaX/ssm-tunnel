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
	"time"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/core"
	"ssm-tunnel/internal/msg"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/rpc"
)

// Version is the ssmt version, injected at build time with -ldflags.
var Version = "dev"

var levelName = map[core.Level]string{core.Info: "info", core.Warn: "warn", core.Error: "error"}

// cmdServe is the JSON-RPC service for the UI (5.4): one message per line on stdin/stdout; stderr is for logs only.
// It listens on no socket; when the pipe closes it disconnects all tunnels and exits (the core's lifetime follows the UI).
func cmdServe(args []string) (int, error) {
	if len(args) != 1 || args[0] != "--stdio" {
		return ExitUsage, errors.New("usage: ssmt serve --stdio (for the UI, not meant for users)")
	}
	// Logs go to LogDir/core.log (size-rotated, redacted); stderr is reserved for crash output.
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
	log.Info("core started", "version", Version, "plugin", env.PluginPath, "pid", os.Getpid())
	defer log.Info("core exiting")

	conn := rpc.NewConn(os.Stdin, os.Stdout, log)
	hooks := core.Hooks{
		Emit: func(e core.Event) {
			switch {
			case e.Status != nil:
				conn.Notify("state.changed", map[string]any{"tunnel": e.Status})
			case e.AccountsChanged:
				conn.Notify("state.changed", map[string]any{"accounts": true})
			case e.Notify:
				// Notifications carry a message key and args, never prose (docs/rpc-protocol.md, Messages).
				conn.Notify("notify", notifyParams{Level: levelName[e.Level], Tunnel: e.Tunnel, Profile: e.Profile,
					Key: e.Msg.Key, Args: e.Msg.Args, Action: e.Action})
			default:
				// log is diagnostic English for the UI's own log; it is not meant for display.
				conn.Notify("log", map[string]any{"level": levelName[e.Level], "tunnel": e.Tunnel, "text": e.String()})
			}
		},
		// The UI opens the page (after checking it is an AWS sign-in page) and shows the code (4.2).
		SSOPrompt: func(profile string, p auth.SSOPrompt) {
			conn.Notify("login.prompt", map[string]any{"profile": profile, "url": p.URL, "userCode": p.UserCode,
				"expiresAt": p.Expires.UTC().Format(time.RFC3339)})
		},
		Confirm: func(ctx context.Context, c core.Confirmation) bool {
			var res struct {
				OK bool `json:"ok"`
			}
			if err := conn.Call(ctx, "confirm.request", c, &res); err != nil {
				log.Warn("confirmation request failed", "err", err)
				return false
			}
			return res.OK
		},
		// ShowSecret is left nil: the RDP password stays in core memory and never goes over RPC (5.4).
	}
	m := core.NewManager(env, cfgPath, core.WithLog(hooks, log))
	registerMethods(conn, m)

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go m.Run(ctx)
	go func() {
		// Silently renew the profiles signed in last time: on failure just notify, never open a browser (4.2).
		for name, err := range m.SilentLogin(ctx) {
			hooks.Emit(core.Event{Level: core.Warn, Notify: true, Action: "login", Profile: name,
				Msg: msg.New("profile.sign_in_needed", "profile", name).WithErr(err)})
		}
	}()

	served := make(chan error, 1)
	go func() { served <- conn.Serve(ctx) }()
	select {
	case err = <-served: // the UI exited and the pipe closed
	case <-ctx.Done():
	}
	m.Shutdown()
	if err != nil {
		return ExitSession, err
	}
	return ExitOK, nil
}

type notifyParams struct {
	Level   string   `json:"level"`
	Tunnel  string   `json:"tunnel,omitempty"`
	Profile string   `json:"profile,omitempty"`
	Key     string   `json:"key"`
	Args    msg.Args `json:"args,omitempty"`
	Action  string   `json:"action,omitempty"`
}

// rpcError converts a core error into an RPC error. message is English; data carries the message key and
// args for the UI (and the profile for CodeNeedsLogin).
func rpcError(err error) error {
	if err == nil {
		return nil
	}
	var re *rpc.Error
	if errors.As(err, &re) {
		return re
	}
	m := msg.From(err)
	data := errData{Key: m.Key, Args: m.Args}
	code := rpc.CodeApp
	var ue *core.UsageError
	var ce *core.CredentialsError
	switch {
	case errors.As(err, &ce):
		code, data.Profile = rpc.CodeNeedsLogin, ce.Profile
	case errors.As(err, &ue):
		code = rpc.CodeInvalidParams
	case errors.As(err, new(core.ConflictError)):
		code = rpc.CodeConflict
	case errors.As(err, new(*core.InvalidChangeError)):
		code = rpc.CodeInvalidConfig
	}
	return &rpc.Error{Code: code, Message: err.Error(), Data: data}
}

type errData struct {
	Key     string   `json:"key"`
	Args    msg.Args `json:"args,omitempty"`
	Profile string   `json:"profile,omitempty"`
}

func registerMethods(conn *rpc.Conn, m *core.Manager) {
	var helloed atomic.Bool
	conn.Gate = func(method string) error {
		if method != "hello" && !helloed.Load() {
			return &rpc.Error{Code: rpc.CodeNeedsHello, Message: "call hello first"}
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
			// The core and the UI ship together, so versions normally match; on a mismatch refuse to work and ask for a reinstall.
			m := msg.New("core.protocol_mismatch", "ui", in.Protocol, "core", rpc.ProtocolVersion)
			return nil, &rpc.Error{Code: rpc.CodeVersion, Message: m.String(), Data: errData{Key: m.Key, Args: m.Args}}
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
		// A scan takes several to over ten seconds (when scanning all regions): push progress step by step so the UI can open its window immediately (4.3).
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
			StartInstance bool   `json:"startInstance"`
			NoIdleTimeout bool   `json:"noIdleTimeout"`
		}
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		return none{}, m.Connect(in.ID, core.ConnectOptions{Force: in.Force, StartInstance: in.StartInstance, NoIdleTimeout: in.NoIdleTimeout})
	})
	handle("tunnel.disconnect", func(_ context.Context, p json.RawMessage) (any, error) {
		var in byID
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		m.Disconnect("", in.ID)
		return none{}, nil
	})
	handle("tunnel.add", func(_ context.Context, p json.RawMessage) (any, error) {
		var in struct {
			From       string `json:"from"`
			RemotePort int    `json:"remotePort"`
			LocalPort  int    `json:"localPort"`
			Name       string `json:"name"`
			PushKey    bool   `json:"pushKey"`
			OSUser     string `json:"osUser"`
		}
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		return m.AddPortMapping(core.PortMapping{From: in.From, RemotePort: in.RemotePort, LocalPort: in.LocalPort,
			Name: in.Name, PushKey: in.PushKey, OSUser: in.OSUser})
	})
	handle("tunnel.remove", func(_ context.Context, p json.RawMessage) (any, error) {
		var in struct {
			IDs []string `json:"ids"`
		}
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		// The UI confirmed (4.3); only tunnel IDs from the config are accepted (5.4).
		res, err := m.RemoveTunnels(in.IDs)
		if err != nil {
			return nil, err
		}
		return map[string]any{"removed": res.Removed, "hostKeys": res.HostKeys}, nil
	})
	handle("profile.add", func(_ context.Context, p json.RawMessage) (any, error) {
		var in struct {
			Profile string   `json:"profile"`
			Regions []string `json:"regions"`
		}
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		return none{}, m.AddProfile(in.Profile, in.Regions)
	})
	handle("profile.remove", func(_ context.Context, p json.RawMessage) (any, error) {
		var in struct {
			Profile string `json:"profile"`
		}
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		// The UI confirmed: the profile's tunnels go with it (4.1, "Editing from the app").
		res, err := m.RemoveProfile(in.Profile)
		if err != nil {
			return nil, err
		}
		return map[string]any{"removed": res.Removed, "hostKeys": res.HostKeys}, nil
	})
	handle("regions.list", func(ctx context.Context, p json.RawMessage) (any, error) {
		var in struct {
			Profile string `json:"profile"`
		}
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		regions, err := m.ListRegions(ctx, in.Profile)
		if err != nil {
			return nil, err
		}
		return map[string]any{"regions": regions}, nil
	})
	handle("instance.stop", func(_ context.Context, p json.RawMessage) (any, error) {
		var in byID
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		// The UI confirmed (section 7, rule 12); only tunnel IDs from the config are accepted (5.4).
		return none{}, m.StopInstance(in.ID)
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
		return "", &rpc.Error{Code: rpc.CodeInvalidParams, Message: "scope must be tunnel, all or stale"}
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
	handle("config.get", func(_ context.Context, p json.RawMessage) (any, error) {
		if err := rpc.Decode(p, &none{}); err != nil {
			return nil, err
		}
		return m.ConfigView()
	})
	handle("config.update", func(_ context.Context, p json.RawMessage) (any, error) {
		var in struct {
			Revision string         `json:"revision"`
			Changes  []configChange `json:"changes"`
			DryRun   bool           `json:"dryRun"`
		}
		if err := rpc.Decode(p, &in); err != nil {
			return nil, err
		}
		changes, err := settingChanges(in.Changes)
		if err != nil {
			return nil, err
		}
		return m.UpdateConfig(in.Revision, changes, in.DryRun)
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

// configChange is one change in config.update: value null removes the key (the default applies again).
type configChange struct {
	Scope string          `json:"scope"`
	ID    string          `json:"id"`
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}

// settingChanges decodes the values by the kind of each setting.
func settingChanges(in []configChange) ([]config.SettingChange, error) {
	out := make([]config.SettingChange, 0, len(in))
	for _, c := range in {
		kind, ok := config.SettingKind(c.Scope, c.Key)
		if !ok {
			return nil, &rpc.Error{Code: rpc.CodeInvalidParams, Message: fmt.Sprintf("%s %s is not an editable setting", c.Scope, c.Key)}
		}
		sc := config.SettingChange{Scope: c.Scope, ID: c.ID, Key: c.Key}
		if len(c.Value) > 0 && string(c.Value) != "null" {
			var err error
			switch kind {
			case config.KindInt:
				sc.Value, err = decodeAs[int](c.Value)
			case config.KindBool:
				sc.Value, err = decodeAs[bool](c.Value)
			case config.KindDuration, config.KindString:
				sc.Value, err = decodeAs[string](c.Value)
			case config.KindList:
				var v []string
				if v, err = decodeAs[[]string](c.Value); v == nil {
					v = []string{}
				}
				sc.Value = v
			case config.KindBlock:
				var v map[string]any
				if v, err = decodeAs[map[string]any](c.Value); err == nil && len(v) != 0 {
					err = errors.New("must be {}")
				}
				sc.Value = config.Block{}
			}
			if err != nil {
				return nil, &rpc.Error{Code: rpc.CodeInvalidParams, Message: fmt.Sprintf("%s %s: value: %v", c.Scope, c.Key, err)}
			}
		}
		out = append(out, sc)
	}
	return out, nil
}

func decodeAs[T any](raw json.RawMessage) (T, error) {
	var v T
	err := json.Unmarshal(raw, &v)
	return v, err
}
