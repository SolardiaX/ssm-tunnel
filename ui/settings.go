package main

import (
	"errors"
	"sort"
	"strconv"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// The Settings window (4.1, "Editing from the app"): the app's own preferences, which apply at once, and the
// config file's settings, which the core writes into config.yaml when the user saves (config.get / config.update,
// docs/rpc-protocol.md). The UI never writes the file: it sends the changed values, and the core validates them
// with the same rules as loading the file.

// Error codes of config.update.
const (
	errConflict      = -32010 // the file changed since config.get
	errInvalidConfig = -32011 // the change would make the config invalid
)

// SettingValue is one editable setting: its effective value and whether config.yaml sets it.
type SettingValue struct {
	Value any  `json:"value"`
	Set   bool `json:"set"`
}

// ConfigView is config.get's result.
type ConfigView struct {
	Revision string                  `json:"revision"`
	Path     string                  `json:"path"`
	Error    *Msg                    `json:"error,omitempty"`
	Defaults map[string]SettingValue `json:"defaults"`
	Profiles []ProfileSettings       `json:"profiles"`
}

// ProfileSettings are a profile's settings and its tunnels'.
type ProfileSettings struct {
	Profile string                  `json:"profile"`
	Values  map[string]SettingValue `json:"values"`
	Tunnels []TunnelSettings        `json:"tunnels"`
}

// TunnelSettings are one tunnel's settings; the identity fields are shown, not edited.
type TunnelSettings struct {
	ID         string                  `json:"id"`
	Region     string                  `json:"region"`
	Target     string                  `json:"target"`
	RemotePort int                     `json:"remotePort"`
	Values     map[string]SettingValue `json:"values"`
}

// UpdateEffects is config.update's result: what saving does (or did).
type UpdateEffects struct {
	Revision   string   `json:"revision"`
	Disconnect []string `json:"disconnect"`
	Renamed    []struct {
		Old string `json:"old"`
		New string `json:"new"`
	} `json:"renamed"`
}

// Setting kinds, as the core defines them.
const (
	kindInt      = "int"
	kindBool     = "bool"
	kindDuration = "duration"
	kindString   = "string"
	kindList     = "list"
	kindBlock    = "block"
)

// settingKinds are the kinds of the editable settings, by scope and key (mirrors internal/config).
var settingKinds = map[string]map[string]string{
	"defaults": {
		"port_base": kindInt, "idle_timeout": kindDuration, "startup_grace": kindDuration,
		"idle_session_window": kindDuration, "generate_ssh_config": kindBool, "notify_on_idle": kindBool,
		"ssh.public_key": kindString, "ssh.key_rotation": kindDuration,
		"rdp.os_user": kindString, "rdp.group": kindList, "rdp.scramble_on_disconnect": kindBool,
	},
	"profile": {"regions": kindList},
	"tunnel": {
		"name": kindString, "local_port": kindInt, "idle_timeout": kindDuration,
		"ssh": kindBlock, "ssh.os_user": kindString, "ssh.public_key": kindString,
		"rdp.provision_account": kindBool, "rdp.os_user": kindString, "rdp.group": kindList,
		"rdp.scramble_on_disconnect": kindBool,
	},
}

// requiredSetting is a key every tunnel must set (4.1): it has no default to go back to.
func requiredSetting(scope, key string) bool {
	return scope == "tunnel" && (key == "name" || key == "local_port")
}

// settingsForm holds the drafts of one scope's settings. Text fields and switches write through the pointers.
type settingsForm struct {
	scope, id string
	orig      map[string]SettingValue
	text      map[string]*string
	on        map[string]*bool
	reset     map[string]bool // back to the default when saved (the key is removed from the file)
}

func newSettingsForm(scope, id string, vals map[string]SettingValue) *settingsForm {
	f := &settingsForm{scope: scope, id: id, orig: vals, text: map[string]*string{}, on: map[string]*bool{}, reset: map[string]bool{}}
	for key, kind := range settingKinds[scope] {
		v := vals[key]
		switch kind {
		case kindBool, kindBlock:
			b, _ := v.Value.(bool)
			f.on[key] = &b
		default:
			s := valueText(v.Value)
			f.text[key] = &s
		}
	}
	return f
}

// valueText shows a value in a text field: numbers as integers, lists comma separated.
func valueText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case []any:
		parts := make([]string, 0, len(x))
		for _, p := range x {
			parts = append(parts, valueText(p))
		}
		return strings.Join(parts, ", ")
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}

