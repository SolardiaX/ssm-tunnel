package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/core"
	"ssm-tunnel/internal/knownhosts"
	"ssm-tunnel/internal/paths"
)

const hostkeyUsage = "usage: ssmt hostkey forget <name> | --all | --stale [--yes]"

func cmdHostkey(args []string) (int, error) {
	if len(args) == 0 || args[0] != "forget" {
		return ExitUsage, errors.New(hostkeyUsage)
	}
	var name string
	var scope core.HostKeyScope
	yes := false
	for _, a := range args[1:] {
		switch {
		case a == "--all" && scope == "":
			scope = core.ScopeAll
		case a == "--stale" && scope == "":
			scope = core.ScopeStale
		case a == "--yes" || a == "-y":
			yes = true
		case name == "" && scope == "" && !strings.HasPrefix(a, "-"):
			name, scope = a, core.ScopeTunnel
		default:
			return ExitUsage, fmt.Errorf("unrecognized argument %q\n%s", a, hostkeyUsage)
		}
	}
	if scope == "" {
		return ExitUsage, errors.New(hostkeyUsage)
	}
	cfg, err := loadConfig()
	if err != nil {
		return ExitUsage, err
	}
	var t *config.Tunnel
	if scope == core.ScopeTunnel {
		var ok bool
		if t, ok = cfg.TunnelByName(name); !ok {
			return ExitUsage, fmt.Errorf("no tunnel named %q in the config", name)
		}
	}
	stateDir, err := paths.StateDir()
	if err != nil {
		return ExitUsage, err
	}
	var env *core.Env
	if scope == core.ScopeStale {
		if env, err = core.NewEnv(stateDir); err != nil {
			return ExitUsage, err
		}
	}
	ids, skipped, err := core.HostKeyTargets(context.Background(), env, cfg, scope, t)
	if err != nil {
		return ExitUsage, err
	}
	for p, why := range skipped {
		fmt.Fprintf(os.Stderr, "note: could not scan %s, so its instances are left undecided: %s\n", p, why)
	}
	if len(ids) == 0 {
		if len(skipped) > 0 {
			fmt.Printf("No instances that no longer exist were found, but %d scopes could not be scanned (see the notes above)\n", len(skipped))
			return ExitCredentials, nil
		}
		fmt.Println("All instances in the config still exist; nothing to clean up")
		return ExitOK, nil
	}

	// --all and --stale list the entries and ask for confirmation first; a single instance (e.g. after an OS reinstall) is removed directly.
	if scope != core.ScopeTunnel {
		preview, path, err := core.HostKeyPreview(ids)
		if err != nil {
			return ExitUsage, err
		}
		if len(preview.Remove) == 0 {
			fmt.Printf("%s has no entries for these instances; nothing to clean up\n", path)
			return ExitOK, nil
		}
		fmt.Printf("The following %d entries will be removed from %s:\n", len(preview.Remove), path)
		for _, e := range preview.Remove {
			fmt.Printf("  line %d  %s  %s\n", e.Line, e.Host, e.KeyType)
		}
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
	}
	plan, path, err := core.HostKeyForget(stateDir, ids)
	if err != nil {
		return ExitUsage, err
	}
	if len(plan.Remove) == 0 {
		fmt.Println("No entries to remove")
	} else {
		fmt.Printf("Removed %d entries; the original file is backed up at %s\n", len(plan.Remove), path+knownhosts.BackupSuffix)
	}
	if plan.Hashed > 0 {
		fmt.Printf("%d more hashed entries (HashKnownHosts) cannot be matched to these instances; remove them manually with ssh-keygen -R if needed\n", plan.Hashed)
	}
	return ExitOK, nil
}

// confirm asks a yes/no question on the terminal. It refuses when stdin is not a terminal and requires an explicit --yes.
func confirm(prompt string) (bool, error) {
	if fi, err := os.Stdin.Stat(); err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false, errors.New("stdin is not a terminal, cannot confirm; pass --yes to proceed")
	}
	fmt.Print(prompt)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		fmt.Println() // no answer read (EOF); treat as cancel
		return false, nil
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true, nil
	}
	return false, nil
}
