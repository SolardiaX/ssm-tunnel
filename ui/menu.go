package main

import (
	"encoding/json"
	"os"
	"strings"
)

// The tray menu (design doc 4.4). It is described here once,
// independent of the platform, and shown by the platform's own menu (tray_darwin.m on macOS, Viva's status item
// menu elsewhere). Windows such as dialogs and settings are Viva windows.

// menuItem is one menu entry. The JSON names are short: the menu goes to the native side as JSON at every change.
type menuItem struct {
	Title     string     `json:"t,omitempty"`
	Color     string     `json:"c,omitempty"`    // title color (semantic name)
	Cols      []menuCol  `json:"cols,omitempty"` // a row of columns aligned by tab stops, instead of Title
	Group     string     `json:"g,omitempty"`    // rows of one group in one menu share their tab stops
	Gap       float64    `json:"gap,omitempty"`  // the group's gap between columns (16) and minimum column width (60)
	Min       float64    `json:"min,omitempty"`
	Icon      string     `json:"img,omitempty"` // SF Symbol name
	IconColor string     `json:"ic,omitempty"`  // colored symbol; template (follows the menu) without
	Header    bool       `json:"hdr,omitempty"` // a small section title
	Separator bool       `json:"sep,omitempty"`
	Disabled  bool       `json:"off,omitempty"`
	Checked   bool       `json:"on,omitempty"`
	Mixed     bool       `json:"mix,omitempty"` // a dash instead of a check mark
	Alternate bool       `json:"alt,omitempty"` // replaces the item before it while ⌥ is held
	Indent    int        `json:"ind,omitempty"`
	Tip       string     `json:"tip,omitempty"`
	Key       string     `json:"key,omitempty"` // ⌘ key equivalent
	ID        int64      `json:"id,omitempty"`  // set for items with an action
	Sub       []menuItem `json:"sub,omitempty"` // a submenu; non-nil even when empty
	action    func()
}

type menuCol struct {
	Text   string `json:"s"`
	Font   string `json:"f,omitempty"` // "bold", "mono", "small"; the menu font without
	Color  string `json:"c,omitempty"`
	Sample string `json:"m,omitempty"` // measured instead of Text for the tab stops (":00000" for ports)
}

func sep() menuItem            { return menuItem{Separator: true} }
func header(s string) menuItem { return menuItem{Title: s, Header: true} }
func item(title string, act func()) menuItem {
	return menuItem{Title: title, action: act, Disabled: act == nil}
}
func note(title, tip string) menuItem { return menuItem{Title: title, Tip: tip, Disabled: true} }
func submenu(title string, sub []menuItem) menuItem {
	if sub == nil {
		sub = []menuItem{}
	}
	return menuItem{Title: title, Sub: sub}
}

func (m menuItem) icon(name string) menuItem { m.Icon = name; return m }
func (m menuItem) tip(s string) menuItem     { m.Tip = s; return m }

// MARK: building and showing

// updateMenu rebuilds the menu and hands it to the tray. An open menu takes the change in place when its shape is
// the same; otherwise the change waits until the menu closes (removing items would close it).
func (c *controller) updateMenu() {
	if c.tray == nil {
		return
	}
	items := c.buildMenu()
	actions := map[int64]func(){}
	var assign func([]menuItem)
	assign = func(items []menuItem) {
		for i := range items {
			if items[i].action != nil && !items[i].Disabled {
				c.nextID++
				items[i].ID = c.nextID
				actions[c.nextID] = items[i].action
			}
			assign(items[i].Sub)
		}
	}
	assign(items)
	data, err := json.Marshal(items)
	if err != nil {
		return
	}
	if os.Getenv("SSMT_UI_DUMP_MENU") != "" {
		os.Stdout.Write(append(data, '\n'))
	}
	c.menuItems = items
	if !c.tray.setMenu(data) {
		if os.Getenv("SSMT_UI_TRACE") != "" {
			println("TRACE menu change deferred")
		}
		c.menuStale = true
		return
	}
	c.menuStale = false
	if c.menuOpen && os.Getenv("SSMT_UI_TRACE") != "" {
		println("TRACE open menu updated in place")
	}
	// A click can arrive for the menu shown before this one (it is answered after the menu closes): keep the
	// previous actions as well.
	c.oldActions, c.actions = c.actions, actions
}

