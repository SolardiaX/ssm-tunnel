package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// The About window: version, component status, diagnostics, third-party licenses. It shows no account or instance
// IDs; diagnostics replace the home directory with ~ so they can go straight into an issue.

// Set by build-app.sh (-ldflags -X): the git describe version, the commit and the project's page.
var (
	fullVersion = ""
	commit      = ""
	repoURL     = ""
)

func appVersion() string {
	v := strings.TrimPrefix(fullVersion, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	if v == "" || strings.Count(v, ".") < 1 {
		return "0.0.0"
	}
	return v
}

func appCommit() string {
	if commit == "" {
		return "dev"
	}
	return commit
}

// tilde replaces the home directory with ~: the user name in a path is personal information too.
func tilde(path string) string {
	home, err := os.UserHomeDir()
	if err == nil && home != "" && strings.HasPrefix(path, home) {
		return "~" + path[len(home):]
	}
	return path
}

func (c *controller) coreMatches() bool {
	return fullVersion == "" || c.coreVersion == "" || c.coreVersion == fullVersion
}

func (c *controller) pluginVerified() bool {
	return c.check.PluginVersion != "" && c.check.PluginVersion == c.check.TestedVersion
}

func osVersion() string {
	return runtime.GOOS + " " + systemVersion() + " · " + runtime.GOARCH
}

// diagnostics is for an issue report: always English, whatever the UI language, so maintainers can read it.
func (c *controller) diagnostics(configPath string) string {
	core := c.coreVersion
	if core == "" {
		core = "unknown"
	}
	if !c.coreMatches() {
		core += " (app is " + fullVersion + ")"
	}
	plugin := c.check.PluginVersion
	if plugin == "" {
		plugin = "unknown"
	}
	if c.pluginVerified() {
		plugin += " (verified)"
	} else {
		tested := c.check.TestedVersion
		if tested == "" {
			tested = "?"
		}
		plugin += " (verified: " + tested + ")"
	}
	source := "unknown"
	if c.check.Plugin != "" {
		source = "built in"
	}
	lines := []string{
		"SSM Tunnel " + appVersion() + " (" + appCommit() + ")",
		"core: " + core,
		"session-manager-plugin: " + plugin + ", " + source,
		"OS: " + osVersion(),
		"UI language: " + language() + " (setting: " + c.lang + ")",
		"config: " + tilde(configPath),
		"logs: " + tilde(logDir()),
	}
	for _, w := range c.check.Warnings {
		lines = append(lines, "self-check: "+tilde(w.English()))
	}
	return strings.Join(lines, "\n")
}

type aboutState struct {
	configPath string
	copiedAt   time.Time
	icon       gfx.Bitmap
	hasIcon    bool
	tertiary   gfx.Color
}

func newAboutState(configPath string) *aboutState {
	s := &aboutState{configPath: configPath}
	s.icon, s.hasIcon = appIcon(88)
	p, _ := nativeColors()
	s.tertiary = p.tertiary
	return s
}

func (c *controller) about() {
	callThen(c, "config.path", nil, func(v struct {
		Path string `json:"path"`
	}, _ error) {
		if c.aboutWin != nil {
			c.aboutWin.Close()
		}
		s := newAboutState(v.Path)
		var w *app.Window
		w = c.openWindow(L("menu.about"), 400, 500, func(cx ui.C) { c.aboutPage(cx, s) }, func() {
			if c.aboutWin == w {
				c.aboutWin = nil
			}
		})
		c.aboutWin = w
	})
	if c.core == nil { // demo mode: no core to ask
		s := newAboutState("")
		c.aboutWin = c.openWindow(L("menu.about"), 400, 500, func(cx ui.C) { c.aboutPage(cx, s) }, nil)
	}
}

func (c *controller) aboutPage(cx ui.C, s *aboutState) {
	th := cx.Theme()
	ui.Column(cx).FillWidth().Pad(24).Gap(14).Items(ui.Center).Children(func() {
		if s.hasIcon {
			ui.Image(cx, s.icon).Size(88, 88)
		}
		ui.Column(cx).Gap(3).Items(ui.Center).Children(func() {
			ui.Text(cx, "SSM Tunnel").FontSize(17).Bold()
			ui.Text(cx, L("about.version", "version", appVersion(), "commit", appCommit())).FontSize(12).Muted()
		})
		// The component grid: labels in secondary text, values beside them (12 points, macOS's callout size).
		ui.Column(cx).FillWidth().Pad(12).Gap(7).Radius(8).Background(th.Muted).Children(func() {
			row := func(label string, value func()) {
				ui.Row(cx.Key(label)).FillWidth().Gap(14).Items(ui.Start).Children(func() {
					ui.Text(cx, label).FontSize(12).Muted().Width(142).Shrink(0)
					ui.Column(cx).Grow(1).Gap(2).Children(value)
				})
			}
			row("core", func() {
				if c.coreMatches() {
					ui.Text(cx, L("about.core.matches")).FontSize(12)
				} else {
					ui.Text(cx, L("about.core.mismatch", "version", c.coreVersion)).FontSize(12).Color(th.WarningColor())
				}
			})
			row("session-manager-plugin", func() {
				ui.Row(cx).Gap(6).Children(func() {
					v := c.check.PluginVersion
					if v == "" {
						v = L("about.unknown")
					}
					ui.Text(cx, v).FontSize(12)
					if c.pluginVerified() {
						ui.Row(cx.Part("verified")).Gap(3).Items(ui.Center).Children(func() {
							if !icon(cx, "checkmark.seal.fill", 11, th.Success) {
								ui.Text(cx, "✓").FontSize(12).Color(th.Success)
							}
							ui.Text(cx, L("about.verified")).FontSize(12).Color(th.Success)
						})
					} else {
						tested := c.check.TestedVersion
						if tested == "" {
							tested = "?"
						}
						tc := cx.Part("unverified")
						ui.Text(tc, "⚠ "+L("about.unverified")).FontSize(12).Color(th.WarningColor()).Hit(ui.ID(tc), L("about.unverified")).
							Tooltip(L("about.unverified.tip", "version", tested))
					}
				})
				// The plugin source is compiled into the core (5.1); the path is ssmt itself, empty only if the core
				// didn't answer.
				if c.check.Plugin != "" {
					ui.Text(cx, L("about.plugin.builtin")).FontSize(10).Muted().Ellipsis()
				} else {
					ui.Text(cx, L("about.unknown")).FontSize(10).Color(th.WarningColor())
				}
			})
			row(osName(), func() { ui.Text(cx, systemVersion()+" · "+runtime.GOARCH).FontSize(12) })
		})
		ui.Row(cx).Gap(8).Children(func() {
			label := L("about.copy_diagnostics")
			if time.Since(s.copiedAt) < 1500*time.Millisecond {
				label = L("alert.copied")
				cx.Canvas().RequestFrame()
			}
			if button(cx.Part("copy"), label).Secondary().Tooltip(L("about.copy_diagnostics.tip")).Clicked() {
				c.later(func() {
					app.SetClipboardText(c.diagnostics(s.configPath))
					s.copiedAt = time.Now()
				})
			}
			if button(cx, L("menu.open_logs")).Secondary().Clicked() {
				c.later(openLogs)
			}
		})
		ui.Wrap(cx, L("about.privacy")).FontSize(10).Muted().TextCenter().FillWidth()
		ui.Row(cx).Gap(14).Children(func() {
			if strings.HasPrefix(repoURL, "https://") && link(cx, L("about.homepage"), 10) {
				c.later(func() { app.OpenURL(repoURL) })
			}
			if link(cx, L("about.licenses"), 10) {
				c.later(func() { c.licenses("github.com/aws/session-manager-plugin") })
			}
		})
		ui.Column(cx).Gap(2).Items(ui.Center).Children(func() {
			ui.Text(cx, L("about.copyright")).FontSize(10).Color(s.tertiary)
			if link(cx, L("about.license"), 10) {
				c.later(func() { c.licenses(ourName) })
			}
		})
	})
}

// link is a text link in the accent color, as macOS shows links.
func link(cx ui.C, label string, size float32) bool {
	return button(cx.Key(label), label).Ghost().Link().FontSize(size).Height(size + 6).PadX(0).Clicked()
}

func osName() string {
	switch runtime.GOOS {
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	}
	return "Linux"
}

// MARK: licenses

const ourName = "SSM Tunnel"

// licenseComponent is one entry in the license viewer: a component, its SPDX license and the full texts.
type licenseComponent struct {
	Name    string   `json:"name"`
	License string   `json:"license"`
	Modules []string `json:"modules"`
	Text    string   `json:"text"`
	Notice  string   `json:"notice"`
}

// loadLicenses reads the licenses shipped in the app (Resources/Licenses): our own, Viva's (the UI), and the Go
// modules linked into the core, the session-manager-plugin source included (components.json, from
// tools/gennotices). License texts are legal documents and are never translated.
func loadLicenses() []licenseComponent {
	dir := ""
	if exe, err := os.Executable(); err == nil {
		dir = filepath.Join(filepath.Dir(exe), "..", "Resources", "Licenses")
	}
	if r := os.Getenv("SSMT_UI_RESOURCES"); r != "" {
		dir = filepath.Join(r, "Licenses") // tests
	}
	read := func(name string) string {
		data, _ := os.ReadFile(filepath.Join(dir, name))
		return string(data)
	}
	var out []licenseComponent
	if t := read("LICENSE"); t != "" {
		out = append(out, licenseComponent{Name: ourName, License: "Apache-2.0", Text: t, Notice: read("NOTICE")})
	}
	if t := read("viva-LICENSE"); t != "" {
		notice, extra := read("viva-NOTICE"), read("viva-THIRD_PARTY_NOTICES.md")
		if extra != "" {
			notice = strings.TrimSpace(notice + "\n\n" + extra)
		}
		out = append(out, licenseComponent{Name: "github.com/vivaui/viva", License: "Apache-2.0", Modules: []string{"github.com/vivaui/viva"}, Text: t, Notice: notice})
		// The icons in lucide.go are drawn after Lucide: its section of Viva's notices (ISC, and MIT for the Feather ones).
		if _, sec, ok := strings.Cut(extra, "## Lucide\n"); ok {
			if end := strings.Index(sec, "\n## "); end >= 0 {
				sec = sec[:end]
			}
			out = append(out, licenseComponent{Name: "Lucide", License: "ISC AND MIT", Text: strings.TrimSpace(sec)})
		}
	}
	var core []licenseComponent
	if json.Unmarshal([]byte(read("components.json")), &core) == nil {
		out = append(out, core...)
	}
	return out
}

type licensesState struct {
	items    []licenseComponent
	selected int
}

// licenses opens (or brings forward) the license viewer, selecting a component by name.
func (c *controller) licenses(name string) {
	if c.licensesWin != nil {
		c.licensesWin.Close()
	}
	s := &licensesState{items: loadLicenses()}
	for i, it := range s.items {
		if it.Name == name {
			s.selected = i
		}
	}
	var w *app.Window
	w = c.openWindow(L("licenses.title"), 760, 520, func(cx ui.C) { c.licensesPage(cx, s) }, func() {
		if c.licensesWin == w {
			c.licensesWin = nil
		}
	})
	c.licensesWin = w
}

func (c *controller) licensesPage(cx ui.C, s *licensesState) {
	if len(s.items) == 0 {
		ui.Column(cx).Fill().Pad(30).Gap(8).Center().Children(func() {
			ui.Text(cx, L("about.licenses_missing")).FontSize(14).Bold()
			ui.Wrap(cx, L("about.licenses_missing.body")).Muted().TextCenter()
		})
		return
	}
	ui.Row(cx).Fill().Children(func() {
		ui.Scroll(cx).Width(240).Shrink(0).FillHeight().Children(func() {
			ui.Column(cx).FillWidth().Pad(8).Gap(2).Children(func() {
				for i, it := range s.items {
					rc := cx.KeyInt(i)
					b := button(rc, it.Name).Ghost().FillWidth().Children(func() {
						ui.Column(rc).FillWidth().Gap(1).Children(func() {
							ui.Text(rc, it.Name).FontSize(12).Ellipsis()
							ui.Text(rc, it.License).FontSize(10).Muted()
						})
					})
					if i == s.selected {
						b.Background(cx.Theme().Accent)
					}
					if b.Clicked() {
						i := i
						c.later(func() { s.selected = i })
					}
				}
			})
		})
		ui.Divider(cx).Vertical()
		it := s.items[s.selected]
		ui.Scroll(cx.Key(it.Name)).Grow(1).FillHeight().Children(func() {
			ui.Column(cx).FillWidth().Pad(16).Gap(10).Children(func() {
				ui.Text(cx, it.Name).FontSize(16).Bold()
				ui.Text(cx, L("licenses.license", "license", it.License)).Muted()
				if len(it.Modules) > 0 {
					ui.Text(cx, L("licenses.modules")).FontSize(11).Bold().Muted()
					ui.Wrap(cx, strings.Join(it.Modules, "\n")).FontSize(11).Mono()
				}
				if it.Notice != "" {
					ui.Text(cx, "NOTICE").FontSize(11).Bold().Muted()
					ui.Wrap(cx, it.Notice).FontSize(11).Mono()
				}
				ui.Text(cx, "LICENSE").FontSize(11).Bold().Muted()
				ui.Wrap(cx, it.Text).FontSize(11).Mono()
			})
		})
	})
}
