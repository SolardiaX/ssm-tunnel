package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"ssm-tunnel/internal/auth"
)

var kindLabel = map[auth.Kind]string{
	auth.KindSSO:        "SSO",
	auth.KindProcess:    "credential_process",
	auth.KindAssumeRole: "AssumeRole",
	auth.KindStatic:     "static keys",
	auth.KindUnknown:    "unknown",
}

func cmdLogin(args []string) (int, error) {
	if len(args) > 1 {
		return ExitUsage, errors.New("usage: ssmt login [<profile>]")
	}
	files, err := auth.DefaultFiles()
	if err != nil {
		return ExitUsage, err
	}
	profiles, err := auth.LoadProfiles(files)
	if err != nil {
		return ExitUsage, fmt.Errorf("read %s: %w", files.Config, err)
	}
	if len(args) == 0 {
		if len(profiles) == 0 {
			fmt.Printf("No profiles in %s\n", files.Config)
			return ExitOK, nil
		}
		// List unusable profiles too, with the reason; do not hide them (4.2).
		for _, p := range profiles {
			mark, note := "✓", kindLabel[p.Kind]
			if !p.Allowed {
				mark, note = "✗", note+": unusable, "+p.Reason.String()
			}
			fmt.Printf("  %s %-24s %s\n", mark, p.Name, note)
		}
		return ExitOK, nil
	}

	p, ok := auth.Find(profiles, args[0])
	if !ok {
		return ExitUsage, fmt.Errorf("no profile %q in %s", args[0], files.Config)
	}
	if !p.Allowed {
		return ExitCredentials, fmt.Errorf("profile %q is unusable: %s", p.Name, p.Reason)
	}

	ctx := context.Background()
	id, err := auth.CheckIdentity(ctx, p)
	if err != nil && p.Kind == auth.KindSSO && !errors.Is(err, auth.ErrEnvCredentials) {
		fmt.Printf("The SSO session for %s is not valid; opening the browser to authorize...\n", p.Name)
		if lerr := auth.SSOLogin(ctx, p, os.Stdout); lerr != nil {
			return ExitCredentials, lerr
		}
		id, err = auth.CheckIdentity(ctx, p)
	}
	if err != nil {
		hint := ""
		if p.Kind == auth.KindProcess {
			hint = "\n(credential_process failed: re-authenticate the way that credential tool requires, then try again)"
		}
		return ExitCredentials, fmt.Errorf("%s sign-in failed: %w%s", p.Name, err, hint)
	}
	rememberLogin(p.Name, true)
	line := fmt.Sprintf("✓ %s (%s) signed in", p.Name, id.Account)
	if s := id.ExpiresIn(time.Now()); s != "" {
		line += " · " + s
	}
	fmt.Println(line)
	return ExitOK, nil
}