func splitList(s string) []string {
	out := []string{}
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// errBadNumber means a number field doesn't hold an integer; key says which.
type errBadNumber struct{ key string }

func (e errBadNumber) Error() string { return "not a number: " + e.key }

// changes lists what differs from the loaded values, as config.update wants them (value nil removes the key).
func (f *settingsForm) changes() ([]map[string]any, error) {
	var out []map[string]any
	add := func(key string, v any) {
		out = append(out, map[string]any{"scope": f.scope, "id": f.id, "key": key, "value": v})
	}
	keys := make([]string, 0, len(settingKinds[f.scope]))
	for k := range settingKinds[f.scope] {
		keys = append(keys, k)
	}
	sort.Strings(keys) // "ssh" before "ssh.os_user": a block is created before the keys inside it
	for _, key := range keys {
		kind, orig := settingKinds[f.scope][key], f.orig[key]
		if f.reset[key] {
			if orig.Set {
				add(key, nil)
			}
			continue
		}
		switch kind {
		case kindBool:
			if b, _ := orig.Value.(bool); *f.on[key] != b {
				add(key, *f.on[key])
			}
		case kindBlock:
			if b, _ := orig.Value.(bool); *f.on[key] != b {
				if *f.on[key] {
					add(key, map[string]any{})
				} else {
					add(key, nil)
				}
			}
		case kindInt:
			s := strings.TrimSpace(*f.text[key])
			if s == valueText(orig.Value) {
				continue
			}
			n, err := strconv.Atoi(s)
			if err != nil {
				return nil, errBadNumber{key}
			}
			add(key, n)
		case kindList:
			s := splitList(*f.text[key])
			if strings.Join(s, ", ") == valueText(orig.Value) {
				continue
			}
			if len(s) == 0 {
				if orig.Set {
					add(key, nil) // emptied: back to the default
				}
				continue
			}
			add(key, s)
		default: // strings and durations
			s := strings.TrimSpace(*f.text[key])
			if s == valueText(orig.Value) {
				continue
			}
			if s == "" {
				if orig.Set {
					add(key, nil)
				}
				continue
			}
			add(key, s)
		}
	}
	return out, nil
}

func (f *settingsForm) dirty() bool {
	ch, err := f.changes()
	return err != nil || len(ch) > 0
}

// settingsTab is a page of the Settings window.
type settingsTab string

const (
	tabGeneral  settingsTab = "general"
	tabTunnels  settingsTab = "tunnels"
	tabAdvanced settingsTab = "advanced"
)

// formState is the status line and progress of a window that saves a settingsForm.
type formState struct {
	status  string
	failed  bool
	working bool
}

func (st *formState) fail(text string) { st.status, st.failed, st.working = text, true, false }

type settingsWindow struct {
	w    *app.Window
	tab  settingsTab
	view *ConfigView
	form *settingsForm
	// addProfile is the profile picked on the Accounts page.
	addProfile string
	formState
}

// openSettings opens the Settings window, or brings it forward.
func (c *controller) openSettings() {
	if s := c.settingsWin; s != nil {
		s.w.Show()
		return
	}
	s := &settingsWindow{tab: tabGeneral}
	s.w = c.openWindow(L("settings.window.title"), 600, 560, func(cx ui.C) { c.settingsPage(cx, s) },
		func() { c.settingsWin = nil })
	if s.w == nil {
		return
	}
	c.settingsWin = s
	c.loadSettings(s, "")
}

// loadSettings reads the settings from the core; status, if set, is shown afterwards.
func (c *controller) loadSettings(s *settingsWindow, status string) {
	callThen(c, "config.get", nil, func(v ConfigView, err error) {
		if err != nil {
			s.fail(err.Error())
			return
		}
		s.view = &v
		s.form = newSettingsForm("defaults", "", v.Defaults)
		s.status, s.failed = status, false
	})
}

// saveForm validates a form's changes with a dry run, asks when saving disconnects or renames tunnels, then saves.
// reload reads the settings again (with a status line to show); it also runs when the file changed elsewhere.
func (c *controller) saveForm(st *formState, revision string, f *settingsForm, reload func(status string)) {
	changes, err := f.changes()
	if err != nil {
		var bn errBadNumber
		if errors.As(err, &bn) {
			st.fail(L("settings.bad_number", "field", L("settings.field."+bn.key)))
		}
		return
	}
	if len(changes) == 0 {
		return
	}
	params := map[string]any{"revision": revision, "changes": changes, "dryRun": true}
	st.working = true
	fail := func(err error) {
		var re *rpcError
		if errors.As(err, &re) && re.Code == errConflict {
			st.working = false
			reload(L("msg.config.changed_outside"))
			return
		}
		st.fail(err.Error())
	}
	callThen(c, "config.update", params, func(eff UpdateEffects, err error) {
		if err != nil {
			fail(err)
			return
		}
		save := func() {
			params["dryRun"] = false
			callThen(c, "config.update", params, func(_ UpdateEffects, err error) {
				if err != nil {
					fail(err)
					return
				}
				st.working = false
				reload(L("settings.saved"))
			})
		}
		if body := effectsText(eff); body != "" {
			c.openDialog(dialog{title: L("settings.confirm_save"), body: body, ok: L("button.save"),
				onOK: save, onCancel: func() { st.working = false }})
			return
		}
		save()
	})
}

// effectsText says what saving does to running tunnels and SSH aliases, or "" when nothing worth asking about.
func effectsText(eff UpdateEffects) string {
	var parts []string
	if len(eff.Disconnect) > 0 {
		parts = append(parts, L("settings.effect.disconnect", "names", strings.Join(eff.Disconnect, ", ")))
	}
	for _, r := range eff.Renamed {
		parts = append(parts, L("settings.effect.renamed", "old", r.Old, "new", r.New))
	}
	return strings.Join(parts, "\n\n")
}

// statusRow is a window's bottom row: progress, the status line, then its buttons.
func statusRow(cx ui.C, st *formState, buttons func()) {
	ui.Row(cx).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		if st.working {
			ui.Spinner(cx).Size(14, 14)
		}
		line := ui.Wrap(cx, st.status).FontSize(11).Grow(1).MaxLines(3)
		if st.failed {
			line.Color(cx.Theme().WarningColor())
		} else {
			line.Muted()
		}
		if buttons != nil {
			buttons()
		}
	})
}

