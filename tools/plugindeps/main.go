// Command plugindeps checks that the modules on session-manager-plugin's data path are exactly the copies the plugin
// vendors at the commit go.mod pins (design doc 5.1).
//
// The plugin source has no go.mod: AWS builds it GOPATH-style from vendor/, so the vendored copies are what it is
// tested with. Go cannot see that and would pick the latest version of each dependency; go.mod therefore pins these
// modules by hand, and this command catches drift (a `go get -u`, a plugin update that moved them). It compares
// every .go file of each module, as go.mod resolves it, with the vendored file on GitHub.
//
// Usage: go run ./tools/plugindeps
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const pluginModule = "github.com/aws/session-manager-plugin"

// checked are the modules whose behavior is part of the session protocol: the WebSocket client and the stream
// multiplexer. The rest of the plugin's dependencies (the AWS SDK, golang.org/x, logging) are shared with ssmt or
// off the data path, and follow ssmt's own versions.
var checked = []string{"github.com/xtaci/smux", "github.com/gorilla/websocket"}

type module struct {
	Path, Version, Dir string
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "plugindeps:", err)
		os.Exit(1)
	}
}

func run() error {
	mods, err := list(append([]string{pluginModule}, checked...))
	if err != nil {
		return err
	}
	commit := mods[pluginModule].Version
	if i := strings.LastIndex(commit, "-"); i >= 0 {
		commit = commit[i+1:] // v0.0.0-<date>-<12-hex commit>
	}
	bad := 0
	for _, path := range checked {
		m := mods[path]
		n, diffs, err := compare(commit, m)
		if err != nil {
			return err
		}
		if len(diffs) > 0 {
			bad++
			fmt.Printf("✗ %s %s differs from the plugin's vendored copy at %s: %s\n", path, m.Version, commit, strings.Join(diffs, ", "))
			continue
		}
		fmt.Printf("✓ %s %s matches the plugin's vendored copy (%d files)\n", path, m.Version, n)
	}
	if bad > 0 {
		return fmt.Errorf("%d modules differ; pin them in go.mod to the versions the plugin vendors", bad)
	}
	return nil
}

func list(paths []string) (map[string]module, error) {
	cmd := exec.Command("go", append([]string{"list", "-m", "-json"}, paths...)...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %w", err)
	}
	mods := map[string]module{}
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var m module
		if err := dec.Decode(&m); err != nil {
			return nil, err
		}
		if m.Dir == "" {
			return nil, fmt.Errorf("%s is not downloaded; run go mod download", m.Path)
		}
		mods[m.Path] = m
	}
	return mods, nil
}

var client = &http.Client{Timeout: 30 * time.Second}

// compare returns how many files were compared and which ones differ (or are not vendored at all).
func compare(commit string, m module) (int, []string, error) {
	var diffs []string
	n := 0
	err := filepath.WalkDir(m.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") {
			return err
		}
		rel, _ := filepath.Rel(m.Dir, p)
		rel = filepath.ToSlash(rel)
		local, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		url := "https://raw.githubusercontent.com/aws/session-manager-plugin/" + commit + "/vendor/src/" + m.Path + "/" + rel
		resp, err := client.Get(url)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		n++
		switch resp.StatusCode {
		case http.StatusOK:
			remote, err := io.ReadAll(resp.Body)
			if err != nil {
				return err
			}
			if !bytes.Equal(local, remote) {
				diffs = append(diffs, rel)
			}
		case http.StatusNotFound:
			diffs = append(diffs, rel+" (not vendored)")
		default:
			return fmt.Errorf("%s: %s", url, resp.Status)
		}
		return nil
	})
	return n, diffs, err
}
