package main

import "strings"

// page builds one language version of the mockup.
type page struct {
	lang  string
	s     map[string]string // this page's string table
	other map[string]string // the other language's table (every key must exist in both)
	sys   map[string]string
	p     prose
}

// ---------------------------------------------------------------------------- UI.display / stateText / stateIcon ports

// symbol is an SF Symbol name with its palette color (a k-* class).
type symbol struct{ name, color string }

func stateIcon(state string) symbol {
	switch state {
	case "connected":
		return symbol{"circle.fill", "green"}
	case "connecting", "retrying":
		return symbol{"arrow.triangle.2.circlepath", "blue"}
	case "idle", "server_idle":
		return symbol{"circle.dotted", "yellow"}
	case "error":
		return symbol{"exclamationmark.triangle.fill", "orange"}
	case "no_access":
		return symbol{"nosign", "gray"}
	}
	return symbol{"circle", "sec"}
}

var stateKeys = map[string]string{
	"connecting": "state.connecting", "retrying": "state.retrying", "idle": "state.idle",
	"server_idle": "state.server_idle", "error": "state.error", "no_access": "state.no_access",
}

func (p *page) stateText(t *tunnel) string {
	if t.state == "connected" {
		switch n := t.active; {
		case n == 1:
			return p.L("state.connections.one")
		case n > 0:
			return p.L("state.connections", "count", n)
		}
		return p.L("state.connected")
	}
	if k, ok := stateKeys[t.state]; ok {
		return p.L(k)
	}
	return ""
}

// display ports UI.display: icon, status text, status color and whether the row is dimmed.
// When the tunnel isn't running, instance problems take precedence over the tunnel state.
func (p *page) display(t *tunnel) (symbol, string, string, bool) {
	if i := t.instance; !t.running() && i != nil {
		switch {
		case i.gone:
			return symbol{"nosign", "ter"}, p.L("state.instance_gone"), "ter", true
		case i.state == "stopped":
			return symbol{"slash.circle", "gray"}, p.L("state.instance_stopped"), "sec", true
		case i.notRegistered:
			return symbol{"exclamationmark.triangle.fill", "orange"}, p.L("state.not_registered"), "red", false
		case i.ping != "" && i.ping != "Online":
			return symbol{"slash.circle", "gray"}, p.L("state.instance_offline"), "sec", true
		}
	}
	// Status text: UI.connectedText / UI.idleText, darker on light menus than the icon colors.
	color := "sec"
	switch t.state {
	case "connected":
		color = "ctext"
	case "error":
		color = "orange"
	case "idle", "server_idle":
		color = "itext"
	}
	return stateIcon(t.state), p.stateText(t), color, t.state == "no_access"
}

// ---------------------------------------------------------------------------- connection info (connectinfo.Build)

type infoItem struct {
	key, value string
	note       *msg
}

type connInfo struct {
	tunnel, profile, region, target, kind string
	items                                 []infoItem
	remark                                *msg
}

func (p *page) info(t *tunnel) connInfo {
	port := itoa(t.port)
	items := []infoItem{{"host", "127.0.0.1", nil}, {"port", port, nil}}
	var remark *msg
	switch t.kind {
	case "tcp":
		items = append(items, infoItem{"address", "127.0.0.1:" + port, nil}, infoItem{"remote_port", itoa(t.rport), nil})
	case "rdp":
		items = append(items, infoItem{"address", "127.0.0.1:" + port, nil})
		if !t.noProvision {
			items = append(items, infoItem{"rdp_user", t.user, newMsg("info.note.rdp_user")})
		} else {
			remark = newMsg("info.remark.own_accounts")
		}
	default:
		o := "-i ~/.ssh/ssm-tunnel/id_ed25519 -o HostKeyAlias=" + t.target + " -o HashKnownHosts=no"
		dest := t.user + "@127.0.0.1"
		items = append(items,
			infoItem{"user", t.user, nil},
			infoItem{"identity_file", "~/.ssh/ssm-tunnel/id_ed25519", newMsg("info.note.identity_file")},
			infoItem{"ssh_alias", t.name, newMsg("info.note.ssh_alias", "include", "Include ~/.ssh/ssm-tunnel/ssh_config")},
			infoItem{"host_key_alias", t.target, nil},
			infoItem{"ssh_command", "ssh -p " + port + " " + o + " " + dest, nil},
			infoItem{"scp_command", "scp -P " + port + " " + o + " <local-file> " + dest + ":<remote-path>", nil})
	}
	return connInfo{tunnel: t.name, profile: profileFor(t.id), region: regionFor(t.id),
		target: t.target, kind: t.kind, items: items, remark: remark}
}

