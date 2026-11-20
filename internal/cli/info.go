package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/connectinfo"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/rdp"
)

// configOptions returns the external information used for config validation: whether each profile exists in ~/.aws/config and is usable.
func configOptions() config.Options {
	opts := config.Options{}
	if files, err := auth.DefaultFiles(); err == nil {
		if profiles, err := auth.LoadProfiles(files); err == nil {
			opts.ProfileExists = func(name string) bool {
				p, ok := auth.Find(profiles, name)
				return ok && p.Allowed
			}
		}
	}
	return opts
}

func loadConfig() (*config.Config, error) {
	path, err := paths.ConfigFile()
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(path, configOptions())
	if err != nil {
		return nil, fmt.Errorf("%s:\n%w", path, err)
	}
	return cfg, nil
}

func cmdInfo(args []string) (int, error) {
	var name string
	asJSON := false
	for _, a := range args {
		switch {
		case a == "--json":
			asJSON = true
		case name == "" && len(a) > 0 && a[0] != '-':
			name = a
		default:
			return ExitUsage, fmt.Errorf("unrecognized argument %q", a)
		}
	}
	if name == "" {
		return ExitUsage, errors.New("usage: ssmt info <name> [--json]")
	}
	cfg, err := loadConfig()
	if err != nil {
		return ExitUsage, err
	}
	t, ok := cfg.TunnelByName(name)
	if !ok {
		return ExitUsage, fmt.Errorf("no tunnel named %q in the config", name)
	}

	rdpUser := ""
	if t.RDP != nil {
		rdpUser = t.RDP.OSUser
		if rdpUser == "" {
			rdpUser = deriveRDPUser(t.Profile)
		}
	}
	info := connectinfo.Build(t, rdpUser)
	for _, w := range info.Warnings {
		fmt.Fprintln(os.Stderr, "note:", w)
	}
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return ExitOK, enc.Encode(info)
	}
	fmt.Print(info.Text())
	return ExitOK, nil
}

// rdpUserPlaceholder is shown when the account name can't be derived (credentials invalid or expired).
const rdpUserPlaceholder = "<derived from the AWS identity when connecting>"

// deriveRDPUser derives the provisioned account name from the profile's identity, the same way the connect flow does
// (4.11). It costs one read-only sts:GetCallerIdentity call; without valid credentials it returns the placeholder
// and says how to get the real name.
func deriveRDPUser(profile string) string {
	files, err := auth.DefaultFiles()
	if err != nil {
		return rdpUserPlaceholder
	}
	profiles, err := auth.LoadProfiles(files)
	if err != nil {
		return rdpUserPlaceholder
	}
	p, ok := auth.Find(profiles, profile)
	if !ok {
		return rdpUserPlaceholder
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	id, err := auth.CheckIdentity(ctx, p)
	if err != nil {
		fmt.Fprintf(os.Stderr, "note: credentials for %s are not valid; run ssmt login %s to see the RDP user name\n", profile, profile)
		return rdpUserPlaceholder
	}
	u, err := rdp.DeriveUser(id.SessionName)
	if err != nil {
		fmt.Fprintln(os.Stderr, "note:", err)
		return rdpUserPlaceholder
	}
	return u
}
