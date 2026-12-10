// Command SSMTunnel is the ssm-tunnel tray app: the tray menu is the platform's own (NSMenu on macOS, tray_darwin.m;
// Viva's status item elsewhere for now), the windows are drawn with Viva. It runs `ssmt serve --stdio` and talks to it
// over JSON-RPC (docs/rpc-protocol.md); it never reads the config, calls AWS or sees credentials (design doc 5.2).
//
// SSMT_UI_DEMO=<file> shows made-up state from `go run ./tools/demostate <file>` without starting the core.
package main

import (
	"encoding/json"
	"log"
	"os"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// afterStart is a test build's hook (headless.go); nil in release builds.
var afterStart func(*controller)

func main() {
	err := app.RunApplication(func(a *app.Application) error {
		c := newController(a)
		setLanguage(c.lang)
		// Viva needs one window to own the event loop. A titled window would show (and bring the app forward) before
		// Hide takes it off: this one is a 1×1 transparent notification window, which appears without activating
		// anything, so nothing is seen at launch.
		theme := gfx.LightTheme()
		clear := gfx.Color{}
		owner, err := ui.OpenWindow(a, app.Config{Title: "ssmt-owner", Width: 1, Height: 1, WindowMode: app.WindowNotification,
			Origin: &gfx.Point{X: 0, Y: 0}, Transparent: true},
			ui.PageConfig{View: func(ui.C) {}, Theme: &theme, Background: &clear})
		if err != nil {
			return err
		}
		owner.Hide()
		if err := c.startUI(); err != nil {
			return err
		}
		if afterStart != nil {
			afterStart(c)
		}
		if path := os.Getenv("SSMT_UI_DEMO"); path != "" {
			return c.loadDemo(path)
		}
		c.startCore()
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}
}

// demoState is the file tools/demostate writes: the state.get result plus each tunnel's connection info.
type demoState struct {
	StateResult
	Infos  map[string]ConnectInfo `json:"infos"`
	Notify []NotifyEvent          `json:"notify"` // events to show as if the core had sent them
}

// loadDemo shows the state from a demostate file; actions do nothing.
func (c *controller) loadDemo(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var d demoState
	if err := json.Unmarshal(data, &d); err != nil {
		return err
	}
	c.demo, c.coreVersion = true, "demo"
	c.snap, c.check = &d.State, d.SelfCheck
	for _, e := range d.Notify {
		c.present(e)
	}
	if d.Infos != nil {
		c.infos = d.Infos
	}
	c.changed()
	return nil
}
