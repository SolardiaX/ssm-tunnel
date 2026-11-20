package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"

	"ssm-tunnel/internal/rpc"
)

// versionInfo is what `ssmt version` reports.
type versionInfo struct {
	Version  string `json:"version"` // the git tag it was built from (git describe), or "dev"
	Commit   string `json:"commit,omitempty"`
	Protocol int    `json:"protocol"` // UI <-> core protocol version (docs/rpc-protocol.md)
	Go       string `json:"go"`
	Platform string `json:"platform"`
}

func currentVersion() versionInfo {
	v := versionInfo{Version: Version, Protocol: rpc.ProtocolVersion, Go: runtime.Version(),
		Platform: runtime.GOOS + "/" + runtime.GOARCH}
	// Builds without -ldflags (go build, go install) still carry the commit in their build info.
	if bi, ok := debug.ReadBuildInfo(); ok {
		dirty := false
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				if len(s.Value) > 7 {
					v.Commit = s.Value[:7]
				} else {
					v.Commit = s.Value
				}
			case "vcs.modified":
				dirty = s.Value == "true"
			}
		}
		if dirty && v.Commit != "" {
			v.Commit += "-dirty"
		}
	}
	return v
}

func (v versionInfo) String() string {
	s := "ssmt " + v.Version
	if v.Commit != "" {
		s += " (" + v.Commit + ")"
	}
	return fmt.Sprintf("%s, protocol %d, %s %s", s, v.Protocol, v.Go, v.Platform)
}

func cmdVersion(args []string) (int, error) {
	asJSON := false
	for _, a := range args {
		if a != "--json" {
			return ExitUsage, fmt.Errorf("unrecognized argument %q", a)
		}
		asJSON = true
	}
	v := currentVersion()
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return ExitOK, enc.Encode(v)
	}
	fmt.Println(v)
	return ExitOK, nil
}