func (c *controller) choose(id int64) {
	act := c.actions[id]
	if act == nil {
		act = c.oldActions[id]
	}
	if act != nil {
		act()
		c.changed()
	}
}

func (c *controller) menuOpened() {
	if os.Getenv("SSMT_UI_TRACE") != "" {
		println("TRACE menu opened")
	}
	c.menuOpen = true
	c.notifier.check() // for the note under "Show Operation Hints"
}

// menuClosed applies what waited for the menu to close, and refreshes so the next open is current (time left etc.).
func (c *controller) menuClosed() {
	if os.Getenv("SSMT_UI_TRACE") != "" {
		println("TRACE menu closed, stale:", c.menuStale)
	}
	c.menuOpen = false
	c.hc.menuClosed()
	if c.menuStale {
		c.updateMenu()
	}
	c.refresh()
}

// buildMenu is the whole menu for the current state.
func (c *controller) buildMenu() []menuItem {
	quit := item(L("menu.quit"), c.quit).icon("power")
	quit.Key = "q"
	switch {
	case c.coreDown != "":
		return []menuItem{
			note("⚠ "+short(c.coreDown, 60), c.coreDown),
			item(L("menu.restart_core"), c.startCore),
			item(L("menu.open_logs"), openLogs),
			sep(), quit,
		}
	case c.snap == nil && c.stateErr != "":
		return []menuItem{note("⚠ "+L("menu.state_failed"), c.stateErr), item(L("menu.open_logs"), openLogs), quit}
	case c.snap == nil:
		return []menuItem{note(L("menu.starting"), ""), quit}
	}
	snap := c.snap
	var out []menuItem
	// Self-check warnings and config errors fold into one row at the top (4.9).
	if p, ok := c.problemsItem(); ok {
		out = append(out, p, sep())
	}
	out = append(out, c.accountSections()...)
	out = append(out, sep())
	running := false
	for _, t := range snap.Tunnels {
		running = running || t.Running()
	}
	// Hide "Disconnect All" when nothing runs rather than leaving a disabled item around.
	if running {
		out = append(out, item(L("menu.disconnect_all"), func() { c.do("tunnel.disconnectAll", nil, nil) }).icon("bolt.horizontal.circle"))
	}
	if more, ok := c.otherProfilesItem(); ok {
		out = append(out, more)
	}
	out = append(out, submenu("SSH", c.sshItems()).icon("terminal"), submenu(L("menu.settings"), c.settingsItems()).icon("gearshape"),
		sep(),
		item(L("menu.about"), c.about).icon("info.circle"),
		quit)
	return out
}

func (c *controller) problemsItem() (menuItem, bool) {
	var rows []menuItem
	for _, w := range c.check.Warnings {
		w := w
		rows = append(rows, item(short(w.Full(), 60), func() { c.inform(L("alert.self_check"), w.Full()) }).tip(w.Full()))
	}
	if e := c.snap.Config.Error; e != nil {
		text := L("menu.config_error", "error", e.Full())
		rows = append(rows, item(short(text, 60), c.editConfig).tip(text))
	}
	if len(rows) == 0 {
		return menuItem{}, false
	}
	title := L("menu.problems", "count", len(rows))
	if len(rows) == 1 {
		title = L("menu.problems.one", "count", 1)
	}
	m := submenu("⚠ "+title, rows)
	m.Color = "orange"
	return m, true
}

func (c *controller) account(name string) *Account {
	for i := range c.snap.Accounts {
		if c.snap.Accounts[i].Profile == name {
			return &c.snap.Accounts[i]
		}
	}
	return nil
}