// infoText ports AppController.infoText (Copy All).
func (p *page) infoText(info connInfo) string {
	s := info.tunnel + " (" + info.profile + " · " + info.region + " · " + info.target + ")\n"
	labels := make([]string, len(info.items))
	w := 0
	for i, it := range info.items {
		labels[i] = p.L("info." + it.key)
		w = max(w, displayWidth(labels[i]))
	}
	for i, it := range info.items {
		s += labels[i] + strings.Repeat(" ", w-displayWidth(labels[i])+2) + it.value + "\n"
	}
	if info.remark != nil {
		s += p.msgText(info.remark) + "\n"
	}
	return s
}

// ---------------------------------------------------------------------------- menu items

// col is one tab-separated column of a menu row: text, font name and color class.
type col struct{ text, font, color string }

// item is a menu row: kind "item", "sep" or "header".
type item struct {
	kind     string
	title    string
	icon     *symbol
	cols     []col
	tabs     []int
	indent   int
	submenu  bool
	disabled bool
	hl       bool   // highlighted (the open submenu's parent)
	state    string // "on", "mixed" or ""
	key      string // key equivalent, e.g. "⌘Q"
	tip      string
	sid      string // id used to attach a submenu in a cascade
}

var sep = item{kind: "sep"}

func mi(title string) item { return item{kind: "item", title: title} }

func iconItem(title string, s symbol) item {
	it := mi(title)
	it.icon = &s
	return it
}

func header(text string, indent int) item { return item{kind: "header", title: text, indent: indent} }

type acctRow struct {
	name string
	a    *account
}

func (p *page) accountTabs(rows []acctRow) []int {
	var names, ids []cell
	noIDs := true
	for _, r := range rows {
		id := ""
		if r.a != nil {
			id = r.a.accountID
		}
		noIDs = noIDs && id == ""
		ids = append(ids, cell{id, "mono"})
		names = append(names, cell{r.name, "bold"})
	}
	if noIDs {
		return tabs([][]cell{names}, 20, 60)
	}
	return tabs([][]cell{names, ids}, 20, 60)
}

func (p *page) expiresIn(left *int) string {
	switch {
	case left == nil:
		return ""
	case *left <= 0:
		return p.L("account.expired")
	case *left < 3600:
		return p.L("account.expires_minutes", "n", max(1, *left/60))
	}
	return p.L("account.expires_hours", "n", *left/3600)
}

// accountItem ports the account row of AppController.rebuild. a is nil for a profile that is
// used in config.yaml but missing from ~/.aws/config; busy is the in-progress text, if any.
func (p *page) accountItem(a *account, profile string, tb []int, busy string, hl bool, sid string) item {
	allowed := a != nil && a.allowed
	var mark symbol
	var right string
	switch {
	case busy != "":
		mark, right = symbol{"ellipsis.circle.fill", "blue"}, busy
	case a != nil && !a.allowed:
		mark = symbol{"xmark.circle", "ter"}
		if a.reason != nil {
			right = short(p.msgText(a.reason), 20)
		} else {
			right = short(p.L("account.unavailable"), 20)
		}
	case a == nil:
		mark, right = symbol{"xmark.circle", "ter"}, p.L("account.not_in_aws_config")
	case a.loggedIn:
		mark, right = symbol{"checkmark.circle.fill", "green"}, p.expiresIn(a.left)
		if right == "" {
			right = p.L("account.signed_in")
		}
	case a.expired:
		mark, right = symbol{"exclamationmark.circle.fill", "orange"}, p.L("account.expired")
	default:
		mark, right = symbol{"circle.dashed", "sec"}, p.L("account.signed_out")
	}
	cols := []col{{profile, "bold", pick(allowed, "label", "ter")}}
	if len(tb) > 1 {
		id := ""
		if a != nil {
			id = a.accountID
		}
		cols = append(cols, col{id, "mono", "sec"})
	}
	rightColor := pick(allowed, "sec", "ter")
	if busy != "" {
		rightColor = "blue"
	}
	cols = append(cols, col{right, "small", rightColor})
	tip := ""
	if a != nil && a.reason != nil && !allowed {
		tip = p.msgFull(a.reason)
	}
	return item{kind: "item", icon: &mark, cols: cols, tabs: tb, submenu: allowed, disabled: !allowed, hl: hl, tip: tip, sid: sid}
}

