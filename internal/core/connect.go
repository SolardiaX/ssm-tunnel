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

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ssm"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/discovery"
	"ssm-tunnel/internal/msg"
	"ssm-tunnel/internal/netwatch"
	"ssm-tunnel/internal/plugin"
	"ssm-tunnel/internal/probe"
	"ssm-tunnel/internal/rdp"
	"ssm-tunnel/internal/session"
	"ssm-tunnel/internal/state"
	"ssm-tunnel/internal/tunnel"
)

// Env is the process-wide environment.
type Env struct {
	StateDir   string
	PluginPath string
	Profiles   []auth.Profile
	Secrets    *Secrets
	// Log is the core log (forwarding layer, cleanup and other internal events). Discarded when nil.
	Log *slog.Logger
}

// NewEnv locates the plugin and reads the profiles.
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

// ConnectOptions are the options for one connection.
type ConnectOptions struct {
	NoIdleTimeout bool
	// Force tries anyway when PingStatus is not Online or an RDP AccessDenied was remembered earlier (4.5, 4.11).
	Force bool
	// StartInstance starts the instance first if it is stopped. It changes an AWS resource, so set it only after the
	// user confirmed (4.5; section 7, rule 12). Without it a stopped instance fails with NeedsStart.
	StartInstance bool
	// Verified is an identity the caller checked recently and that is far from expiring (the menu shows it signed
	// in). Connect then skips its own sts:GetCallerIdentity, which takes one to a few seconds; if the credentials
	// turn out to be invalid anyway, StartSession fails and is classified as expired credentials as usual.
	Verified *auth.Identity
}

// UsageError reports a configuration or argument error (not a connection failure).
type UsageError struct{ Err error }

func (e *UsageError) Error() string { return e.Err.Error() }
func (e *UsageError) Unwrap() error { return e.Err }

// Message implements msg.Messager.
func (e *UsageError) Message() msg.M { return msg.From(e.Err) }

// NeedsForce reports that the preflight check failed; the caller can retry with Force after the user confirms.
type NeedsForce struct{ Msg msg.M }

func (e *NeedsForce) Error() string  { return e.Msg.String() }
func (e *NeedsForce) Message() msg.M { return e.Msg }

