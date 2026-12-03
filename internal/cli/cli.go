// Package cli implements the ssmt command set (design doc 5.5).
//
// Exit codes (5.5, provisional): 0 ended by the user, 1 config or usage error, 2 credential problem,
// 3 instance unreachable, 4 session ended abnormally.
package cli

import (
	"fmt"
	"os"
	"time"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/plugin"
	"ssm-tunnel/internal/state"
)

// Exit codes; see design doc 5.5.
const (
	ExitOK          = 0 // ended by the user
	ExitUsage       = 1 // config or usage error
	ExitCredentials = 2 // credential problem
	ExitUnreachable = 3 // instance unreachable
	ExitSession     = 4 // session ended abnormally
)

// The command set is described in design doc 5.5. Each command lives in its own file in this package (login.go, connect.go, ...).
var commands = map[string]func(args []string) (int, error){
	"login":   cmdLogin,   // 4.2
	"logout":  cmdLogout,  // 4.2
	"ls":      cmdLs,      // 5.5
	"scan":    cmdScan,    // 4.3, writes the config only with --apply
	"connect": cmdConnect, // 4.5, runs a tunnel in the foreground
	"start":   cmdStart,   // 4.5, starts the tunnel's instance (asks first)
	"stop":    cmdStop,    // 4.5, stops the tunnel's instance (asks first)
	"info":    cmdInfo,    // 4.10.1, never includes the RDP password
	"key":     cmdKey,     // 4.6, show / rotate (the user's own key)
	"hostkey": cmdHostkey, // 4.6, forget <name> | --all | --stale (known_hosts entries)
	"rdp":     cmdRDP,     // 4.11, forget: delete the ssmt-* accounts on the instance
	"config":  cmdConfig,  // 5.5, path / reload / check
	"doctor":  cmdDoctor,  // 4.9 startup self-check
	"serve":   cmdServe,   // 5.4, --stdio, for the UI, not meant for users
	"version": cmdVersion, // 5.5, also --version
	// One SSM session with the built-in plugin code, started only by ssmt itself (5.1); not in the usage text.
	plugin.WorkerCommand: cmdSessionWorker,
}

// Run parses the arguments, dispatches to the matching command and returns the process exit code.
func Run(args []string) (int, error) {
	if len(args) == 0 {
		usage()
		return ExitUsage, nil
	}
	if args[0] == "--version" || args[0] == "-V" {
		args = append([]string{"version"}, args[1:]...)
	}
	cmd, ok := commands[args[0]]
	if !ok {
		usage()
		return ExitUsage, fmt.Errorf("unknown command %q", args[0])
	}
	if args[0] != "serve" && args[0] != "version" && args[0] != plugin.WorkerCommand {
		noteAWSFiles()
	}
	return cmd(args[1:])
}

// noteAWSFiles records the AWS config files the command line actually uses (only when AWS_CONFIG_FILE /
// AWS_SHARED_CREDENTIALS_FILE is set), so the UI self-check can compare. The state file is not rewritten if nothing changed.
func noteAWSFiles() {
	stateDir, err := paths.StateDir()
	if err != nil {
		return
	}
	st, _ := state.Load(stateDir)
	var want *state.AWSFiles
	if os.Getenv("AWS_CONFIG_FILE") != "" || os.Getenv("AWS_SHARED_CREDENTIALS_FILE") != "" {
		if f, err := auth.DefaultFiles(); err == nil {
			want = &state.AWSFiles{Config: f.Config, Credentials: f.Credentials}
		}
	}
	cur := st.CLIAWSFiles
	switch {
	case want == nil && cur == nil:
		return
	case want != nil && cur != nil && want.Config == cur.Config && want.Credentials == cur.Credentials:
		return
	}
	if want != nil {
		want.SeenAt = time.Now().UTC()
	}
	st.CLIAWSFiles = want
	st.Save(stateDir)
}

func notImplemented(name string) func([]string) (int, error) {
	return func([]string) (int, error) {
		return ExitUsage, fmt.Errorf("`ssmt %s` is not implemented yet", name)
	}
}

func usage() {
	fmt.Println(`Usage: ssmt <command> [arguments]

Commands (see design doc 5.5):
  login [<profile> [--force]] / logout <profile>  sign in / sign out; with no argument, list all profiles
  ls [--json]                            list all tunnels and their status
  scan <profile> [--all-regions] [--apply]  scan for instances; writes the config only with --apply
  connect <name> [--no-idle-timeout] [--force] [--start]
                                         open a tunnel in the foreground; Ctrl-C disconnects;
                                         --start first starts the instance if it is stopped
  start|stop <name> [--yes] [--no-wait]  start or stop the instance behind a tunnel
  info <name> [--json]                   print connection info (without the RDP password)
  key show|rotate                        the app-managed SSH key
  hostkey forget <name>|--all|--stale    remove host key entries from known_hosts
  rdp forget <name> [--yes]              delete the ssmt-* accounts the app created on the instance
  config path|reload|check               config file operations
  config prune [--yes]                   remove tunnels whose instance no longer exists
  doctor                                 startup self-check
  version [--json]                       print the version (also --version)
  serve --stdio                          JSON-RPC service for the UI`)
}