// formFooter is the status line with Revert and Save.
func (c *controller) formFooter(cx ui.C, st *formState, f *settingsForm, revert, save func()) {
	statusRow(cx, st, func() {
		canSave := f != nil && !st.working && f.dirty()
		if button(cx, L("button.revert")).Secondary().Disabled(!canSave).Clicked() {
			c.later(revert)
		}
		if button(cx, L("button.save")).Disabled(!canSave).Clicked() {
			c.later(save)
		}
	})
}

func (c *controller) settingsPage(cx ui.C, s *settingsWindow) {
	ui.Column(cx).Fill().Pad(20).Gap(14).Children(func() {
		tabs := []settingsTab{tabGeneral, tabAccounts, tabTunnels, tabAdvanced}
		ui.Tabs(cx, &s.tab, tabs, func(t settingsTab) string { return L("settings.tab." + string(t)) })
		ui.Scroll(cx).FillWidth().Grow(1).Children(func() {
			ui.Column(cx).FillWidth().Gap(14).Children(func() {
				switch s.tab {
				case tabGeneral:
					c.settingsGeneral(cx, s)
				case tabAccounts:
					if c.configReady(cx, s) {
						c.settingsAccounts(cx, s)
					}
				default:
					c.settingsConfig(cx, s)
				}
			})
		})
		if s.tab == tabGeneral || s.tab == tabAccounts {
			// The app's preferences apply at once; so do account changes (with a status line for them).
			if s.tab == tabAccounts {
				statusRow(cx, &s.formState, nil)
			}
			return
		}
		reload := func(status string) { c.loadSettings(s, status) }
		c.formFooter(cx, &s.formState, s.form, func() { reload("") }, func() {
			if s.view != nil {
				c.saveForm(&s.formState, s.view.Revision, s.form, reload)
			}
		})
	})
}