// Connect establishes a tunnel and runs it until it ends (the full flow of 4.5): credentials -> PingStatus preflight ->
// startup cleanup -> dual-stack listen -> StartSession -> plugin -> accept connections. Retryable failures are rebuilt
// automatically; on wake from sleep or network change it probes liveness. It blocks until the tunnel ends for a
// non-retryable reason, or ctx is cancelled (ReasonUserStop).
func Connect(ctx context.Context, env *Env, cfg *config.Config, t *config.Tunnel, opts ConnectOptions, h Hooks) (tunnel.Reason, error) {
	tid := t.ID().String()
	status := TunnelStatus{ID: tid, Name: t.Name, LocalPort: t.LocalPort, RemotePort: t.RemotePort, State: "connecting"}
	var statusMu sync.Mutex
	publish := func(mut func(*TunnelStatus)) {
		statusMu.Lock()
		mut(&status)
		s := status
		statusMu.Unlock()
		h.emit(Event{Tunnel: t.Name, Status: &s})
	}
	// say logs diagnostic English; tell emits a message the user sees.
	say := func(lv Level, format string, a ...any) {
		h.emit(Event{Tunnel: t.Name, Level: lv, Text: fmt.Sprintf(format, a...)})
	}
	tell := func(lv Level, notify bool, m msg.M) {
		h.emit(Event{Tunnel: t.Name, Level: lv, Notify: notify, Msg: m})
	}
	fail := func(r tunnel.Reason, err error) (tunnel.Reason, error) {
		if r == tunnel.ReasonCredentials {
			auth.Forget(t.Profile) // AWS rejected them: fetch new ones next time
		}
		publish(func(s *TunnelStatus) {
			s.State, s.Reason, s.LastError = stateFor(r), r.Code(), msg.FromPtr(err)
		})
		var nf *NeedsForce
		var ns *NeedsStart
		// The caller decides how to present NeedsForce and NeedsStart (CLI suggests --force / --start, the UI offers buttons).
		if !errors.As(err, &nf) && !errors.As(err, &ns) {
			e := Event{Tunnel: t.Name, Level: Error, Notify: true, Msg: msg.From(err)}
			if r == tunnel.ReasonCredentials {
				e.Action = "login" // attach a "Sign in again" button to the notification (5.4)
			}
			h.emit(e)
		}
		return r, err
	}
	publish(func(*TunnelStatus) {})

	if t.SSH != nil && t.SSH.OSUser == "" {
		return fail(tunnel.ReasonNone, &UsageError{msg.Errorf("tunnel.no_os_user", "tunnel", t.Name)})
	}
	prof, ok := auth.Find(env.Profiles, t.Profile)
	if !ok {
		return fail(tunnel.ReasonNone, &UsageError{msg.Errorf("profile.not_found", "profile", t.Profile)})
	}

	// Step 1: check credentials (unless the caller just did).
	id := opts.Verified
	if id == nil {
		var err error
		if id, err = auth.CheckIdentity(ctx, prof); err != nil {
			return fail(tunnel.ReasonCredentials, &CredentialsError{Profile: t.Profile, Err: err})
		}
		if h.OnIdentity != nil {
			h.OnIdentity(t.Profile, id)
		}
	}
	awsCfg, err := auth.LoadConfig(ctx, t.Profile, t.Region)
	if err != nil {
		return fail(tunnel.ReasonCredentials, err)
	}
	ssmc := ssm.NewFromConfig(awsCfg)

	// Step 2: PingStatus preflight. With a wrong region or an unregistered instance StartSession only returns an ambiguous TargetNotConnected.
	// The preflight is only a hint: without permission to read SSM status, skip it rather than failing (Section 6).
	ping, err := session.CheckPing(ctx, ssmc, t.Target)
	if err != nil {
		if tunnel.Classify(err) == tunnel.ReasonCredentials {
			return fail(tunnel.ReasonCredentials, msg.Wrap(err, "instance.query_failed"))
		}
		say(Warn, "failed to query instance status, trying to connect anyway: %v", err)
	}
	// Step 2b: an instance that isn't Online may be stopped. Ask EC2, and start it if the user confirmed (4.5).
	if err != nil || !ping.Explain(t.Region).IsZero() || opts.StartInstance {
		started, r, serr := ensureRunning(ctx, ec2.NewFromConfig(awsCfg), ssmc, t.Target, opts.StartInstance, say, tell, publish)
		if serr != nil {
			if r == tunnel.ReasonUserStop {
				// Disconnected while waiting for the instance; it keeps starting on the AWS side.
				publish(func(s *TunnelStatus) { s.State, s.Reason, s.LastError = "disconnected", r.Code(), nil })
				return r, nil
			}
			return fail(r, serr)
		}
		if started {
			ping, err = session.CheckPing(ctx, ssmc, t.Target)
		}
	}
	if err != nil {
		ping = nil // status unknown: try to connect
	} else if why := ping.Explain(t.Region); !why.IsZero() {
		// This only gives a clearer hint up front, not a guarantee: offer "Connect anyway" instead of blocking the user.
		if !opts.Force {
			return fail(tunnel.ReasonTargetNotConnected, &NeedsForce{why})
		}
		say(Warn, "%s; trying to connect anyway", why)
	}
	oldAgent := ping != nil && (discovery.Instance{AgentVersion: ping.AgentVersion}).OldAgent()

	StartupCleanup(ctx, env.StateDir, h)
	st, _ := state.Load(env.StateDir)
	if oldAgent && st.MarkShown("old-agent/"+t.Target, time.Now()) {
		tell(Warn, true, msg.New("tunnel.old_agent"))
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
			// The session ID must be written to the state file: on SIGKILL TerminateSession never runs, and the next start cleans up using it (4.5).
			if err := state.WritePID(env.StateDir, rec); err != nil {
				say(Warn, "Failed to write process record: %v", err)
			}
		},
		OnEvent: func(e tunnel.Event) { tunnelEvent(e, say, tell, publish) },
		Log:     env.Log,
	}
	if t.SSH != nil {
		push, err := keyPusher(awsCfg, t, env.StateDir, cfg.Defaults.SSHKeyRotation, h)
		if err != nil {
			return fail(tunnel.ReasonNone, &UsageError{err})
		}
		deps.PushKey = push.Ensure
	}

	say(Info, "%s  %s · %s (%s)", t.Target, t.Region, t.Profile, id.Account)

	// Probe the current tunnel on wake from sleep or network change (4.12, 4.13): if it is dead, end it and let the retry rebuild it.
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
		say(Info, "%s, checking tunnel: %s", k, r.Reason)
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
			say(Info, "Reconnected · plugin port %d", port)
		} else {
			say(Info, "Listening on 127.0.0.1:%d and [::1]:%d · plugin port %d", t.LocalPort, t.LocalPort, port)
		}
		publish(func(s *TunnelStatus) { s.State, s.PluginPort, s.Reason, s.LastError = "connected", port, "", nil })
		if connects > 1 {
			return
		}
		if plan != nil {
			// Step 6: the tunnel is usable; provision credentials in the background. Failure only degrades to a warning (4.5, 4.11).
			go plan.provision(ctx, env, tid, h, publish)
		}
	}
	onRetry := func(e tunnel.RetryEvent) {
		publish(func(s *TunnelStatus) { s.State, s.Reason = "retrying", e.Reason.Code() })
		say(Warn, "%s, retrying in %d s (attempt %d/%d)", e.Reason, int(e.Delay.Round(time.Second).Seconds()), e.Attempt, tunnel.MaxRetries)
	}
	r, err := tunnel.DefaultRetry().Run(ctx, func() *tunnel.Tunnel { return tunnel.New(topts, deps) }, onConnected, onRetry)
	stopWatch()
	env.Secrets.clear(tid)
	if plan != nil && connects > 0 {
		// A graceful exit waits for this step (with a timeout); a forced exit does not guarantee it (4.11). Idle disconnects run it too.
		plan.finish(h)
	}
	publish(func(s *TunnelStatus) {
		s.State, s.Active, s.PluginPort, s.RDPReady = stateFor(r), 0, 0, false
		s.Reason = r.Code()
		s.LastError = msg.FromPtr(err)
	})
	if r == tunnel.ReasonCredentials {
		auth.Forget(t.Profile)
	}
	if r.IsError() {
		tell(Error, true, endMsg(r, err))
	} else if r != tunnel.ReasonUserStop && r != tunnel.ReasonShutdown {
		// A local idle disconnect is expected by the user, so no notification by default (notify_on_idle). A server-side idle
		// disconnect is often surprising (even idle_timeout 0 cannot prevent it): always notify and hint at raising the server timeout (4.7).
		notify := r == tunnel.ReasonServerIdle || (r == tunnel.ReasonIdle && cfg.Defaults.NotifyOnIdle)
		tell(Info, notify, r.Msg())
	}
	return r, err
}

