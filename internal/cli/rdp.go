package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"ssm-tunnel/internal/core"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/rdp"
	"ssm-tunnel/internal/state"
	"ssm-tunnel/internal/tunnel"
)

func cmdRDP(args []string) (int, error) {
	if len(args) < 2 || args[0] != "forget" {
		return ExitUsage, errors.New("usage: ssmt rdp forget <name> [--yes]")
	}
	name, yes := "", false
	for _, a := range args[1:] {
		switch {
		case a == "--yes" || a == "-y":
			yes = true
		case name == "" && !strings.HasPrefix(a, "-"):
			name = a
		default:
			return ExitUsage, fmt.Errorf("unrecognized argument %q", a)
		}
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
	ctx := context.Background()
	run, err := core.RDPRunner(ctx, env, t)
	if err != nil {
		return ExitUsage, err
	}
	users, err := rdp.List(ctx, run)
	if err != nil {
		return exitFor(tunnel.Classify(err)), fmt.Errorf("list ssmt- accounts on the instance: %w", err)
	}
	if len(users) == 0 {
		fmt.Printf("No ssmt- accounts on %s\n", t.Target)
		return ExitOK, nil
	}
	fmt.Printf("The following accounts on %s will be deleted (only accounts with the ssmt- prefix):\n", t.Target)
	for _, u := range users {
		fmt.Println("  " + u)
	}
	// Deleting accounts is destructive; always ask for confirmation (4.11).
	if !yes {
		ok, err := confirm("Delete? [y/N] ")
		if err != nil {
			return ExitUsage, err
		}
		if !ok {
			fmt.Println("Cancelled")
			return ExitOK, nil
		}
	}
	deleted, err := rdp.Delete(ctx, run, users)
	if err != nil {
		return ExitSession, err
	}
	fmt.Printf("Deleted %d accounts\n", len(deleted))
	st, _ := state.Load(stateDir)
	delete(st.RDPConfirmed, t.ID().String())
	st.Save(stateDir)
	return ExitOK, nil
}