// tunnelItem ports the tunnel row: name, port (only when healthy) and status text.
func (p *page) tunnelItem(t *tunnel, tb []int, hl bool, sid string) item {
	ic, text, color, dim := p.display(t)
	status := text
	if t.rdpReady {
		if status != "" {
			status = " · " + status
		}
		status = p.L("tunnel.rdp_ready") + status
	}
	old := t.oldAgent()
	if old {
		if status != "" {
			status += " · "
		}
		status += "①"
	}
	healthy := (t.state == "connected" || t.state == "disconnected") && !dim && text == p.stateText(t)
	port := ""
	if healthy {
		port = ":" + itoa(t.port)
	}
	cols := []col{{t.name, "bold", pick(dim, "ter", "label")}, {port, "mono", "label"}, {status, "small", color}}
	tip := t.target + " · " + p.regionLabel(regionFor(t.id))
	tip += "\n" + p.L("tunnel.tip_mapping", "local", "127.0.0.1:"+itoa(t.port), "remote", t.remote())
	tip += "\n" + p.L(pick(t.running(), "tunnel.tip_option_disconnect", "tunnel.tip_option_connect"))
	if old {
		tip += "\n① " + p.L("tunnel.old_agent")
	}
	if t.lastError != nil {
		tip += "\n" + p.msgFull(t.lastError)
	}
	return item{kind: "item", icon: &ic, cols: cols, tabs: tb, indent: 1, submenu: true, hl: hl, tip: tip, sid: sid}
}

// altItem is the ⌥ alternate of a tunnel row; a tunnel whose instance is gone has none.
func (p *page) altItem(t *tunnel) (item, bool) {
	running := t.running()
	if !running && t.gone() {
		return item{}, false
	}
	if running {
		it := iconItem(p.L("tunnel.disconnect_named", "name", t.name), symbol{"stop.circle", "red"})
		it.indent = 1
		return it, true
	}
	it := iconItem(p.L("tunnel.connect_named", "name", t.name), symbol{"play.circle", "green"})
	it.indent = 1
	return it, true
}

// menuOpts are the inputs of mainMenu; defaultMenu() is the sample snapshot.
type menuOpts struct {
	accounts []*account
	groups   []group
	busy     map[string]string // profile -> in-progress text
	problems bool
	hl       string // sid of the highlighted row
	alt      bool   // ⌥ held
}

func defaultMenu() menuOpts { return menuOpts{accounts: accounts, groups: groups, problems: true} }