// endMsg is the notification for a session that ended with an error: the error's own message if it has one,
// otherwise the reason with the error as detail.
func endMsg(r tunnel.Reason, err error) msg.M {
	if m := msg.From(err); !m.IsZero() && m.Key != msg.KeyError {
		return m
	}
	m := r.Msg()
	if err != nil && err.Error() != r.String() {
		m = msg.New(m.Key, "error", err.Error())
	}
	return m
}

// stateFor maps the end reason to the menu state (4.4). Local and server-side idle disconnects are shown differently (4.7).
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

func tunnelEvent(e tunnel.Event, say func(Level, string, ...any), tell func(Level, bool, msg.M), publish func(func(*TunnelStatus))) {
	switch e.Kind {
	case tunnel.EventConnected:
		// The session ID is not a secret: log it so it can be matched with StartSession / TerminateSession in CloudTrail.
		say(Info, "SSM session %s established", e.SessionID)
	case tunnel.EventKeyPushed:
		say(Info, "New connection · public key ready %s (connections within 45 s reuse the same push)", e.Fingerprint)
		now := time.Now().Format(time.RFC3339)
		publish(func(s *TunnelStatus) { s.LastKeyPush = now })
	case tunnel.EventKeyPushFailed:
		// Report the specific cause of a key push failure, rather than leaving the user with just Permission denied (publickey) (4.6).
		key := "tunnel.key_push_failed"
		if tunnel.Classify(e.Err) == tunnel.ReasonAccessDenied {
			key = "tunnel.key_push_denied" // name the missing action and the ec2:osuser condition (Section 6)
		}
		tell(Error, true, msg.New(key, "error", e.Err.Error()))
	case tunnel.EventConnOpened:
		publish(func(s *TunnelStatus) { s.Active = e.Active })
	case tunnel.EventConnClosed:
		publish(func(s *TunnelStatus) { s.Active = e.Active })
		say(Info, "Connection closed · %d active", e.Active)
	case tunnel.EventDialFailed:
		say(Warn, "Cannot reach the plugin port: %v", e.Err)
	case tunnel.EventSessionChanged:
		say(Info, "Plugin rebuilt session %s", e.SessionID)
	}
}

// StartupCleanup cleans up plugin processes and AWS sessions left behind by a previous crash or forced kill (4.5). Failure does not block startup.
func StartupCleanup(ctx context.Context, stateDir string, h Hooks) {
	term := func(ctx context.Context, profile, region, id string) error {
		if profile == "" || region == "" {
			return errors.New("record has no profile or region")
		}
		c, err := auth.LoadConfig(ctx, profile, region)
		if err != nil {
			return err
		}
		return session.Terminator(ssm.NewFromConfig(c))(ctx, id)
	}
	res, err := session.Cleanup(ctx, stateDir, SelfName(), term)
	if err != nil {
		h.emit(Event{Level: Warn, Text: "Startup cleanup failed: " + err.Error()})
		return
	}
	if n := len(res.KilledPlugins); n > 0 {
		h.emit(Event{Text: fmt.Sprintf("Terminated %d leftover session-manager-plugin processes", n)})
	}
	if n := len(res.Terminated); n > 0 {
		h.emit(Event{Text: fmt.Sprintf("Terminated %d leftover AWS sessions", n)})
	}
	for _, k := range res.Kept {
		h.emit(Event{Level: Warn, Text: "Cannot clean up leftover session yet, will retry next time: " + k})
	}
}

// SelfName is the name of the current ssmt executable, used to confirm a process record really belongs to ssmt (guards against pid reuse).
func SelfName() string {
	exe, err := os.Executable()
	if err != nil {
		return "ssmt"
	}
	return strings.TrimSuffix(filepath.Base(exe), ".exe")
}
