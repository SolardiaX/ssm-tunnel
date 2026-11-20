package cli

import (
	"errors"
	"fmt"
	"slices"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/state"
)

// rememberLogin records the profile in the state file for automatic sign-in (4.2).
func rememberLogin(profile string, remember bool) {
	stateDir, err := paths.StateDir()
	if err != nil {
		return
	}
	st, _ := state.Load(stateDir)
	has := slices.Contains(st.LoggedInProfiles, profile)
	switch {
	case remember && !has:
		st.LoggedInProfiles = append(st.LoggedInProfiles, profile)
	case !remember && has:
		st.LoggedInProfiles = slices.DeleteFunc(st.LoggedInProfiles, func(p string) bool { return p == profile })
	default:
		return
	}
	st.Save(stateDir)
}

func cmdLogout(args []string) (int, error) {
	if len(args) != 1 {
		return ExitUsage, errors.New("usage: ssmt logout <profile>")
	}
	files, err := auth.DefaultFiles()
	if err != nil {
		return ExitUsage, err
	}
	profiles, err := auth.LoadProfiles(files)
	if err != nil {
		return ExitUsage, err
	}
	p, ok := auth.Find(profiles, args[0])
	if !ok {
		return ExitUsage, fmt.Errorf("no profile %q in %s", args[0], files.Config)
	}
	rememberLogin(p.Name, false)
	fmt.Printf("%s removed from the automatic sign-in list\n", p.Name)
	// The app stores no credentials (section 2); they live in the AWS CLI / SDK's own cache, so say so plainly.
	switch p.Kind {
	case auth.KindSSO:
		fmt.Println("The SSO token is still in the AWS CLI cache (~/.aws/sso/cache); to sign out completely, run aws sso logout (this signs out of all SSO sessions)")
	case auth.KindProcess:
		fmt.Println("Credentials are managed by the credential_process tool itself; sign out the way that tool requires")
	}
	return ExitOK, nil
}
