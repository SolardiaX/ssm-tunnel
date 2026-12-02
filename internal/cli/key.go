package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"time"

	"ssm-tunnel/internal/core"
	"ssm-tunnel/internal/paths"
)

func cmdKey(args []string) (int, error) {
	if len(args) != 1 {
		return ExitUsage, errors.New("usage: ssmt key show|rotate")
	}
	store, err := core.KeyStore()
	if err != nil {
		return ExitUsage, err
	}
	switch args[0] {
	case "show":
		k, err := store.Load()
		if errors.Is(err, fs.ErrNotExist) {
			fmt.Println("No app-managed key yet; it is generated automatically on the first ssmt connect of an SSH tunnel")
			return ExitOK, nil
		}
		if err != nil {
			return ExitUsage, err
		}
		fmt.Printf("Private key  %s\n", paths.ManagedKeyDisplay)
		fmt.Printf("Public key   %s.pub\n", paths.ManagedKeyDisplay)
		fmt.Printf("Fingerprint  %s\n", k.Fingerprint)
		if age, err := store.Age(time.Now()); err == nil {
			fmt.Printf("Created      %d days ago\n", int(age.Hours()/24))
		}
		fmt.Printf("Public key   %s\n", k.Authorized)
		return ExitOK, nil
	case "rotate":
		stateDir, err := paths.StateDir()
		if err != nil {
			return ExitUsage, err
		}
		k, err := core.RotateKey(stateDir)
		if err != nil {
			return ExitUsage, err
		}
		fmt.Printf("Rotated, new fingerprint %s\n", k.Fingerprint)
		fmt.Println("Instances do not store the public key, so nothing needs to be done on them; existing SSH connections are not affected.")
		fmt.Println("Note: tools such as Termius that import the private key into their own keychain need to re-import " + paths.ManagedKeyDisplay)
		return ExitOK, nil
	}
	return ExitUsage, fmt.Errorf("unknown subcommand %q", args[0])
}