// settingsGeneral is the app's own preferences: they apply at once and are not part of config.yaml.
//
// The controls show values that live elsewhere (the core, the login item, the prefs file), so each frame builds them
// from there. Viva writes a click into the value after the frame that drew the control, so a frame's local copy
// never sees it: the change is taken from Changed(), which reports it with the new value.
func (c *controller) settingsGeneral(cx ui.C, s *settingsWindow) {
	section(cx, L("settings.section.app"), func() {
		if c.snap != nil {
			auto := c.snap.AutoLogin
			settingRow(cx, L("settings.auto_login"), L("settings.auto_login.help"), func() {
				if ui.Switch(cx, &auto, "").Changed() {
					c.later(func() {
						c.do("settings.set", map[string]any{"key": "autoLogin", "value": strconv.FormatBool(auto)}, nil)
					})
				}
			})
		}
		if st := launchAtLogin(); st != loginUnavailable {
			on := st == loginOn || st == loginNeedsApproval
			help := ""
			if st == loginNeedsApproval {
				help = L("settings.needs_approval.body")
			}
			settingRow(cx, L("settings.launch_at_login"), help, func() {
				if ui.Switch(cx, &on, "").Changed() {
					c.later(func() { c.toggleLaunchAtLogin(st) })
				}
			})
		}
		lang := c.lang
		choices := append([]string{"system"}, supportedLanguages...)
		settingRow(cx, L("settings.language"), "", func() {
			if ui.Select(cx, &lang, choices, func(l string) string {
				if l == "system" {
					return L("settings.language.system", "language", languageName(systemLanguage()))
				}
				return languageName(l)
			}).Width(240).Changed() && lang != c.lang {
				c.later(func() { c.setLang(lang) })
			}
		})
		hints := c.prefs.hintsOn()
		hintsHelp := L("settings.hints.tip")
		if !c.notifyOK {
			// Without system notifications background events show as hints too, whatever the setting says (4.4).
			hintsHelp += "\n" + L("settings.hints.fallback")
		}
		settingRow(cx, L("settings.hints"), hintsHelp, func() {
			if ui.Switch(cx, &hints, "").Changed() {
				c.later(func() {
					c.prefs.HintsOff = !hints
					savePrefs(c.prefs)
				})
			}
		})
	})
	section(cx, L("settings.section.file"), func() {
		ui.Wrap(cx, L("settings.file.help")).FontSize(11).Muted()
		ui.Row(cx).Gap(8).Children(func() {
			if button(cx, L("settings.edit_config")).Secondary().Clicked() {
				c.later(c.editConfig)
			}
			if button(cx, L("settings.reload_config")).Secondary().Clicked() {
				c.later(func() {
					// The core notifies what the reload found; the pages here show the file's values again.
					c.doThen("config.reload", nil, func() { c.loadSettings(s, L("settings.reloaded")) }, nil)
				})
			}
		})
		if s.status != "" {
			statusRow(cx, &s.formState, nil)
		}
	})
}

// settingsConfig is the tunnel defaults (or the advanced ones) from config.yaml.
func (c *controller) settingsConfig(cx ui.C, s *settingsWindow) {
	if !c.configReady(cx, s) {
		return
	}
	f := s.form
	if s.tab == tabAdvanced {
		section(cx, L("settings.section.timing"), func() {
			c.durationField(cx, f, "startup_grace")
			c.durationField(cx, f, "idle_session_window")
		})
		section(cx, L("settings.section.config_file"), func() {
			ui.Wrap(cx, s.view.Path).FontSize(11).Mono().Muted()
		})
		return
	}
	section(cx, L("settings.section.connections"), func() {
		c.durationField(cx, f, "idle_timeout")
		c.boolField(cx, f, "notify_on_idle")
		c.textField(cx, f, "port_base", "23000", 120)
	})
	section(cx, L("settings.section.ssh"), func() {
		c.boolField(cx, f, "generate_ssh_config")
		c.publicKeyField(cx, f, "ssh.public_key")
		c.durationField(cx, f, "ssh.key_rotation")
	})
	section(cx, L("settings.section.rdp"), func() {
		ui.Wrap(cx, L("settings.rdp.help")).FontSize(11).Muted()
		c.textField(cx, f, "rdp.os_user", L("settings.rdp.os_user.placeholder"), 240)
		c.textField(cx, f, "rdp.group", "Remote Desktop Users", 280)
		c.boolField(cx, f, "rdp.scramble_on_disconnect")
	})
}

