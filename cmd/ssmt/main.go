// ssmt is the binary shared by the core and the CLI (design doc 5.2, 5.5).
// Phase one ships only the CLI; `ssmt serve --stdio` is the JSON-RPC entry point for the platform UIs.
package main

import (
	"fmt"
	"os"

	"ssm-tunnel/internal/cli"
)

func main() {
	code, err := cli.Run(os.Args[1:])
	if err != nil && err.Error() != "" {
		fmt.Fprintln(os.Stderr, "ssmt:", err)
	}
	os.Exit(code)
}
