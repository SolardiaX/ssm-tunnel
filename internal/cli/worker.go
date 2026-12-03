package cli

import (
	"errors"
	"os"

	"ssm-tunnel/internal/plugin"
)

// cmdSessionWorker is `ssmt session-worker`: one SSM session run by the plugin source compiled into ssmt (5.1). It is
// started only by ssmt itself, which passes the StartSession response on stdin, so the token never appears on a
// command line (7.1). Not listed in the usage text.
func cmdSessionWorker(args []string) (int, error) {
	if len(args) != 0 {
		return ExitUsage, errors.New(plugin.WorkerCommand + " takes no arguments")
	}
	if fi, err := os.Stdin.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
		return ExitUsage, errors.New(plugin.WorkerCommand + " is internal: ssmt starts it itself")
	}
	if err := plugin.RunWorker(os.Stdin, os.Stdout); err != nil {
		return ExitUsage, err
	}
	return ExitOK, nil
}
