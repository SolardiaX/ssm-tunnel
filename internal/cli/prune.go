package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"

	"ssm-tunnel/internal/core"
	"ssm-tunnel/internal/paths"
)

// ssmt config prune: remove the tunnels whose instance no longer exists (4.3), together with their known_hosts
// entries (4.6). Lists them and asks first; --yes skips the question.
func cmdConfigPrune(args []string) (int, error) {
	yes := false
	for _, a := range args {
		switch a {
		case "--yes", "-y":
			yes = true
		default:
			return ExitUsage, fmt.Errorf("unrecognized argument %q", a)
		}
	}
	path, err := paths.ConfigFile()
	if err != nil {
		return ExitUsage, err
	}
	cfg, err := loadConfig()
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Println("Checking which instances still exist...")
	gone, skipped := core.GoneTunnels(ctx, env, cfg)
	keys := make([]string, 0, len(skipped))
	for k := range skipped {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Printf("  not checked: %s: %s\n", k, skipped[k])
	}
	if len(gone) == 0 {
		fmt.Println("No tunnels to remove: every checked instance still exists")
		return ExitOK, nil
	}
	fmt.Printf("These tunnels point at instances that no longer exist and will be removed from %s:\n", path)
	for _, t := range gone {
		fmt.Printf("  - %-14s %s  %s · %s  local port %d\n", t.Name, t.Target, t.Profile, t.Region, t.LocalPort)
	}
	fmt.Println("Their host keys are removed from known_hosts as well. Saved connections to these local ports stop working.")
	if !yes {
		ok, err := confirm("Remove? [y/N] ")
		if err != nil {
			return ExitUsage, err
		}
		if !ok {
			fmt.Println("Cancelled")
			return ExitOK, nil
		}
	}
	_, newCfg, res, err := core.RemoveTunnels(env, path, gone, configOptions())
	if err != nil {
		return ExitUsage, err
	}
	core.RegenSSHConfig(newCfg, core.Hooks{})
	fmt.Printf("Removed %s", strings.Join(res.Removed, ", "))
	if res.HostKeys > 0 {
		fmt.Printf("; %d known_hosts entries", res.HostKeys)
	}
	fmt.Println()
	return ExitOK, nil
}
