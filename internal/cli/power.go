package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/core"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/tunnel"
)

// ssmt start / ssmt stop: start or stop the instance behind a tunnel (4.5, 5.5). Both change an AWS resource, so
// they show what will change and ask first (section 7, rule 12); --yes skips the question for scripts.

func cmdStart(args []string) (int, error) { return cmdPower(true, args) }
func cmdStop(args []string) (int, error)  { return cmdPower(false, args) }

func cmdPower(start bool, args []string) (int, error) {
	verb := map[bool]string{true: "start", false: "stop"}[start]
	usage := fmt.Errorf("usage: ssmt %s <name> [--yes] [--no-wait]", verb)
	var name string
	yes, wait := false, true
	for _, a := range args {
		switch {
		case a == "--yes" || a == "-y":
			yes = true
		case a == "--no-wait":
			wait = false
		case name == "" && !strings.HasPrefix(a, "-"):
			name = a
		default:
			return ExitUsage, fmt.Errorf("unrecognized argument %q", a)
		}
	}
	if name == "" {
		return ExitUsage, usage
	}
	cfg, err := loadConfig()
	if err != nil {
		return ExitUsage, err
	}
	t, ok := cfg.TunnelByName(name)
	if !ok {
		return ExitUsage, fmt.Errorf("no tunnel named %q in the config", name)
	}
	files, err := auth.DefaultFiles()
	if err != nil {
		return ExitUsage, err
	}
	profiles, err := auth.LoadProfiles(files)
	if err != nil {
		return ExitUsage, err
	}
	prof, ok := auth.Find(profiles, t.Profile)
	if !ok {
		return ExitUsage, fmt.Errorf("profile %s is not in ~/.aws/config", t.Profile)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	id, err := auth.CheckIdentity(ctx, prof)
	if err != nil {
		return ExitCredentials, fmt.Errorf("credentials for %s are not valid (run ssmt login %s): %w", t.Profile, t.Profile, err)
	}
	p, err := core.NewPower(ctx, t)
	if err != nil {
		return ExitCredentials, err
	}
	inst, err := p.Describe(ctx)
	if err != nil {
		return exitFor(tunnel.Classify(err)), fmt.Errorf("read the instance state: %w", err)
	}
	label := inst.ID
	if inst.Name != "" {
		label += " (" + inst.Name + ")"
	}
	state := inst.State
	if state == "" {
		state = "no longer exists"
	}
	fmt.Printf("Instance  %s\nAccount   %s · %s · %s\nState     %s\n", label, t.Profile, id.Account, t.Region, state)
	switch {
	case inst.State == "":
		return ExitUnreachable, fmt.Errorf("instance %s no longer exists", inst.ID)
	case start && (inst.State == "running" || inst.State == "pending"):
		fmt.Println("Already running")
		if inst.State == "pending" && wait {
			return waitPower(ctx, p, true)
		}
		return ExitOK, nil
	case !start && (inst.State == "stopped" || inst.State == "stopping"):
		fmt.Println("Already stopped")
		if inst.State == "stopping" && wait {
			return waitPower(ctx, p, false)
		}
		return ExitOK, nil
	}

	if !start {
		if stateDir, err := paths.StateDir(); err == nil {
			all, running := core.TunnelsOnInstance(stateDir, cfg, t)
			if len(all) > 1 {
				fmt.Printf("Tunnels   %s\n", strings.Join(all, ", "))
			}
			if len(running) > 0 {
				fmt.Printf("Warning: %s running on this instance and will stop working: %s\n",
					map[bool]string{true: "a tunnel is", false: "tunnels are"}[len(running) == 1], strings.Join(running, ", "))
			}
		}
	}
	if !yes {
		prompt := "Start the instance? It is billed while running. [y/N] "
		if !start {
			prompt = "Stop the instance? [y/N] "
		}
		ok, err := confirm(prompt)
		if err != nil {
			return ExitUsage, err
		}
		if !ok {
			fmt.Println("Cancelled")
			return ExitOK, nil
		}
	}
	if start {
		_, err = p.Start(ctx)
	} else {
		_, err = p.Stop(ctx)
	}
	if err != nil {
		return exitFor(tunnel.Classify(err)), err
	}
	if !wait {
		fmt.Println(map[bool]string{true: "Starting", false: "Stopping"}[start])
		return ExitOK, nil
	}
	return waitPower(ctx, p, start)
}

func waitPower(ctx context.Context, p *core.Power, start bool) (int, error) {
	if start {
		fmt.Println("Starting; waiting for the SSM Agent to come online...")
		if err := p.WaitOnline(ctx); err != nil {
			return powerExit(ctx, err)
		}
		fmt.Println("Running")
		return ExitOK, nil
	}
	fmt.Println("Stopping...")
	if err := p.WaitStopped(ctx); err != nil {
		return powerExit(ctx, err)
	}
	fmt.Println("Stopped")
	return ExitOK, nil
}

// powerExit reports a failed wait. Ctrl-C only stops the waiting; the instance keeps changing state.
func powerExit(ctx context.Context, err error) (int, error) {
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		fmt.Println("\nStopped waiting; the instance keeps changing state on the AWS side")
		return ExitOK, nil
	}
	return exitFor(tunnel.Classify(err)), err
}