// mainMenu ports AppController.rebuild for a loaded snapshot.
func (p *page) mainMenu(o menuOpts) []item {
	var out []item
	var probs []string
	if o.problems {
		probs = p.problemsRows()
	}
	if len(probs) > 0 {
		var label string
		if len(probs) == 1 {
			label = p.L("menu.problems.one")
		} else {
			label = p.L("menu.problems", "count", len(probs))
		}
		out = append(out, item{kind: "item", cols: []col{{"⚠ " + label, "menu", "orange"}},
			submenu: true, sid: "problems", hl: o.hl == "problems"}, sep)
	}
	var used []*account
	for _, a := range o.accounts {
		if a.inConfig {
			used = append(used, a)
		}
	}
	main := used
	if len(main) == 0 {
		main = o.accounts
	}
	var profiles []string
	for _, a := range main {
		profiles = append(profiles, a.profile)
	}
	for _, g := range o.groups {
		if !contains(profiles, g.profile) {
			profiles = append(profiles, g.profile)
		}
	}
	find := func(name string) *account {
		for _, a := range o.accounts {
			if a.profile == name {
				return a
			}
		}
		return nil
	}
	var rows []acctRow
	for _, n := range profiles {
		rows = append(rows, acctRow{n, find(n)})
	}
	atabs := p.accountTabs(rows)
	for n, name := range profiles {
		if n > 0 {
			out = append(out, sep)
		}
		a := find(name)
		out = append(out, p.accountItem(a, name, atabs, o.busy[name], o.hl == "acct:"+name, "acct:"+name))
		var gs []group
		regions := map[string]bool{}
		var names []cell
		for _, g := range o.groups {
			if g.profile == name {
				gs = append(gs, g)
				regions[g.region] = true
				for _, id := range g.ids {
					names = append(names, cell{byID[id].name, "bold"})
				}
			}
		}
		multi := len(regions) > 1
		ttabs := tabs([][]cell{names, {{":00000", "mono"}}}, 16, 80)
		for _, g := range gs {
			if multi {
				out = append(out, header(p.regionLabel(g.region), 1))
			}
			for _, id := range g.ids {
				t := byID[id]
				if o.alt {
					if a2, ok := p.altItem(t); ok {
						out = append(out, a2)
						continue
					}
				}
				out = append(out, p.tunnelItem(t, ttabs, o.hl == "tun:"+t.name, "tun:"+t.name))
			}
		}
		if len(gs) == 0 && a != nil && a.allowed {
			it := mi(p.L("menu.no_tunnels"))
			it.indent = 1
			out = append(out, it)
		}
	}
	out = append(out, sep)
	anyRunning := false
	for _, g := range o.groups {
		for _, id := range g.ids {
			anyRunning = anyRunning || byID[id].running()
		}
	}
	if anyRunning {
		out = append(out, iconItem(p.L("menu.disconnect_all"), symbol{"bolt.horizontal.circle", "tmpl"}))
	}
	anyOther := false
	for _, a := range o.accounts {
		anyOther = anyOther || !a.inConfig
	}
	withSub := func(it item, sid string) item {
		it.submenu, it.sid, it.hl = true, sid, o.hl == sid
		return it
	}
	if len(used) > 0 && anyOther {
		out = append(out, withSub(iconItem(p.L("menu.other_profiles"), symbol{"person.2", "tmpl"}), "other"))
	}
	out = append(out, withSub(iconItem("SSH", symbol{"terminal", "tmpl"}), "ssh"))
	out = append(out, withSub(iconItem(p.L("menu.settings"), symbol{"gearshape", "tmpl"}), "settings"))
	out = append(out, sep)
	out = append(out, iconItem(p.L("menu.about"), symbol{"info.circle", "tmpl"}))
	quit := iconItem(p.L("menu.quit"), symbol{"power", "tmpl"})
	quit.key = "⌘Q"
	return append(out, quit)
}

func (p *page) problemsRows() []string {
	var rows []string
	for _, w := range warnings {
		rows = append(rows, p.msgFull(w))
	}
	return append(rows, p.L("menu.config_error", "error", p.msgFull(configError)))
}

func (p *page) problemsMenu() []item {
	var out []item
	for _, r := range p.problemsRows() {
		it := mi(short(r, 60))
		it.tip = r
		out = append(out, it)
	}
	return out
}

func (p *page) accountMenu(a *account, busy bool) []item {
	signIn := mi(p.L(pick(a.loggedIn, "account.sign_in_again", "account.sign_in")))
	signIn.disabled = busy
	refresh := mi(p.L("account.refresh_instances"))
	refresh.disabled = busy
	out := []item{signIn, refresh}
	if a.loggedIn {
		out = append(out, sep, mi(p.L("account.sign_out")))
	}
	return out
}

func (p *page) tunnelMenu(t *tunnel, hlInfo bool) []item {
	var out []item
	switch {
	case t.running():
		out = []item{mi(p.L("tunnel.disconnect"))}
	case !t.gone():
		out = []item{mi(p.L("tunnel.connect"))}
	default:
		it := mi(p.L("state.instance_gone"))
		it.disabled, it.tip = true, p.L("tunnel.gone_tip")
		out = []item{it, mi(p.L("tunnel.remove_from_config"))}
	}
	info := mi(p.L("tunnel.connection_info"))
	info.submenu, info.hl, info.sid = true, hlInfo, "info"
	out = append(out, info, mi(p.L("tunnel.details")), mi(p.L("tunnel.edit")))
	if !t.gone() {
		add := mi(p.L("tunnel.add_mapping"))
		add.tip = p.L("tunnel.add_mapping.tip")
		out = append(out, add)
	}
	if t.kind == "rdp" && (t.rdpReady || !t.noProvision) {
		out = append(out, sep)
		if t.rdpReady {
			out = append(out, mi(p.L("tunnel.copy_rdp_password")))
		}
		if !t.noProvision { // only where the app manages accounts (rdpProvision)
			out = append(out, mi(p.L("tunnel.delete_rdp_accounts")))
		}
	}
	if t.instance != nil && t.instance.state == "running" { // as in the app: only while EC2 says running
		out = append(out, sep, mi(p.L("tunnel.stop_instance")))
	}
	return out
}