// accountSections: per account, the account row (sign-in state, account ID, time left) with its tunnels right
// below. Only profiles used in config.yaml are shown; the rest go under "Other Profiles". With none (a new user) all
// are shown (4.4).
func (c *controller) accountSections() []menuItem {
	snap := c.snap
	var used []Account
	for _, a := range snap.Accounts {
		if a.InConfig {
			used = append(used, a)
		}
	}
	main := used
	if len(used) == 0 {
		main = snap.Accounts
	}
	byID := map[string]TunnelStatus{}
	for _, t := range snap.Tunnels {
		byID[t.ID] = t
	}
	var profiles []string
	for _, a := range main {
		profiles = append(profiles, a.Profile)
	}
	// Profiles used in the config but missing from ~/.aws/config: still list the tunnels; the account row says why.
	for _, g := range snap.Groups {
		if !contains(profiles, g.Profile) {
			profiles = append(profiles, g.Profile)
		}
	}
	withIDs := false
	for _, p := range profiles {
		if a := c.account(p); a != nil && a.AccountID != "" {
			withIDs = true
		}
	}
	var out []menuItem
	for n, name := range profiles {
		if n > 0 {
			out = append(out, sep())
		}
		out = append(out, c.accountItem(c.account(name), name, "accounts", withIDs))
		var groups []Group
		regions := map[string]bool{}
		for _, g := range snap.Groups {
			if g.Profile == name {
				groups = append(groups, g)
				regions[g.Region] = true
			}
		}
		// Tab stops per account: its tunnels' names and a port column (UI.tabs with min 80).
		group := "tunnels-" + name
		for _, g := range groups {
			// An account whose tunnels span regions gets a subheader per region ("Tokyo · ap-northeast-1").
			if len(regions) > 1 {
				h := header(regionLabel(g.Region))
				h.Indent = 1
				out = append(out, h)
			}
			for _, id := range g.Tunnels {
				if t, ok := byID[id]; ok {
					out = append(out, c.tunnelItems(t, g.Region, group)...)
				}
			}
		}
		if a := c.account(name); len(groups) == 0 && a != nil && a.Allowed {
			profile := name
			h := item(L("menu.no_tunnels"), func() { c.scan(profile, false) })
			h.Indent = 1
			out = append(out, h)
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// otherProfilesItem: profiles in ~/.aws/config that config.yaml doesn't use.
func (c *controller) otherProfilesItem() (menuItem, bool) {
	var used, more []Account
	for _, a := range c.snap.Accounts {
		if a.InConfig {
			used = append(used, a)
		} else {
			more = append(more, a)
		}
	}
	if len(used) == 0 || len(more) == 0 {
		return menuItem{}, false
	}
	withIDs := false
	for _, a := range more {
		withIDs = withIDs || a.AccountID != ""
	}
	var rows []menuItem
	for _, a := range more {
		a := a
		rows = append(rows, c.accountItem(&a, a.Profile, "accounts", withIDs))
	}
	return submenu(L("menu.other_profiles"), rows).icon("person.2"), true
}

// accountItem: the sign-in state, account ID and time left; its submenu signs in, refreshes instances, signs out
// (4.2). The account ID column is left out when no account has one (none signed in yet).
func (c *controller) accountItem(a *Account, profile, group string, withIDs bool) menuItem {
	allowed := a != nil && a.Allowed
	var icon, iconColor, right string
	switch {
	case c.busy[profile] != "":
		icon, iconColor, right = "ellipsis.circle.fill", "blue", c.busy[profile]
	case a != nil && !a.Allowed:
		// Unusable profiles are grayed out with the reason, not hidden (4.2).
		icon, iconColor, right = "xmark.circle", "tertiary", L("account.unavailable")
		if a.Reason != nil {
			right = short(a.Reason.Text(), 20)
		}
	case a == nil:
		icon, iconColor, right = "xmark.circle", "tertiary", L("account.not_in_aws_config")
	case a.LoggedIn:
		icon, iconColor = "checkmark.circle.fill", "green"
		if right = expiresIn(a.ExpiresAt); right == "" {
			right = L("account.signed_in")
		}
	case a.Expired:
		icon, iconColor, right = "exclamationmark.circle.fill", "orange", L("account.expired")
	default:
		// Not signed in is normal (an account not needed yet): no red, which is for real problems.
		icon, iconColor, right = "circle.dashed", "secondary", L("account.signed_out")
	}
	nameColor, rightColor := "label", "secondary"
	if !allowed {
		nameColor, rightColor = "tertiary", "tertiary"
	}
	if c.busy[profile] != "" {
		rightColor = "blue"
	}
	cols := []menuCol{{Text: profile, Font: "bold", Color: nameColor}}
	if withIDs {
		id := ""
		if a != nil {
			id = a.AccountID
		}
		cols = append(cols, menuCol{Text: id, Font: "mono", Color: "secondary"})
	}
	cols = append(cols, menuCol{Text: right, Font: "small", Color: rightColor})
	m := menuItem{Cols: cols, Group: group, Gap: 20, Icon: icon, IconColor: iconColor, Disabled: true}
	if a != nil && a.Reason != nil && !allowed {
		m.Tip = a.Reason.Full()
	}
	if allowed {
		// Every usable profile can refresh instances, signed in or not: invalid credentials prompt a sign-in (4.3).
		idle := c.busy[profile] == ""
		loggedIn := a.LoggedIn
		label := L("account.sign_in")
		if loggedIn {
			label = L("account.sign_in_again")
		}
		sub := []menuItem{item(label, nil), item(L("account.refresh_instances"), nil)}
		if idle {
			sub[0] = item(label, func() { c.login(profile, loggedIn, false) })
			sub[1] = item(L("account.refresh_instances"), func() { c.scan(profile, false) })
		}
		if loggedIn {
			sub = append(sub, sep(), item(L("account.sign_out"), func() { c.do("profile.logout", map[string]any{"profile": profile}, nil) }))
		}
		m.Sub, m.Disabled = sub, false
	}
	return m
}

// tunnelItems is the tunnel row, plus the "Connect / Disconnect name" item that replaces it while ⌥ is held.
func (c *controller) tunnelItems(t TunnelStatus, region, group string) []menuItem {
	s := display(t)
	status := s.text
	if t.RDPReady {
		status = strings.TrimSuffix(L("tunnel.rdp_ready")+" · "+status, " · ")
	}
	if t.Instance != nil && t.Instance.OldAgent {
		status = strings.TrimPrefix(status+" · ①", " · ")
	}
	healthy := (t.State == "connected" || t.State == "disconnected") && !s.dim && s.text == stateText(t)
	nameColor, port := "label", ""
	if s.dim {
		nameColor = "tertiary"
	}
	if healthy {
		port = ":" + itoa(t.LocalPort)
	}
	tip := strings.Trim(c.infos[t.ID].Target+" · "+regionLabel(region), " ·")
	// Which local port maps to which port on the instance: several tunnels can share one instance (22, 8080, ...).
	if t.RemotePort > 0 {
		tip += "\n" + L("tunnel.tip_mapping", "local", "127.0.0.1:"+itoa(t.LocalPort), "remote", itoa(t.RemotePort))
	}
	if t.Running() {
		tip += "\n" + L("tunnel.tip_option_disconnect")
	} else {
		tip += "\n" + L("tunnel.tip_option_connect")
	}
	if t.Instance != nil && t.Instance.OldAgent {
		tip += "\n① " + L("tunnel.old_agent")
	}
	if t.LastError != nil {
		tip += "\n" + t.LastError.Full()
	}
	row := menuItem{
		Cols: []menuCol{
			{Text: t.Name, Font: "bold", Color: nameColor},
			{Text: port, Font: "mono", Color: "label", Sample: ":00000"},
			{Text: status, Font: "small", Color: s.textColor},
		},
		Group: group, Gap: 16, Min: 80, Icon: s.icon, IconColor: s.iconColor, Indent: 1, Tip: tip, Sub: c.tunnelSub(t),
	}
	out := []menuItem{row}
	if t.Running() || t.Instance == nil || !t.Instance.Gone {
		alt := menuItem{Title: L("tunnel.connect_named", "name", t.Name), Icon: "play.circle", IconColor: "green", Indent: 1, Alternate: true,
			action: func() { c.connectAsking(t) }}
		if t.Running() {
			alt.Title, alt.Icon, alt.IconColor, alt.action = L("tunnel.disconnect_named", "name", t.Name), "stop.circle", "red", func() { c.disconnect(t) }
		}
		out = append(out, alt)
	}
	return out
}

// tunnelSub is the tunnel's submenu (4.10): connect or disconnect, connection info, RDP, stop the instance.
func (c *controller) tunnelSub(t TunnelStatus) []menuItem {
	info, hasInfo := c.infos[t.ID]
	var out []menuItem
	switch {
	case t.Running():
		out = append(out, item(L("tunnel.disconnect"), func() { c.disconnect(t) }))
	case t.Instance == nil || !t.Instance.Gone:
		out = append(out, item(L("tunnel.connect"), func() { c.connectAsking(t) }))
	default:
		// The instance is gone: keep it in the config and let the user decide whether to remove it (4.3).
		out = append(out, note(L("state.instance_gone"), L("tunnel.gone_tip")), item(L("tunnel.remove_from_config"), func() { c.removeTunnel(t) }))
	}
	if hasInfo {
		out = append(out, submenu(L("tunnel.connection_info"), c.infoItems(info)))
	} else {
		out = append(out, submenu(L("tunnel.connection_info"), []menuItem{note(L("menu.loading"), "")}))
	}
	out = append(out, item(L("tunnel.details"), func() { c.details(t) }))
	out = append(out, item(L("tunnel.edit"), func() { c.editTunnel(t) }))
	if t.Instance == nil || !t.Instance.Gone {
		out = append(out, item(L("tunnel.add_mapping"), func() { c.addPortMapping(t) }).tip(L("tunnel.add_mapping.tip")))
	}
	if info.Kind == "rdp" && (t.RDPReady || info.RDPProvision) {
		out = append(out, sep())
		if t.RDPReady {
			out = append(out, item(L("tunnel.copy_rdp_password"), func() { c.copySecret(t) }))
		}
		// Only where the app manages accounts (rdp.provision_account); `ssmt rdp forget` still cleans up after it was
		// turned off.
		if info.RDPProvision {
			out = append(out, item(L("tunnel.delete_rdp_accounts"), func() { c.rdpForget(t) }))
		}
	}
	if t.Instance != nil && t.Instance.State == "running" {
		out = append(out, sep(), item(L("tunnel.stop_instance"), func() { c.stopInstance(t) }))
	}
	return out
}

// infoItems is Connection Info (4.10.1): click a row to copy its value. Commands are long, so they appear as "Copy SSH
// Command" with the command in the tooltip, keeping the menu narrow.
func (c *controller) infoItems(info ConnectInfo) []menuItem {
	commands := map[string]string{"ssh_command": L("info.copy_ssh_command"), "scp_command": L("info.copy_scp_command")}
	var out []menuItem
	for _, it := range info.Items {
		if commands[it.Key] != "" {
			continue
		}
		v := it.Value
		tip := L("info.click_to_copy")
		if it.Note != nil {
			tip = it.Note.Full() + "\n" + tip
		}
		out = append(out, menuItem{
			Cols:  []menuCol{{Text: L("info." + it.Key), Color: "secondary"}, {Text: v, Font: "mono", Color: "label"}},
			Group: "info", Gap: 16, Min: 40, Icon: "doc.on.doc", Tip: tip, action: func() { c.copy(v) },
		})
	}
	if info.Remark != nil {
		out = append(out, header(short(info.Remark.Text(), 40)).tip(info.Remark.Full()))
	}
	out = append(out, sep())
	for _, it := range info.Items {
		if title := commands[it.Key]; title != "" {
			v := it.Value
			out = append(out, item(title, func() { c.copy(v) }).icon("terminal").tip(v))
		}
	}
	return append(out, item(L("info.copy_all"), func() { c.copy(infoText(info)) }).icon("doc.on.clipboard"))
}

// sshItems: the app-managed key, the ssh_config snippet, known_hosts cleanup (4.6, 4.10.2).
func (c *controller) sshItems() []menuItem {
	home, _ := os.UserHomeDir()
	out := []menuItem{header(L("ssh.key"))}
	if k := c.snap.SSHKey; k != nil {
		fp := k.Fingerprint
		if len(fp) > 30 {
			fp = fp[:30] + "…"
		}
		out = append(out, note(fp, k.Fingerprint),
			item(L("ssh.copy_public_key"), func() { c.copy(k.PublicKey) }),
			item(L("ssh.rotate"), c.rotateKey))
	} else {
		out = append(out, note(L("ssh.not_generated"), L("ssh.not_generated.tip")),
			item(L("ssh.generate"), func() { c.do("sshkey.generate", nil, nil) }))
	}
	return append(out,
		item(L("ssh.open_key_folder"), func() { openPath(home + "/.ssh/ssm-tunnel") }),
		sep(),
		header("ssh_config"),
		// The app never edits ~/.ssh/config; it offers the Include line for the user to add (4.10.2).
		item(L("ssh.copy_include"), func() {
			c.copy("Include ~/.ssh/ssm-tunnel/ssh_config")
			c.inform(L("alert.copied"), L("ssh.copy_include.body"))
		}),
		item(L("ssh.open_ssh_config"), func() { openInEditor(home + "/.ssh/ssm-tunnel/ssh_config") }),
		sep(),
		header("known_hosts"),
		item(L("ssh.clean_stale"), func() { c.hostKeys("stale") }),
		item(L("ssh.clear_all"), func() { c.hostKeys("all") }),
	)
}

func (c *controller) settingsItems() []menuItem {
	auto := c.snap.AutoLogin
	autoItem := item(L("settings.auto_login"), func() {
		c.do("settings.set", map[string]any{"key": "autoLogin", "value": map[bool]string{true: "false", false: "true"}[auto]}, nil)
	})
	autoItem.Checked = auto
	langs := []menuItem{item(L("settings.language.system", "language", languageName(systemLanguage())), func() { c.setLang("system") })}
	langs[0].Checked = c.lang == "system"
	langs = append(langs, sep())
	for _, l := range supportedLanguages {
		l := l
		it := item(languageName(l), func() { c.setLang(l) })
		it.Checked = c.lang == l
		langs = append(langs, it)
	}
	open := item(L("settings.open"), c.openSettings)
	open.Key = ","
	edit := item(L("settings.edit_config"), c.editConfig)
	edit.Key = "e"
	reload := item(L("settings.reload_config"), func() { c.do("config.reload", nil, nil) })
	reload.Key = "r"
	hints := item(L("settings.hints"), func() {
		c.prefs.HintsOff = !c.prefs.HintsOff
		savePrefs(c.prefs)
	}).tip(L("settings.hints.tip"))
	hints.Checked = c.prefs.hintsOn()
	out := []menuItem{autoItem}
	if li, ok := c.loginItem(); ok {
		out = append(out, li)
	}
	out = append(out, submenu(L("settings.language"), langs), hints)
	if !c.notifyOK {
		// Without system notifications background events show as hints too, whatever the setting says (4.4).
		n := note(L("settings.hints.fallback"), "")
		n.Indent = 1
		out = append(out, n)
	}
	return append(out, sep(), open, edit, reload)
}

// loginItem is "Launch at Login" (4.9, optional; macOS only for now). Mixed while it waits for the user's approval.
func (c *controller) loginItem() (menuItem, bool) {
	st := launchAtLogin()
	if st == loginUnavailable {
		return menuItem{}, false
	}
	m := item(L("settings.launch_at_login"), func() {
		if err := setLaunchAtLogin(st == loginOff); err != nil {
			c.inform(L("settings.launch_at_login_failed"), err.Error())
		}
		if launchAtLogin() == loginNeedsApproval {
			c.inform(L("settings.needs_approval"), L("settings.needs_approval.body"))
			openLoginItemsSettings()
		}
	})
	m.Checked = st == loginOn
	m.Mixed = st == loginNeedsApproval
	return m, true
}