// configReady shows a spinner while the settings load, or the config's error; it reports whether they can be edited.
func (c *controller) configReady(cx ui.C, s *settingsWindow) bool {
	if s.view == nil {
		ui.Spinner(cx).Size(16, 16)
		return false
	}
	if s.view.Error != nil {
		ui.Wrap(cx, s.view.Error.Full()).FontSize(12).Color(cx.Theme().WarningColor())
		if button(cx, L("settings.edit_config")).Secondary().Clicked() {
			c.later(c.editConfig)
		}
		return false
	}
	return true
}

// settingRow is a label (with optional help below it) and a control.
func settingRow(cx ui.C, label, help string, control func()) {
	cx = cx.Key(label)
	ui.Row(cx).FillWidth().Gap(14).Items(ui.Start).Children(func() {
		ui.Column(cx).Width(190).Shrink(0).Gap(2).Children(func() {
			ui.Wrap(cx, label).FontSize(12)
			if help != "" {
				ui.Wrap(cx, help).FontSize(10).Muted()
			}
		})
		ui.Column(cx).Grow(1).Gap(4).Children(control)
	})
}

// fieldRow is settingRow for a config setting: the help line, and "Use Default" while the file sets it.
func (c *controller) fieldRow(cx ui.C, f *settingsForm, key string, control func()) {
	help := lookup("settings.field."+key+".help", "")
	settingRow(cx, L("settings.field."+key), help, func() {
		if f.reset[key] {
			ui.Row(cx).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(cx, L("settings.reset_pending")).FontSize(12).Muted()
				if ui.Button(cx.Part("undo"), L("button.undo")).Ghost().Small().Clicked() {
					delete(f.reset, key)
				}
			})
			return
		}
		ui.Row(cx).Gap(8).Items(ui.Center).Children(func() {
			control()
			if f.orig[key].Set && !requiredSetting(f.scope, key) && ui.Button(cx.Part("reset"), L("settings.use_default")).Ghost().Small().Color(cx.Theme().Primary).
				FontSize(11).Tooltip(L("settings.use_default.tip")).Clicked() {
				f.reset[key] = true
			}
		})
	})
}

func (c *controller) textField(cx ui.C, f *settingsForm, key, placeholder string, width float32) {
	c.fieldRow(cx, f, key, func() {
		ui.TextField(cx.Key(key), f.text[key], "", placeholder).Width(width)
	})
}

func (c *controller) durationField(cx ui.C, f *settingsForm, key string) {
	c.textField(cx, f, key, "30s · 5m · 2h · 30d · 0", 160)
}

func (c *controller) boolField(cx ui.C, f *settingsForm, key string) {
	c.fieldRow(cx, f, key, func() { ui.Switch(cx.Key(key), f.on[key], "") })
}

// publicKeyField is a path to a .pub file, with a file picker; empty means the app-managed key (4.6).
func (c *controller) publicKeyField(cx ui.C, f *settingsForm, key string) {
	c.fieldRow(cx, f, key, func() {
		ui.TextField(cx.Key(key), f.text[key], "", L("settings.public_key.placeholder")).Width(260)
		if button(cx.Part("choose"), L("settings.choose")).Secondary().Small().Clicked() {
			ui.OpenFiles(cx, ui.OpenFileOptions{Title: L("settings.field." + key),
				Filters: []app.FileFilter{{Name: L("settings.public_key.filter"), Pattern: "*.pub"}}, ShowHiddenFiles: true},
				func(files []gfx.FileDropFile, err error) {
					if err == nil && len(files) == 1 {
						path := ui.FilePath(files[0])
						c.later(func() { *f.text[key] = path })
					}
				})
		}
	})
}

// toggleLaunchAtLogin is the Settings switch for "Launch at Login" (4.9).
func (c *controller) toggleLaunchAtLogin(st loginItemStatus) {
	if err := setLaunchAtLogin(st == loginOff); err != nil {
		c.inform(L("settings.launch_at_login_failed"), err.Error())
	}
	if launchAtLogin() == loginNeedsApproval {
		c.inform(L("settings.needs_approval"), L("settings.needs_approval.body"))
		openLoginItemsSettings()
	}
}
