package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/connectinfo"
	"ssm-tunnel/internal/paths"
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
			// TODO: derive from sts:GetCallerIdentity once the auth package is done (4.11).
			rdpUser = "<derived from the AWS identity when connecting>"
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
