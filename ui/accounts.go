package main

import (
	"errors"
	"slices"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

// The Settings window's Accounts page (4.1, "Editing from the app"): which profiles from ~/.aws/config the config
// uses, and the regions each one scans (4.3). Adding and removing go through profile.add / profile.remove, regions
// through config.update; each applies at once (removing asks first).

const tabAccounts settingsTab = "accounts"

// availableProfiles are the usable profiles of ~/.aws/config that the config doesn't use yet.
func (c *controller) availableProfiles() []string {
	var out []string
	if c.snap == nil {
		return out
	}
	for _, a := range c.snap.Accounts {
		if a.Allowed && !a.InConfig {
			out = append(out, a.Profile)
		}
	}
	return out
}

// regionsText says which regions a profile scans.
func regionsText(v SettingValue) string {
	var rs []string
	if list, ok := v.Value.([]any); ok {
		for _, r := range list {
			if s, ok := r.(string); ok {
				rs = append(rs, s)
			}
		}
	}
	if len(rs) == 0 {
		return L("accounts.regions.all")
	}
	return L("accounts.regions", "regions", strings.Join(rs, ", "))
}

func (c *controller) settingsAccounts(cx ui.C, s *settingsWindow) {
	section(cx, L("settings.section.accounts"), func() {
		if len(s.view.Profiles) == 0 {
			ui.Wrap(cx, L("accounts.none")).FontSize(11).Muted()
		}
		for _, p := range s.view.Profiles {
			p := p
			help := regionsText(p.Values["regions"]) + "\n" + L("accounts.tunnels", "count", len(p.Tunnels))
			settingRow(cx, p.Profile, help, func() {
				ui.Row(cx).Gap(8).Children(func() {
					if button(cx.Part("regions"), L("accounts.edit_regions")).Secondary().Small().Clicked() {
						c.later(func() { c.editRegions(s, p) })
					}
					if button(cx.Part("remove"), L("accounts.remove")).Secondary().Small().Clicked() {
						c.later(func() { c.removeProfile(s, p) })
					}
				})
			})
		}
	})
	section(cx, L("settings.section.add_account"), func() {
		ui.Wrap(cx, L("accounts.add.help")).FontSize(11).Muted()
		avail := c.availableProfiles()
		if len(avail) == 0 {
			ui.Wrap(cx, L("accounts.add.none")).FontSize(11).Muted()
			return
		}
		if !slices.Contains(avail, s.addProfile) {
			s.addProfile = avail[0]
		}
		ui.Row(cx).Gap(8).Items(ui.Center).Children(func() {
			ui.Select(cx, &s.addProfile, avail, func(p string) string { return p }).Width(240)
			if button(cx, L("accounts.add")).Disabled(s.working).Clicked() {
				profile := s.addProfile
				c.later(func() { c.addProfile(s, profile) })
			}
		})
	})
}

func (c *controller) addProfile(s *settingsWindow, profile string) {
	s.working = true
	callThen(c, "profile.add", map[string]any{"profile": profile}, func(_ struct{}, err error) {
		if err != nil {
			s.fail(err.Error())
			return
		}
		s.working = false
		c.loadSettings(s, L("accounts.added", "profile", profile))
		c.openDialog(dialog{title: L("accounts.added", "profile", profile), body: L("accounts.added.body"),
			ok: L("account.refresh_instances"), onOK: func() { c.scan(profile, false) }})
	})
}

func (c *controller) removeProfile(s *settingsWindow, p ProfileSettings) {
	body := L("accounts.remove.body.empty")
	if len(p.Tunnels) > 0 {
		names := make([]string, 0, len(p.Tunnels))
		for _, t := range p.Tunnels {
			names = append(names, valueText(t.Values["name"].Value))
		}
		body = L("accounts.remove.body", "count", len(names), "names", strings.Join(names, ", "))
	}
	c.openDialog(dialog{title: L("accounts.remove.confirm", "profile", p.Profile), body: body, ok: L("button.remove"),
		destructive: true, onOK: func() {
			s.working = true
			callThen(c, "profile.remove", map[string]any{"profile": p.Profile}, func(_ RemoveResult, err error) {
				if err != nil {
					s.fail(err.Error())
					return
				}
				s.working = false
				c.loadSettings(s, L("accounts.removed", "profile", p.Profile))
				c.refresh()
			})
		}})
}

// regionsWindow picks the regions a profile scans. The list is the account's enabled regions (regions.list); when
// those can't be listed (not signed in, no ec2:DescribeRegions) it is the regions the app knows.
type regionsWindow struct {
	w        *app.Window
	profile  string
	revision string // of the config the Settings window read
	orig     []string
	list     []string
	on       map[string]*bool
	note     string // why the list is not the account's own
	loading  bool
	settings *settingsWindow
	formState
}

// editRegions opens the regions picker for p (nil if the window could not open).
func (c *controller) editRegions(s *settingsWindow, p ProfileSettings) *regionsWindow {
	r := &regionsWindow{profile: p.Profile, revision: s.view.Revision, settings: s, loading: true, on: map[string]*bool{}}
	if list, ok := p.Values["regions"].Value.([]any); ok {
		for _, v := range list {
			if str, ok := v.(string); ok {
				r.orig = append(r.orig, str)
			}
		}
	}
	r.setList(nil)
	r.w = c.openWindow(L("regions.title", "profile", p.Profile), 560, 560, func(cx ui.C) { c.regionsPage(cx, r) }, nil)
	if r.w == nil {
		return nil
	}
	callThen(c, "regions.list", map[string]any{"profile": p.Profile}, func(v struct {
		Regions []string `json:"regions"`
	}, err error) {
		r.loading = false
		switch {
		case err == nil:
			r.setList(v.Regions)
		case needsLogin(err):
			r.note = L("regions.sign_in_note")
		default:
			r.note = err.Error()
		}
	})
	return r
}

// setList shows the given regions (or the known ones when nil) plus any the profile already has, sorted, keeping
// what is ticked.
func (r *regionsWindow) setList(regions []string) {
	if regions == nil {
		regions = knownRegions()
	}
	list := slices.Clone(regions)
	for _, o := range r.orig {
		if !slices.Contains(list, o) {
			list = append(list, o)
		}
	}
	slices.Sort(list)
	r.list = list
	for _, reg := range list {
		if r.on[reg] == nil {
			b := slices.Contains(r.orig, reg)
			r.on[reg] = &b
		}
	}
}

// selected is the ticked regions: the profile's existing ones in their order, then new ones sorted.
func (r *regionsWindow) selected() []string {
	var out []string
	for _, o := range r.orig {
		if *r.on[o] {
			out = append(out, o)
		}
	}
	for _, reg := range r.list {
		if *r.on[reg] && !slices.Contains(out, reg) {
			out = append(out, reg)
		}
	}
	return out
}

func (c *controller) regionsPage(cx ui.C, r *regionsWindow) {
	th := cx.Theme()
	ui.Column(cx).Fill().Pad(20).Gap(12).Children(func() {
		ui.Wrap(cx, L("regions.help")).FontSize(12).Muted()
		if r.loading {
			ui.Row(cx).Gap(8).Items(ui.Center).Children(func() {
				ui.Spinner(cx).Size(14, 14)
				ui.Text(cx, L("regions.loading")).FontSize(11).Muted()
			})
		} else if r.note != "" {
			ui.Wrap(cx, r.note).FontSize(11).Color(th.WarningColor())
		}
		ui.Scroll(cx).FillWidth().Grow(1).Children(func() {
			ui.Grid(cx, 240).FillWidth().Gap(6).Children(func() {
				for _, reg := range r.list {
					ui.Checkbox(cx.Key(reg), r.on[reg], regionLabel(reg)).FontSize(12)
				}
			})
		})
		sel := r.selected()
		if len(sel) == 0 {
			ui.Wrap(cx, L("regions.none_selected")).FontSize(11).Muted()
		}
		statusRow(cx, &r.formState, func() {
			if button(cx, L("button.cancel")).Secondary().Clicked() {
				c.later(func() { r.w.Close() })
			}
			changed := !slices.Equal(sel, r.orig)
			if button(cx, L("button.save")).Disabled(r.working || !changed).Clicked() {
				c.later(func() { c.saveRegions(r, sel) })
			}
		})
	})
}

// saveRegions writes the profile's regions; none removes the key, so a scan covers every enabled region (4.3).
func (c *controller) saveRegions(r *regionsWindow, sel []string) {
	var value any = sel
	if len(sel) == 0 {
		value = nil
	}
	r.working = true
	params := map[string]any{"revision": r.revision, "changes": []map[string]any{
		{"scope": "profile", "id": r.profile, "key": "regions", "value": value}}}
	callThen(c, "config.update", params, func(_ UpdateEffects, err error) {
		var re *rpcError
		switch {
		case errors.As(err, &re) && re.Code == errConflict:
			// Changed elsewhere since the Settings window read it: show the file's values again.
			r.fail(L("msg.config.changed_outside"))
			c.loadSettings(r.settings, "")
		case err != nil:
			r.fail(err.Error())
		default:
			r.working = false
			r.w.Close()
			c.loadSettings(r.settings, L("settings.saved"))
		}
	})
}
