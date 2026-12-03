package cli

import (
	"errors"
	"fmt"
	"io/fs"

	"ssm-tunnel/internal/paths"
)

func cmdConfig(args []string) (int, error) {
	if len(args) >= 1 && args[0] == "prune" {
		return cmdConfigPrune(args[1:])
	}
	if len(args) != 1 {
		return ExitUsage, errors.New("usage: ssmt config path|check|reload|prune [--yes]")
	}
	path, err := paths.ConfigFile()
	if err != nil {
		return ExitUsage, err
	}
	switch args[0] {
	case "path":
		fmt.Println(path)
		return ExitOK, nil
	case "check":
		cfg, err := loadConfig()
		if errors.Is(err, fs.ErrNotExist) {
			return ExitUsage, fmt.Errorf("config file does not exist: %s", path)
		}
		if err != nil {
			return ExitUsage, err
		}
		fmt.Printf("%s: config is valid, %d profiles, %d tunnels\n", path, len(cfg.Profiles), len(cfg.Tunnels()))
		return ExitOK, nil
	case "reload":
		// There is no resident core to notify (section 2): the UI hot-reloads automatically, and ssmt connect rereads the config on every start.
		if _, err := loadConfig(); err != nil {
			return ExitUsage, err
		}
		fmt.Println("Config is valid. The UI reloads it automatically; a running ssmt connect does not hot-reload, so just run it again.")
		return ExitOK, nil
	}
	return ExitUsage, fmt.Errorf("unknown subcommand %q", args[0])
}
