package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/core"
	"ssm-tunnel/internal/discovery"
	"ssm-tunnel/internal/paths"
)

func cmdScan(args []string) (int, error) {
	var name string
	apply, all := false, false
	for _, a := range args {
		switch {
		case a == "--apply":
			apply = true
		case a == "--all-regions":
			all = true
		case name == "" && !strings.HasPrefix(a, "-"):
			name = a
		default:
			return ExitUsage, fmt.Errorf("unrecognized argument %q", a)
		}
	}
	if name == "" {
		return ExitUsage, errors.New("usage: ssmt scan <profile> [--all-regions] [--apply]")
	}
	cfgPath, err := paths.ConfigFile()
	if err != nil {
		return ExitUsage, err
	}
	cfg, err := loadConfig()
	if errors.Is(err, os.ErrNotExist) {
		cfg, err = config.Parse(nil, config.Options{})
	}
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
	fmt.Println("Scanning... (when the config lists no regions, or with --all-regions, every enabled region in the account is scanned)")
	res, err := core.Scan(context.Background(), env, cfg, name, core.ScanOptions{AllRegions: all})
	var ue *core.UsageError
	if errors.As(err, &ue) {
		return ExitUsage, err
	}
	if err != nil {
		return ExitCredentials, err
	}
	for r, e := range res.Failed {
		fmt.Fprintf(os.Stderr, "  %s scan failed: %s\n", r, e)
	}
	if !res.RegionNote.IsZero() {
		fmt.Fprintln(os.Stderr, "note: "+res.RegionNote.String())
	}
	printPlan(res.Plan, res.Regions)
	if n := len(res.Skipped); n > 0 {
		fmt.Printf("Skipped %d regions without access (%s)\n", n, strings.Join(res.Skipped, ", "))
	}
	if !res.AllRegions && res.RegionNote.IsZero() {
		fmt.Println("Only the regions listed in the config were scanned; if new instances run in other regions, add --all-regions")
	}
	if len(res.Plan.New()) == 0 || !apply {
		if len(res.Plan.New()) > 0 {
			fmt.Println("Add --apply to write config.yaml (this also records the regions that have instances in this profile's regions)")
		}
		return ExitOK, nil
	}
	_, newCfg, n, err := core.Apply(env, cfgPath, res, nil, configOptions())
	if err != nil {
		return ExitUsage, err
	}
	fmt.Printf("Wrote %d instances; regions with instances are recorded in the regions of %s\n", n, name)
	if newCfg != nil {
		core.RegenSSHConfig(newCfg, terminalHooks(nil))
	}
	return ExitOK, nil
}

func printPlan(p *discovery.Plan, scanned []string) {
	fmt.Printf("Scanned %s: found %d instances, %d of them new\n", strings.Join(scanned, ", "), len(p.Candidates), len(p.New()))
	for _, c := range p.Candidates {
		inst := c.Instance
		label := inst.Name
		if label == "" {
			label = "-"
		}
		switch {
		case c.Existing != nil:
			fmt.Printf("  = %-14s %s  %-15s %s\n", c.Existing.Name, inst.ID, inst.Region, c.NoteText())
		case !c.Writable:
			fmt.Printf("  ! %-14s %s  %-15s %s\n", label, inst.ID, inst.Region, c.NoteText())
		default:
			t := c.Tunnel
			remote := fmt.Sprint(t.RemotePort)
			if t.OSUser != "" {
				remote += " · " + t.OSUser
			}
			line := fmt.Sprintf("  + %-14s %s  %-15s %-22s %-16s %d", t.Name, inst.ID, inst.Region, platform(inst), remote, t.LocalPort)
			if inst.PingStatus != "" && inst.PingStatus != "Online" {
				line += "  " + inst.PingStatus
			}
			fmt.Println(line)
			if len(c.Notes) > 0 {
				fmt.Printf("      %s\n", c.NoteText())
			}
		}
	}
	for _, t := range p.Gone {
		fmt.Printf("  - %-14s %s  instance no longer exists (kept in the config; ssmt config prune removes it)\n", t.Name, t.Target)
	}
}

func platform(i discovery.Instance) string {
	s := strings.TrimSpace(i.PlatformName + " " + i.PlatformVer)
	if s == "" {
		s = i.PlatformType
	}
	if s == "" {
		s = i.PlatformDetails // no SSM record (stopped)
	}
	return s
}