func (p *page) infoMenu(info connInfo) []item {
	commands := map[string]string{"ssh_command": p.L("info.copy_ssh_command"), "scp_command": p.L("info.copy_scp_command")}
	var rows []infoItem
	var labels []cell
	for _, it := range info.items {
		if _, ok := commands[it.key]; !ok {
			rows = append(rows, it)
			labels = append(labels, cell{p.L("info." + it.key), "menu"})
		}
	}
	tb := tabs([][]cell{labels}, 16, 40)
	var out []item
	for _, r := range rows {
		tip := ""
		if r.note != nil {
			tip = p.msgFull(r.note) + "\n"
		}
		tip += p.L("info.click_to_copy")
		out = append(out, item{kind: "item", icon: &symbol{"doc.on.doc", "tmpl"},
			cols: []col{{p.L("info." + r.key), "menu", "sec"}, {r.value, "mono", "label"}}, tabs: tb, tip: tip})
	}
	if info.remark != nil {
		out = append(out, header(short(p.msgText(info.remark), 40), 0))
	}
	out = append(out, sep)
	for _, it := range info.items {
		if c, ok := commands[it.key]; ok {
			row := iconItem(c, symbol{"terminal", "tmpl"})
			row.tip = it.value
			out = append(out, row)
		}
	}
	return append(out, iconItem(p.L("info.copy_all"), symbol{"doc.on.clipboard", "tmpl"}))
}

func (p *page) sshMenu(haveKey bool) []item {
	out := []item{header(p.L("ssh.key"), 0)}
	if haveKey {
		fp := keyFP
		if r := []rune(keyFP); len(r) > 30 {
			fp = string(r[:30]) + "…"
		}
		key := mi(fp)
		key.disabled, key.tip = true, keyFP
		out = append(out, key, mi(p.L("ssh.copy_public_key")), mi(p.L("ssh.rotate")))
	} else {
		none := mi(p.L("ssh.not_generated"))
		none.disabled, none.tip = true, p.L("ssh.not_generated.tip")
		out = append(out, none, mi(p.L("ssh.generate")))
	}
	return append(out, mi(p.L("ssh.open_key_folder")), sep, header("ssh_config", 0),
		mi(p.L("ssh.copy_include")), mi(p.L("ssh.open_ssh_config")), sep,
		header("known_hosts", 0), mi(p.L("ssh.clean_stale")), mi(p.L("ssh.clear_all")))
}

func (p *page) settingsMenu(hlLang bool) []item {
	auto := mi(p.L("settings.auto_login"))
	auto.state = "on"
	lang := mi(p.L("settings.language"))
	lang.submenu, lang.hl, lang.sid = true, hlLang, "lang"
	open := mi(p.L("settings.open"))
	open.key = "⌘,"
	edit := mi(p.L("settings.edit_config"))
	edit.key = "⌘E"
	reload := mi(p.L("settings.reload_config"))
	reload.key = "⌘R"
	return []item{auto, mi(p.L("settings.launch_at_login")), lang, sep, open, edit, reload}
}

func (p *page) languageMenu() []item {
	names := map[string]string{"en": "English", "zh-Hans": "简体中文"}
	system := mi(p.L("settings.language.system", "language", names[p.sys["sys_lang"]]))
	system.state = "on"
	return []item{system, sep, mi("English"), mi("简体中文")}
}

func (p *page) otherMenu() []item {
	var rows []acctRow
	for _, a := range accounts {
		if !a.inConfig {
			rows = append(rows, acctRow{a.profile, a})
		}
	}
	tb := p.accountTabs(rows)
	var out []item
	for _, r := range rows {
		out = append(out, p.accountItem(r.a, r.name, tb, "", false, ""))
	}
	return out
}
