package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/core"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/plugin"
	"ssm-tunnel/internal/sshconfig"
	"ssm-tunnel/internal/state"
	"ssm-tunnel/internal/tunnel"
)

type checker struct{ failed, warned int }

func (c *checker) ok(format string, a ...any) { fmt.Printf("  ✓ "+format+"\n", a...) }
func (c *checker) warn(format string, a ...any) {
	c.warned++
	fmt.Printf("  ! "+format+"\n", a...)
}
func (c *checker) fail(format string, a ...any) {
	c.failed++
	fmt.Printf("  ✗ "+format+"\n", a...)
}

// cmdDoctor is the startup self-check (4.9): read-only checks that never modify any file.
func cmdDoctor(args []string) (int, error) {
	if len(args) != 0 {
		return ExitUsage, errors.New("usage: ssmt doctor")
	}
	c := &checker{}
	ctx := context.Background()

	fmt.Println("Local dependencies")
	if p, err := plugin.Find(); err != nil {
		c.fail("%v", err)
	} else if v, err := plugin.Version(ctx, p); err != nil {
		c.fail("%s: %v", p, err)
	} else if plugin.BuiltIn(p) {
		c.ok("session-manager-plugin %s, built into ssmt", v)
	} else if v != plugin.TestedVersion {
		c.warn("%s version %s; the direct-launch argument format is only verified on %s", p, v, plugin.TestedVersion)
	} else {
		c.ok("%s %s (%s=external)", p, v, plugin.EnvPlugin)
	}
	if os.Getenv("AWS_ACCESS_KEY_ID") != "" {
		c.fail("AWS_ACCESS_KEY_ID is set in the environment and ssmt will refuse to run; unset it")
	}
	for _, env := range []string{"AWS_CONFIG_FILE", "AWS_SHARED_CREDENTIALS_FILE"} {
		if v := os.Getenv(env); v != "" {
			c.warn("%s=%s is set: the UI, launched from Finder or as a login item, does not inherit this variable and reads the default path, so the two may see different profiles", env, v)
		}
	}

	fmt.Println("AWS profile")
	files, _ := auth.DefaultFiles()
	profiles, err := auth.LoadProfiles(files)
	hasSSO := false
	if err != nil {
		c.fail("read %s: %v", files.Config, err)
	}
	for _, p := range profiles {
		if p.Kind == auth.KindSSO && p.Allowed {
			hasSSO = true
		}
	}
	usable := 0
	for _, p := range profiles {
		if p.Allowed {
			usable++
		}
	}
	if usable == 0 {
		c.fail("no usable profile in %s (SSO, credential_process, or an AssumeRole sourced from them)", files.Config)
	} else {
		c.ok("%d usable profiles (run ssmt login for details)", usable)
	}
	// SSO sign-in is native (4.2); the aws CLI only matters with the SSMT_SSO_LOGIN=aws-cli fallback.
	if hasSSO && os.Getenv("SSMT_SSO_LOGIN") == "aws-cli" {
		var out []byte
		awsPath, err := auth.FindAWSCLI()
		if err == nil {
			out, err = exec.CommandContext(ctx, awsPath, "--version").CombinedOutput()
		}
		switch {
		case err != nil:
			c.fail("aws CLI not found: SSMT_SSO_LOGIN=aws-cli requires AWS CLI v2")
		case !strings.Contains(string(out), "aws-cli/2."):
			c.fail("aws CLI is not v2: %s", strings.TrimSpace(string(out)))
		default:
			c.ok("%s", strings.Fields(string(out))[0])
		}
	}

	fmt.Println("Config")
	cfgPath, _ := paths.ConfigFile()
	cfg, err := loadConfig()
	switch {
	case errors.Is(err, fs.ErrNotExist):
		c.warn("config file %s does not exist; generate it with ssmt scan <profile> --apply", cfgPath)
	case err != nil:
		c.fail("%v", err)
	default:
		c.ok("%s: %d tunnels", cfgPath, len(cfg.Tunnels()))
	}

	stateDir, _ := paths.StateDir()
	if cfg != nil {
		for _, r := range tunnelRows(cfg, stateDir) {
			t, _ := cfg.TunnelByName(r.Name)
			if r.Status == "connected" {
				continue // the port is held by our own ssmt connect
			}
			if !tunnel.PortFree(t.LocalPort) {
				c.fail("%s: local port %d is in use by another process (127.0.0.1 or ::1); this happens when several users on the same machine all use the default port_base", t.Name, t.LocalPort)
			}
			if t.SSH != nil && t.SSH.OSUser == "" {
				c.warn("%s has no ssh.os_user configured", t.Name)
			}
		}
	}

	fmt.Println("SSH")
	if store, err := core.KeyStore(); err == nil {
		if k, err := store.Load(); err == nil {
			c.ok("app-managed key %s (%s)", paths.ManagedKeyDisplay, k.Fingerprint)
		} else if errors.Is(err, fs.ErrNotExist) {
			c.ok("no app-managed key yet (generated automatically on the first ssmt connect of an SSH tunnel)")
		} else {
			c.fail("%v", err)
		}
	}
	checkInclude(c)

	if st, err := state.Load(stateDir); err != nil {
		c.warn("state file is corrupt, treating it as empty: %v", err)
	} else if len(st.AccessDenied) > 0 {
		fmt.Println("Remembered AccessDenied")
		keys := make([]string, 0, len(st.AccessDenied))
		for k := range st.AccessDenied {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			c.warn("%s (%s)", k, st.AccessDenied[k].Local().Format(time.DateTime))
		}
	}

	fmt.Printf("\n%d errors, %d warnings\n", c.failed, c.warned)
	if c.failed > 0 {
		return ExitUsage, nil
	}
	return ExitOK, nil
}

// checkInclude checks that ~/.ssh/config Includes the generated snippet before the first Host block (4.10.2).
func checkInclude(c *checker) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	f, err := os.Open(filepath.Join(home, ".ssh", "config"))
	if err != nil {
		c.warn("no ~/.ssh/config; to connect with ssh <alias>, add this line to it: %s", sshconfig.IncludeLine)
		return
	}
	defer f.Close()
	sawHost := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		switch strings.ToLower(fields[0]) {
		case "host", "match":
			sawHost = true
		case "include":
			for _, arg := range fields[1:] {
				if strings.Contains(arg, "ssm-tunnel/ssh_config") {
					if sawHost {
						c.warn("the Include in ~/.ssh/config comes after a Host block and is swallowed by it; move it to the top of the file")
					} else {
						c.ok("~/.ssh/config Includes the generated ssh_config")
					}
					return
				}
			}
		}
	}
	c.warn("~/.ssh/config does not Include the generated snippet; to connect with ssh <alias>, add this line at the top of the file: %s", sshconfig.IncludeLine)
}
