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

// terminalHooks prints core events to the terminal, asks confirmations on the terminal and shows the RDP password directly (CLI phase, 4.11).
func terminalHooks(t *config.Tunnel) core.Hooks {
	var once sync.Once
	return core.Hooks{
		Emit: func(e core.Event) {
			if e.Status != nil {
				if e.Status.State == "connected" && t != nil {
					once.Do(func() {
						if t.SSH != nil {
							fmt.Printf("Ready: ssh %s (requires the Include), or ssh -p %d %s@127.0.0.1\n", t.Name, t.LocalPort, t.SSH.OSUser)
						}
						fmt.Println("Waiting for connections... (Ctrl-C to disconnect)")
					})
				}
				return
			}
			ts := time.Now().Format("15:04:05")
			switch e.Level {
			case core.Warn:
				fmt.Fprintf(os.Stderr, "%s  warning: %s\n", ts, e)
			case core.Error:
				fmt.Fprintf(os.Stderr, "%s  %s\n", ts, e)
			default:
				fmt.Printf("%s  %s\n", ts, e)
			}
		},
		Confirm: func(_ context.Context, c core.Confirmation) bool {
			fmt.Printf("\n%s\n%s\n", c, c.Part("body"))
			ok, err := confirm("Confirm? [y/N] ")
			if err != nil {
				fmt.Fprintln(os.Stderr, "warning:", err)
			}
			return ok
		},
		ShowSecret: func(_, user, pw string) {
			// The CLI phase uses no clipboard: the password appears exactly once, in the foreground output of ssmt connect (4.11, 5.5).
			fmt.Printf("  RDP user      %s\n  RDP password  %s\n  The password is invalidated automatically on disconnect; do not let the RDP client save it\n", user, pw)
		},
	}
}

func cmdConnect(args []string) (int, error) {
	var name string
	var opts core.ConnectOptions
	for _, a := range args {
		switch {
		case a == "--no-idle-timeout":
			opts.NoIdleTimeout = true
		case a == "--force":
			opts.Force = true
		case a == "--start":
			opts.StartInstance = true // start the instance if it is stopped (4.5): passing the flag is the confirmation
		case name == "" && !strings.HasPrefix(a, "-"):
			name = a
		default:
			return ExitUsage, fmt.Errorf("unrecognized argument %q", a)
		}
	}
	if name == "" {
		return ExitUsage, errors.New("usage: ssmt connect <name> [--no-idle-timeout] [--force] [--start]")
	}
	cfg, err := loadConfig()
	if err != nil {
		return ExitUsage, err
	}
	t, ok := cfg.TunnelByName(name)
	if !ok {
		return ExitUsage, fmt.Errorf("no tunnel named %q in the config", name)
	}
	stateDir, err := paths.StateDir()
	if err != nil {
		return ExitUsage, err
	}
	env, err := core.NewEnv(stateDir)
	if err != nil {
		return ExitUsage, err
	}
	log, closeLog := core.OpenLog("connect-" + t.Name)
	defer closeLog()
	env.Log = log
	log.Info("ssmt connect started", "tunnel", t.Name, "target", t.Target, "region", t.Region, "profile", t.Profile, "pid", os.Getpid())
	h := core.WithLog(terminalHooks(t), log)
	// Check ssh_config on every ssmt connect start, so CLI-only users get the latest snippet without running serve (4.10.2).
	core.RegenSSHConfig(cfg, h)

	// The first Ctrl-C exits gracefully, the second one forces exit.
	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	finished := make(chan struct{})
	defer close(finished)
	go func() {
		select {
		case <-ctx.Done():
			stopSignals() // another Ctrl-C takes the default action: exit immediately
			fmt.Println("\nDisconnecting... (press Ctrl-C again to force quit)")
		case <-finished: // the tunnel ended on its own (e.g. idle disconnect), not via Ctrl-C
		}
	}()

	fmt.Println(t.Name)
	r, err := core.Connect(ctx, env, cfg, t, opts, h)
	var ue *core.UsageError
	var nf *core.NeedsForce
	var ns *core.NeedsStart
	switch {
	case errors.As(err, &ue):
		return ExitUsage, err
	case errors.As(err, &nf):
		return ExitUnreachable, fmt.Errorf("%s; to try connecting anyway, pass --force", nf.Msg)
	case errors.As(err, &ns):
		return ExitUnreachable, fmt.Errorf("%s; to start it and connect, pass --start", ns.Msg)
	case r == tunnel.ReasonUserStop:
		return ExitOK, nil
	case r.IsError():
		return exitFor(r), errors.New("") // the reason has already been printed
	}
	return exitFor(r), nil
}

// exitFor maps an end reason to an exit code (5.5). Idle or server-side disconnects also exit non-zero.
func exitFor(r tunnel.Reason) int {
	switch r {
	case tunnel.ReasonNone, tunnel.ReasonUserStop, tunnel.ReasonShutdown:
		return ExitOK
	case tunnel.ReasonCredentials, tunnel.ReasonAccessDenied:
		return ExitCredentials
	case tunnel.ReasonTargetNotConnected, tunnel.ReasonStartFailed:
		return ExitUnreachable
	case tunnel.ReasonPortInUse:
		return ExitUsage
	}
	return ExitSession
}
