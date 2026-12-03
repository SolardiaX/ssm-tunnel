package main

import (
	"strconv"
	"strings"
)

// ---------------------------------------------------------------------------- helpers

// escaper matches Python's html.escape(s, quote=True) exactly (Go's html.EscapeString writes
// &#39; and &#34; instead).
var escaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#x27;")

func esc(s string) string { return escaper.Replace(s) }

func itoa(n int) string { return strconv.Itoa(n) }

func pick(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------- menu rendering

// panelFlags say whether a menu reserves the state (checkmark) and image columns.
type panelFlags struct{ state, image bool }

func (p *page) renderRow(it item, flags panelFlags) string {
	switch it.kind {
	case "sep":
		return `<div class="ms"></div>`
	case "header":
		return `<div class="mh" style="padding-left:` + itoa(it.indent*14) + `px">` + p.lead(flags, "", nil) +
			`<span>` + esc(it.title) + `</span></div>`
	}
	cls := []string{"mi"}
	if it.hl {
		cls = append(cls, "hl")
	}
	if it.disabled && len(it.cols) == 0 {
		cls = append(cls, "dis")
	}
	tip := ""
	if it.tip != "" {
		tip = ` title="` + esc(it.tip) + `"`
	}
	var body strings.Builder
	if len(it.cols) > 0 {
		start := 0
		for n, c := range it.cols {
			last := n == len(it.cols)-1
			w := ""
			if !last {
				w = ` style="width:` + itoa(it.tabs[n]-start) + `px"`
			}
			body.WriteString(`<span class="c f-` + c.font + ` k-` + c.color + `"` + w + `>` + esc(c.text) + `</span>`)
			if !last {
				start = it.tabs[n]
			}
		}
	} else {
		body.WriteString(`<span class="c f-menu">` + esc(it.title) + `</span>`)
	}
	tail := ""
	if it.key != "" {
		tail += `<span class="ke">` + esc(it.key) + `</span>`
	}
	if it.submenu {
		tail += sf("chevron.right", "sec", "sf ar")
	}
	return `<div class="` + strings.Join(cls, " ") + `" style="padding-left:` + itoa(it.indent*14) + `px"` + tip + `>` +
		p.lead(flags, it.state, it.icon) + `<span class="tx">` + body.String() + `</span>` + tail + `</div>`
}

func (p *page) lead(flags panelFlags, state string, icon *symbol) string {
	out := ""
	if flags.state {
		switch state {
		case "on":
			out += sf("checkmark", "label", "sf st")
		case "mixed":
			out += sf("minus", "label", "sf st")
		default:
			out += `<span class="st"></span>`
		}
	}
	if flags.image {
		if icon != nil {
			out += sf(icon.name, icon.color, "sf im")
		} else {
			out += `<span class="im"></span>`
		}
	}
	return out
}

// Row metrics of the rendered menu, in CSS pixels.
const (
	rowH  = 24
	sepH  = 11
	headH = 22
	pad   = 6
)

func itemH(it item) int {
	switch it.kind {
	case "sep":
		return sepH
	case "header":
		return headH
	}
	return rowH
}

func rowTop(items []item, sid string) int {
	y := pad
	for _, it := range items {
		if it.sid == sid {
			return y
		}
		y += itemH(it)
	}
	fail("no row %s", sid)
	return 0
}

func height(items []item) int {
	h := pad * 2
	for _, it := range items {
		h += itemH(it)
	}
	return h
}

func (p *page) panel(items []item, top int, cls, extra string) string {
	var flags panelFlags
	for _, it := range items {
		flags.state = flags.state || it.state != ""
		flags.image = flags.image || (it.kind == "item" && it.icon != nil)
	}
	var rows strings.Builder
	for _, it := range items {
		rows.WriteString(p.renderRow(it, flags))
	}
	return `<div class="menu ` + cls + `" style="margin-top:` + itoa(top) + `px">` + rows.String() + extra + `</div>`
}

// sub is a submenu opened from the row with the given sid of the previous menu in a cascade.
type sub struct {
	sid   string
	items []item
}

// cascade renders a menu with open submenus. crop: "top" / "bottom" when the first panel is
// only a slice of the menu (drawn faded at that edge); tip is extra markup for the first panel.
func (p *page) cascade(first []item, subs []sub, menubar bool, crop, tip string) string {
	cls := ""
	if crop != "" {
		cls = "crop-" + crop
	}
	panels := []string{p.panel(first, 0, cls, tip)}
	h := height(first)
	y := 0
	prev := first
	for _, s := range subs {
		y = y + rowTop(prev, s.sid) - pad
		panels = append(panels, p.panel(s.items, y, "", ""))
		h = max(h, y+height(s.items))
		prev = s.items
	}
	bar := ""
	if menubar {
		bar = `<div class="menubar"><span class="mbi">` + sf("tray.connected", "label", "sf mb") + `</span>` +
			`<span class="mbcap">` + esc(p.p.Menubar) + `</span></div>`
	}
	return `<div class="scene">` + bar + `<div class="cascade" style="min-height:` + itoa(h) + `px">` + strings.Join(panels, "") + `</div></div>`
}

// fig wraps content with a caption; caption is HTML (already escaped).
func fig(caption, content string) string {
	return `<figure>` + content + `<figcaption>` + caption + `</figcaption></figure>`
}

// ---------------------------------------------------------------------------- sections

func (p *page) sMenu() string {
	web := byName["web-1"]
	main := p.mainMenu(withHL(defaultMenu(), "tun:web-1"))
	tm := p.tunnelMenu(web, true)
	info := p.infoMenu(p.info(web))
	tip := p.tunnelItem(byName["build-1"], []int{0, 0, 0}, false, "").tip
	// The tooltip sits under the open submenus, level with the build-1 row or below the Connection Info panel.
	infoBottom := rowTop(main, "tun:web-1") - pad + rowTop(tm, "info") - pad + height(info)
	y := max(rowTop(main, "tun:build-1")+rowH, infoBottom+14)
	lines := strings.Split(tip, "\n")
	for i := range lines {
		lines[i] = esc(lines[i])
	}
	tipbox := `<div class="tooltip" style="top:` + itoa(y) + `px;left:calc(100% - 30px)"><b>` + esc(p.p.Tooltip) + ` · build-1</b><br>` +
		strings.Join(lines, "<br>") + `</div>`
	return p.cascade(main, []sub{{"tun:web-1", tm}, {"info", info}}, true, "", tipbox)
}

func withHL(o menuOpts, hl string) menuOpts {
	o.hl = hl
	return o
}

func (p *page) sAlt() string {
	o := defaultMenu()
	o.problems, o.alt = false, true
	return p.cascade(p.mainMenu(o), nil, false, "", "")
}

// legend renders a case / row / symbol table.
func (p *page) legend(rows []string) string {
	return `<table class="legend"><thead><tr><th>` + esc(p.p.CCase) + `</th><th>` + esc(p.p.CRow) + `</th>` +
		`<th>` + esc(p.p.CSymbol) + `</th></tr></thead><tbody>` + strings.Join(rows, "") + `</tbody></table>`
}

func (p *page) sStates() string {
	on := func() *instance { return online() }
	type tcase struct {
		key string
		t   *tunnel
	}
	cases := []tcase{
		{"connected2", tun(tunnel{id: "x1", name: "web-1", state: "connected", port: 23001, active: 2, instance: on()})},
		{"connected0", tun(tunnel{id: "x1", name: "web-1", state: "connected", port: 23001, instance: on()})},
		{"rdp", tun(tunnel{id: "x1", name: "win-jump", state: "connected", port: 23002, active: 1, kind: "rdp", rdpReady: true, instance: on()})},
		{"connecting", tun(tunnel{id: "x1", name: "bastion", state: "connecting", port: 23004})},
		{"retrying", tun(tunnel{id: "x1", name: "bastion", state: "retrying", port: 23004})},
		{"disconnected", tun(tunnel{id: "x1", name: "web-1", port: 23001, instance: on()})},
		{"old", tun(tunnel{id: "x1", name: "build-1", port: 23005, instance: &instance{state: "running", ping: "Online", oldAgent: true}})},
		{"idle", tun(tunnel{id: "x1", name: "db-1", state: "idle", port: 23003, instance: on()})},
		{"server_idle", tun(tunnel{id: "x1", name: "db-1", state: "server_idle", port: 23003, instance: on()})},
		{"error", tun(tunnel{id: "x1", name: "api-2", state: "error", port: 23102, lastError: newMsg("reason.port_in_use")})},
		{"no_access", tun(tunnel{id: "x1", name: "api-1", state: "no_access", port: 23101})},
		{"not_registered", tun(tunnel{id: "x1", name: "batch-1", port: 23006, instance: &instance{state: "running", notRegistered: true}})},
		{"offline", tun(tunnel{id: "x1", name: "legacy-1", port: 23007, instance: &instance{state: "running", ping: "ConnectionLost"}})},
		{"stopped", tun(tunnel{id: "x1", name: "web-3", port: 23008, instance: &instance{state: "stopped", ping: "ConnectionLost"}})},
		{"gone", tun(tunnel{id: "x1", name: "old-box", port: 23103, instance: &instance{gone: true}})},
	}
	var names []cell
	for _, c := range cases {
		names = append(names, cell{c.t.name, "bold"})
	}
	tb := tabs([][]cell{names, {{":00000", "mono"}}}, 16, 80)
	var rows []string
	for _, c := range cases {
		it := p.tunnelItem(c.t, tb, false, "")
		ic, _, _, _ := p.display(c.t)
		rows = append(rows, `<tr><td>`+esc(p.p.Cases[c.key])+`</td><td>`+p.panel([]item{it}, 0, "one", "")+
			`</td><td><code>`+esc(ic.name)+`</code></td></tr>`)
	}
	return p.legend(rows)
}

func (p *page) sAccounts() string {
	base := func(a account) *account {
		if a.kind == "" {
			a.kind = "sso"
		}
		a.inConfig = true
		return &a
	}
	type acase struct {
		key  string
		a    *account
		busy string
	}
	cases := []acase{
		{"in_h", base(account{profile: "dev", allowed: true, loggedIn: true, accountID: "123456789012", left: secs(7*3600 + 60)}), ""},
		{"in_m", base(account{profile: "prod", allowed: true, loggedIn: true, accountID: "210987654321", left: secs(45*60 + 10)}), ""},
		{"in", base(account{profile: "staging", kind: "process", allowed: true, loggedIn: true, accountID: "123456789012"}), ""},
		{"expired", base(account{profile: "dev", allowed: true, expired: true, accountID: "123456789012"}), ""},
		{"out", base(account{profile: "sandbox", allowed: true}), ""},
		{"busy_sso", base(account{profile: "sandbox", allowed: true}), p.L("account.signing_in_browser")},
		{"busy_scan", base(account{profile: "dev", allowed: true, loggedIn: true, accountID: "123456789012", left: secs(7 * 3600)}), p.L("account.scanning")},
		{"unusable", base(account{profile: "legacy", reason: newMsg("profile.reason.static_keys")}), ""},
		{"missing", nil, ""},
	}
	var rows []acctRow
	for _, c := range cases {
		name := "old-profile"
		if c.a != nil {
			name = c.a.profile
		}
		rows = append(rows, acctRow{name, c.a})
	}
	tb := p.accountTabs(rows)
	var out []string
	for i, c := range cases {
		it := p.accountItem(c.a, rows[i].name, tb, c.busy, false, "")
		out = append(out, `<tr><td>`+esc(p.p.Acases[c.key])+`</td><td>`+p.panel([]item{it}, 0, "one", "")+
			`</td><td><code>`+esc(it.icon.name)+`</code></td></tr>`)
	}
	return p.legend(out)
}

func head(items []item, n int) []item { return items[:n] }

func tail(items []item, n int) []item { return items[len(items)-n:] }

func (p *page) sSubmenus() string {
	dev := accounts[0]
	acctIdle := p.cascade(head(p.mainMenu(withHL(defaultMenu(), "acct:dev")), 4),
		[]sub{{"acct:dev", p.accountMenu(dev, false)}}, false, "bottom", "")
	busy := withHL(defaultMenu(), "acct:dev")
	busy.busy = map[string]string{"dev": p.L("account.scanning")}
	acctBusy := p.cascade(head(p.mainMenu(busy), 4), []sub{{"acct:dev", p.accountMenu(dev, true)}}, false, "bottom", "")
	win := byName["win-jump"]
	rdp := p.cascade(head(p.mainMenu(withHL(defaultMenu(), "tun:win-jump")), 8),
		[]sub{{"tun:win-jump", p.tunnelMenu(win, true)}, {"info", p.infoMenu(p.info(win))}}, false, "bottom", "")
	winOwn := byID["tw"]
	own := p.cascade(p.tunnelMenu(winOwn, true), []sub{{"info", p.infoMenu(p.info(winOwn))}}, false, "", "")
	gone := p.cascade(p.tunnelMenu(byName["old-box"], false), nil, false, "", "")
	tcpT := byID["th"]
	tcp := p.cascade(p.tunnelMenu(tcpT, true), []sub{{"info", p.infoMenu(p.info(tcpT))}}, false, "", "")
	ssh := p.cascade(tail(p.mainMenu(withHL(defaultMenu(), "ssh")), 8), []sub{{"ssh", p.sshMenu(true)}}, false, "top", "")
	sshNone := p.cascade(p.sshMenu(false), nil, false, "", "")
	settings := p.cascade(tail(p.mainMenu(withHL(defaultMenu(), "settings")), 8),
		[]sub{{"settings", p.settingsMenu(true)}, {"lang", p.languageMenu()}}, false, "top", "")
	other := p.cascade(tail(p.mainMenu(withHL(defaultMenu(), "other")), 8), []sub{{"other", p.otherMenu()}}, false, "top", "")
	probs := p.cascade(head(p.mainMenu(withHL(defaultMenu(), "problems")), 4), []sub{{"problems", p.problemsMenu()}}, false, "bottom", "")
	row := func(figs ...string) string { return `<div class="row">` + strings.Join(figs, "") + `</div>` }
	pr := p.p
	return row(fig(esc(pr.SAccount), acctIdle), fig("", acctBusy)) +
		row(fig(esc(pr.SRdp), rdp)) +
		row(fig(esc(pr.SRdpOwn), own), fig(esc(pr.SGone), gone)) +
		row(fig(esc(pr.STCP), tcp)) +
		row(fig(esc(pr.SSsh), ssh), fig(esc(pr.SSshNone), sshNone)) +
		row(fig(esc(pr.SSettings), settings)) +
		row(fig(esc(pr.SOther), other), fig(esc(pr.SProblems), probs))
}

func (p *page) sStates2() string {
	disabled := func(title, tip string) item {
		it := mi(title)
		it.disabled, it.tip = true, tip
		return it
	}
	quit := mi(p.L("menu.quit"))
	quit.key = "⌘Q"
	starting := []item{disabled(p.L("menu.starting"), ""), quit}
	failed := []item{disabled("⚠ "+p.L("menu.state_failed"), "broken pipe"), mi(p.L("menu.open_logs")), quit}
	downText := p.L("ui.core_exited", "code", 2)
	down := []item{disabled("⚠ "+short(downText, 28), ""), mi(p.L("menu.restart_core")), mi(p.L("menu.open_logs")), sep, quit}
	scene := func(items []item, sym string) string {
		bar := `<div class="menubar"><span class="mbi">` + sf(sym, "label", "sf mb") + `</span>` +
			`<span class="mbcap">` + esc(p.p.Menubar) + `: ` + esc(sym) + `</span></div>`
		return `<div class="scene">` + bar + `<div class="cascade">` + p.panel(items, 0, "", "") + `</div></div>`
	}
	fresh := []*account{
		{profile: "dev", kind: "sso", allowed: true},
		{profile: "prod", kind: "sso", allowed: true},
	}
	newUser := p.mainMenu(menuOpts{accounts: fresh})
	const icon = "tray.idle"
	pr := p.p
	return `<div class="row">` + fig(esc(pr.SStarting), scene(starting, icon)) +
		fig(esc(pr.SFailed), scene(failed, icon)) +
		fig(esc(pr.SDown), scene(down, "exclamationmark.triangle")) +
		fig(esc(pr.SNew), scene(newUser, icon)) + `</div>`
}

// ---------------------------------------------------------------------------- windows

func window(title, body string, width int, cls string) string {
	return `<div class="win ` + cls + `" style="width:` + itoa(width) + `px"><div class="titlebar"><span class="tl r"></span>` +
		`<span class="tl y"></span><span class="tl g"></span><span class="wt">` + esc(title) + `</span></div>` +
		`<div class="wbody">` + body + `</div></div>`
}

func btn(text string, def, disabled bool) string {
	cls := "btn"
	if def {
		cls += " def"
	}
	if disabled {
		cls += " dis"
	}
	return `<span class="` + cls + `">` + esc(text) + `</span>`
}

// candidate is one instance in the discovery result (ScanWindow.swift).
type candidate struct {
	id, region, label, platform, ping string
	name                              string
	rport                             int
	user                              string
	lport                             int
	writable                          bool
	existing                          string
	notes                             []*msg
}

func (p *page) scanView() string {
	regions := []string{"ap-northeast-1", "us-west-2"}
	cands := []candidate{
		{id: "i-0fedcba9876543210", region: "ap-northeast-1", label: "web-2", platform: "Amazon Linux 2023", ping: "Online",
			name: "web-2", rport: 22, user: "ec2-user", lport: 23008, writable: true},
		{id: "i-0fedcba9876543211", region: "ap-northeast-1", label: "win-2",
			platform: "Microsoft Windows Server 2022 Datacenter 10.0.20348", ping: "Online",
			name: "win-2", rport: 3389, lport: 23009, writable: true, notes: []*msg{newMsg("scan.note.windows")}},
		{id: "i-0fedcba9876543212", region: "us-west-2", label: "build-2", platform: "Ubuntu 22.04", ping: "ConnectionLost",
			name: "build-2", rport: 22, user: "ubuntu", lport: 23010, writable: true,
			notes: []*msg{newMsg("scan.note.old_agent", "version", "3.0.222")}},
		{id: "i-0123456789abcdef0", region: "ap-northeast-1", label: "web-1", platform: "Amazon Linux 2023", ping: "Online",
			existing: "dev / web-1"},
		{id: "i-0fedcba9876543213", region: "us-west-2", notes: []*msg{newMsg("scan.note.not_registered")}},
	}
	newCount := 0
	for _, c := range cands {
		if c.writable {
			newCount++
		}
	}
	headText := p.L("scan.header", "regions", regions, "found", len(cands), "new", newCount)
	th := []string{"", p.L("scan.col.name"), p.L("scan.col.instance_id"), p.L("scan.col.region"), p.L("scan.col.platform"),
		p.L("scan.col.port_user"), p.L("scan.col.local_port"), p.L("scan.col.status")}
	var rows strings.Builder
	for n, c := range cands {
		var status, color string
		switch {
		case c.existing != "":
			status, color = p.L("scan.existing", "where", c.existing), "sec"
		case c.writable:
			status, color = c.ping, pick(c.ping == "Online", "green", "sec")
		default:
			if len(c.notes) > 0 {
				status = p.msgText(c.notes[0])
			}
			color = "red"
		}
		name := c.name
		if name == "" {
			name = c.label
		}
		if name == "" {
			name = "—"
		}
		pu := "—"
		if c.rport != 0 {
			pu = itoa(c.rport)
			if c.user != "" {
				pu += " · " + c.user
			}
		}
		box := `<span class="cb off"></span>`
		if c.writable {
			box = `<span class="cb on">` + sf("checkmark", "white", "sf") + `</span>`
		}
		lport := "—"
		if c.lport != 0 {
			lport = esc(itoa(c.lport))
		}
		rows.WriteString(`<tr class="` + pick(n%2 == 1, "z", "") + `"><td>` + box + `</td><td>` + esc(name) + `</td><td class="mono">` + esc(c.id) + `</td>` +
			`<td>` + esc(c.region) + `</td><td>` + esc(c.platform) + `</td><td>` + esc(pu) + `</td>` +
			`<td class="mono">` + lport + `</td><td class="k-` + color + `">` + esc(status) + `</td></tr>`)
	}
	var ths, notes strings.Builder
	for _, x := range th {
		ths.WriteString(`<th>` + esc(x) + `</th>`)
	}
	for _, c := range cands {
		if !c.writable {
			continue
		}
		label := c.name
		if label == "" {
			label = c.id
		}
		for _, m := range c.notes {
			notes.WriteString(`<div class="cap s">` + esc(label+p.L("detail.separator")+p.msgFull(m)) + `</div>`)
		}
	}
	body := `<div class="sv"><div class="h">` + esc(headText) + `</div><div class="cap">` + esc(p.L("scan.explain")) + `</div>` +
		`<table class="tbl"><thead><tr>` + ths.String() + `</tr></thead><tbody>` + rows.String() + `</tbody></table>` +
		notes.String() +
		`<div class="cap s">` + esc(p.L("scan.account_level")) + `</div>` +
		`<div class="bar">` + btn(p.L("scan.scan_all"), false, false) + `<span class="sp"></span>` + btn(p.L("button.cancel"), false, false) +
		btn(p.L("scan.add", "count", newCount), true, false) + `</div></div>`
	title := p.L("scan.title", "profile", "dev")
	progress := `<div class="prog"><span class="spin"></span><div class="k-sec">` +
		esc(p.L("scan.progress.region_done", "done", 1, "total", 2, "region", "ap-northeast-1")) + `</div>` +
		btn(p.L("button.cancel"), false, false) + `</div>`
	return fig(esc(p.p.SProgress), window(title, progress, 1180, "")) +
		fig(esc(p.p.SResult), window(title, body, 1180, ""))
}

// detailRow is one key / value line of the Details window.
type detailRow struct {
	k, v       string
	mono, copy bool
	color      string
	note       string
}

func (r detailRow) html() string {
	cls := pick(r.mono, "mono", "") + " " + pick(r.color != "", "k-"+r.color, "")
	vv := `<span class="` + cls + `">` + esc(r.v) + `</span>`
	if r.copy {
		vv += sf("doc.on.doc", "sec", "sf cp")
	}
	n := ""
	if r.note != "" {
		n = `<div class="note">` + esc(r.note) + `</div>`
	}
	return `<div class="dl"><span class="dk">` + esc(r.k) + `</span><span class="dv"><span>` + vv + `</span>` + n + `</span></div>`
}

func detailSection(title string, rows []detailRow) string {
	var b strings.Builder
	for _, r := range rows {
		b.WriteString(r.html())
	}
	return `<div class="dsec"><div class="dst">` + esc(title) + `</div><div class="dbox">` + b.String() + `</div></div>`
}

func (p *page) detailsView() string {
	t := byName["web-1"]
	ic, text, color, _ := p.display(t)
	tunnelRows := []detailRow{
		{k: p.L("details.local_address"), v: "127.0.0.1:23001", mono: true, copy: true},
		{k: p.L("details.remote_port"), v: "22", mono: true},
		{k: p.L("details.os_user"), v: "ec2-user", mono: true, copy: true},
		{k: p.L("details.idle"), v: p.L("details.idle.after", "duration", duration30m[p.lang])},
		{k: p.L("details.last_key_push"), v: p.sys["ago2"]},
	}
	instRows := []detailRow{
		{k: p.L("details.instance_id"), v: t.target, mono: true, copy: true},
		{k: p.L("details.name_tag"), v: "web-server", note: p.L("details.name_tag.note")},
		{k: p.L("details.instance_type"), v: "t3.micro · x86_64"},
		{k: p.L("details.ec2_state"), v: "running", color: "green"},
		{k: p.L("details.platform"), v: "Amazon Linux"},
		{k: p.L("details.private_ip"), v: "10.0.1.23", mono: true, copy: true},
		{k: p.L("details.az"), v: "ap-northeast-1a", mono: true},
		{k: p.L("details.launch_time"), v: p.sys["launched"]},
		{k: p.L("details.instance_profile"), v: "ssm-instance-role", mono: true},
		{k: "SSM", v: "Online · agent 3.3.1142.0", color: "green"},
		{k: p.L("details.last_ping"), v: p.sys["ago1"]},
	}
	acctRows := []detailRow{
		{k: p.L("details.profile"), v: "dev", mono: true},
		{k: p.L("details.region"), v: p.regionLabel("ap-northeast-1")},
		{k: p.L("details.account_id"), v: "123456789012", mono: true, copy: true},
	}
	body := `<div class="dhead">` + sf(ic.name, ic.color, "sf big") + `<div><div class="dn">` + esc(t.name) + `</div>` +
		`<div class="mono k-sec">SSH · 127.0.0.1:` + itoa(t.port) + `</div></div><span class="sp"></span><span class="k-` + color + `">` + esc(text) + `</span></div>` +
		detailSection(p.L("details.section.tunnel"), tunnelRows) + detailSection(p.L("details.section.instance"), instRows) +
		detailSection(p.L("details.section.account"), acctRows) +
		`<div class="bar"><span class="cap s">` + esc(p.L("details.checked_at", "when", p.sys["ago1"])) + `</span><span class="sp"></span>` +
		btn(p.L("button.refresh"), false, false) + `</div>` +
		`<div class="bar">` + btn(p.L("tunnel.disconnect"), true, false) + btn(p.L("details.copy_info"), false, false) +
		btn(p.L("details.forget_host_key"), false, false) + `<span class="sp"></span>` +
		`<span class="link">` + sf("arrow.up.forward.square", "accent", "sf") + ` ` + esc(p.L("details.console")) + `</span></div>`
	return window(p.L("details.title", "name", t.name), `<div class="dv-wrap">`+body+`</div>`, 480, "")
}

func (p *page) aboutView() string {
	g := func(k, v string) string {
		return `<div class="dl"><span class="dk ak">` + k + `</span><span class="dv">` + v + `</span></div>`
	}
	grid := g("core", esc(p.L("about.core.matches"))) +
		g("session-manager-plugin", `<span class="mono">`+pluginVersion+`</span> <span class="k-green">`+
			sf("checkmark.seal.fill", "green", "sf")+` `+esc(p.L("about.verified"))+`</span>`) +
		g("", `<span class="cap s">`+esc(p.L("about.plugin.builtin"))+`</span>`) +
		g("macOS", esc(macOS))
	body := `<div class="about"><div class="appicon">` + sf("tray.connected", "white", "sf") + `</div>` +
		`<div class="an">SSM Tunnel</div><div class="k-sec">` + esc(p.L("about.version", "version", appVersion, "commit", appCommit)) + `</div>` +
		`<div class="dbox">` + grid + `</div>` +
		`<div class="bar c"><span class="btn" title="` + esc(p.L("about.copy_diagnostics.tip")) + `">` + esc(p.L("about.copy_diagnostics")) + `</span>` +
		btn(p.L("menu.open_logs"), false, false) + `</div>` +
		`<div class="cap s ctr">` + esc(p.L("about.privacy")) + `</div>` +
		`<div class="bar c s"><span class="link">` + esc(p.L("about.homepage")) + `</span><span class="link">` + esc(p.L("about.licenses")) + `</span></div>` +
		`<div class="cap xs ctr">` + esc(p.L("about.copyright")) + `<br><span class="link">` + esc(p.L("about.license")) + `</span></div></div>`
	return window(p.L("menu.about"), body, 400, "")
}

func (p *page) notifications() string {
	type event struct {
		tunnel string
		m      *msg
		action string
	}
	events := []event{
		{"", newMsg("profile.sign_in_needed", "profile", "dev", "error", "the SSO session has expired"), "login"},
		{"web-1", newMsg("profile.credentials_invalid", "profile", "dev", "error", "ExpiredTokenException: the security token included in the request is expired"), "login"},
		{"", newMsg("instance.status_denied", "profile", "dev", "error", "UnauthorizedOperation: You are not authorized to perform this operation."), ""},
		{"db-1", newMsg("reason.server_idle"), ""},
		{"", newMsg("config.invalid", "error", "yaml: line 12: did not find expected key"), "edit-config"},
		{"win-jump", newMsg("rdp.password_set", "user", "ssmt-dev"), ""},
	}
	actions := map[string]string{"login": "notify.action.login", "force-connect": "notify.action.force_connect", "edit-config": "notify.action.edit_config"}
	var out strings.Builder
	for i, e := range events {
		if i >= len(p.p.Ncases) {
			break
		}
		var parts []string
		for _, x := range []string{p.msgText(e.m), e.tunnel} {
			if x != "" {
				parts = append(parts, x)
			}
		}
		title := strings.Join(parts, " · ")
		body := p.msgDetail(e.m)
		b := ""
		if e.action != "" {
			b = `<div class="nact">` + esc(p.L(actions[e.action])) + `</div>`
		}
		nb := ""
		if body != "" {
			nb = `<div class=nbody>` + esc(body) + `</div>`
		}
		out.WriteString(`<figure><div class="notif"><div class="nicon">` + sf("tray.connected", "white", "sf") + `</div>` +
			`<div class="ntext"><div class="ntitle">` + esc(title) + `</div>` + nb + `</div>` + b + `</div>` +
			`<figcaption>` + esc(p.p.Ncases[i]) + `</figcaption></figure>`)
	}
	return `<div class="ngrid">` + out.String() + `</div>`
}

// hints renders operation hints (4.4): the answer to what the user just did, under the menu bar icon.
func (p *page) hints() string {
	type hint struct {
		icon, color, title, detail, action string
		closable                           bool
		more                               int
	}
	hs := []hint{
		{"ellipsis.circle.fill", "blue", p.L("hint.starting", "name", "nightly"), p.L("hint.starting.detail"), "", false, 0},
		{"checkmark.circle.fill", "green", p.L("hint.connected", "name", "web-1"), p.L("tunnel.tip_mapping", "local", "127.0.0.1:23001", "remote", 22), "", false, 0},
		{"exclamationmark.triangle.fill", "orange", p.L("hint.connect_failed", "name", "legacy-1"), p.msgText(newMsg("instance.ping_status", "status", "ConnectionLost")), p.L("notify.action.force_connect"), true, 0},
		{"exclamationmark.triangle.fill", "orange", p.msgText(newMsg("reason.server_idle")) + " · db-1", "", "", true, 1},
	}
	var out strings.Builder
	for i, h := range hs {
		if i >= len(p.p.Hcases) {
			break
		}
		d := ""
		if h.detail != "" {
			d = `<div class=nbody>` + esc(h.detail) + `</div>`
		}
		if h.action != "" {
			d += `<div class="hact">` + esc(h.action) + `</div>`
		}
		if h.more > 0 {
			d += `<div class="hmore">` + esc(p.L("hint.more", "count", h.more)) + `</div>`
		}
		x := ""
		if h.closable {
			x = `<span class="hx">×</span>`
		}
		out.WriteString(`<figure><div class="hint">` + sf(h.icon, h.color, "sf") + `<div class="ntext"><div class="ntitle">` + esc(h.title) + `</div>` + d + `</div>` + x + `</div>` +
			`<figcaption>` + esc(p.p.Hcases[i]) + `</figcaption></figure>`)
	}
	return `<div class="ngrid">` + out.String() + `</div>`
}

func (p *page) copyAll() string {
	var b strings.Builder
	for _, n := range []string{"web-1", "win-jump"} {
		b.WriteString(`<pre class="copy">` + esc(p.infoText(p.info(byName[n]))) + `</pre>`)
	}
	return b.String()
}

// ---------------------------------------------------------------------------- page

func (p *page) build(htmlLang string) string {
	pr := p.p
	ids := []string{"menu", "alt", "states", "accounts", "submenus", "states2", "scan", "details", "about", "notify", "hints", "copy"}
	var nav strings.Builder
	for i, id := range ids {
		if i >= len(pr.Nav) {
			break
		}
		nav.WriteString(`<a href="#` + id + `">` + esc(pr.Nav[i]) + `</a>`)
	}
	type section struct{ id, h, lead, content string }
	sections := []section{
		{"menu", pr.HMenu, pr.LMenu, p.sMenu()},
		{"alt", pr.HAlt, pr.LAlt, p.sAlt()},
		{"states", pr.HStates, pr.LStates, p.sStates()},
		{"accounts", pr.HAccounts, pr.LAccounts, p.sAccounts()},
		{"submenus", pr.HSub, "", p.sSubmenus()},
		{"states2", pr.HStates2, "", p.sStates2()},
		{"scan", pr.HScan, pr.LScan, `<div class="col">` + p.scanView() + `</div>`},
		{"details", pr.HDetails, pr.LDetails, p.detailsView()},
		{"about", pr.HAbout, pr.LAbout, p.aboutView()},
		{"notify", pr.HNotify, pr.LNotify, p.notifications()},
		{"hints", pr.HHints, pr.LHints, p.hints()},
		{"copy", pr.HCopy, pr.LCopy, `<div class="row">` + p.copyAll() + `</div>`},
	}
	var body strings.Builder
	for _, s := range sections {
		lead := ""
		if s.lead != "" {
			lead = `<p class=lead>` + esc(s.lead) + `</p>`
		}
		body.WriteString(`<section id="` + s.id + `"><h2>` + esc(s.h) + `</h2>` + lead + `<div class="stage">` + s.content + `</div></section>`)
	}
	return `<!doctype html>
<html lang="` + htmlLang + `">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>` + esc(pr.Title) + `</title>
<style>` + css + `</style>
</head>
<body>
` + sprite() + `
<header>
<p class="switch">` + pr.Switch + `</p>
<h1>` + esc(pr.Title) + `</h1>
<p class="intro">` + pr.Intro + `</p>
<nav>` + nav.String() + `</nav>
</header>
<main>
` + body.String() + `
</main>
<footer>` + pr.Footer + `</footer>
</body>
</html>
`
}
