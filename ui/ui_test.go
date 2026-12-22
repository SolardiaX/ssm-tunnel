package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// The UI's self-tests: the menu for a made-up state, hints,
// helpers, and the windows' pages through Viva's driver. No core, no AWS, no sign-in.

func TestMain(m *testing.M) {
	os.Setenv("SSMT_UI_PREFS", os.DevNull)
	setLanguage("en")
	os.Exit(m.Run())
}

func yes() *bool { b := true; return &b }

// testController has a small made-up state: one signed-in account with an SSH and an RDP tunnel, one account
// without tunnels, and one not used by the config.
func testController() *controller {
	c := newController(nil)
	c.coreVersion = "v0.0.0-test"
	c.snap = &Snapshot{
		Accounts: []Account{
			{Profile: "dev", Kind: "sso", Allowed: true, LoggedIn: true, AccountID: "123456789012", InConfig: true},
			{Profile: "prod", Kind: "sso", Allowed: true, InConfig: true},
			{Profile: "other", Kind: "static", Allowed: true},
		},
		Tunnels: []TunnelStatus{
			{ID: "t1", Name: "web-1", State: "connected", Active: 2, LocalPort: 23001, RemotePort: 22, Rev: 3,
				Instance: &InstanceInfo{State: "running", Registered: yes(), PingStatus: "Online"}},
			{ID: "t2", Name: "win-jump", State: "disconnected", LocalPort: 23003, RemotePort: 3389, RDPReady: true, Rev: 1,
				Instance: &InstanceInfo{State: "running", Registered: yes(), PingStatus: "Online"}},
		},
		Groups:    []Group{{Profile: "dev", Region: "us-east-1", Tunnels: []string{"t1", "t2"}}},
		SSHKey:    &KeyInfo{Fingerprint: "SHA256:example", PublicKey: "ssh-ed25519 AAAA example"},
		AutoLogin: true,
	}
	c.infos = map[string]ConnectInfo{
		"t1": {Tunnel: "web-1", Profile: "dev", Region: "us-east-1", Target: "i-0123456789abcdef0", Kind: "ssh"},
		"t2": {Tunnel: "win-jump", Profile: "dev", Region: "us-east-1", Target: "i-0123456789abcdef0", Kind: "rdp", RDPProvision: true},
	}
	return c
}

// find returns the first item titled title anywhere in items.
func find(items []menuItem, title string) *menuItem {
	for i := range items {
		if items[i].Title == title {
			return &items[i]
		}
		if m := find(items[i].Sub, title); m != nil {
			return m
		}
	}
	return nil
}

func mustFind(t *testing.T, items []menuItem, title string) *menuItem {
	t.Helper()
	m := find(items, title)
	if m == nil {
		t.Fatalf("no menu item %q", title)
	}
	return m
}

func enabled(t *testing.T, items []menuItem, title string) {
	t.Helper()
	if m := mustFind(t, items, title); m.Disabled || m.action == nil {
		t.Errorf("%q is disabled", title)
	}
}

func TestMenuItems(t *testing.T) {
	c := testController()
	items := c.buildMenu()
	for _, title := range []string{L("tunnel.details"), L("account.refresh_instances"), L("menu.no_tunnels"), L("tunnel.copy_rdp_password"),
		L("tunnel.delete_rdp_accounts"), L("ssh.rotate"), L("menu.about"), L("menu.disconnect_all")} {
		enabled(t, items, title)
	}
	// The app's settings are in the Settings window only: the menu has just "Settings…", no submenu.
	if s := mustFind(t, items, L("settings.open")); len(s.Sub) > 0 || s.Key != "," {
		t.Errorf("Settings item %+v", s)
	}
	if find(items, L("settings.language")) != nil || find(items, L("settings.auto_login")) != nil {
		t.Error("the menu still has settings of the Settings window")
	}
	// "prod" has no tunnels: its row starts discovery; "other" is not in the config.
	mustFind(t, items, L("menu.other_profiles"))
	// The ⌥ alternate follows its tunnel row.
	alt := mustFind(t, items, L("tunnel.disconnect_named", "name", "web-1"))
	if !alt.Alternate {
		t.Error("Disconnect web-1 is not an alternate")
	}
}

func TestMenuCoreDown(t *testing.T) {
	c := testController()
	c.coreDown = "exited"
	items := c.buildMenu()
	enabled(t, items, L("menu.restart_core"))
	enabled(t, items, L("menu.open_logs"))
	c.coreDown, c.snap, c.stateErr = "", nil, "broken"
	enabled(t, c.buildMenu(), L("menu.open_logs"))
}

func TestMenuWithoutRDPProvision(t *testing.T) {
	c := testController()
	info := c.infos["t2"]
	info.RDPProvision = false
	c.infos["t2"] = info
	if find(c.buildMenu(), L("tunnel.delete_rdp_accounts")) != nil {
		t.Error("Delete RDP accounts shown without rdp.provision_account")
	}
}

func TestMenuLanguages(t *testing.T) {
	defer setLanguage("en")
	c := testController()
	for _, lang := range supportedLanguages {
		setLanguage(lang)
		var missing []string
		var walk func([]menuItem)
		walk = func(items []menuItem) {
			for _, m := range items {
				texts := []string{m.Title, m.Tip}
				for _, col := range m.Cols {
					texts = append(texts, col.Text)
				}
				for _, s := range texts {
					// An untranslated key shows as itself.
					if strings.Contains(s, ".") && !strings.ContainsAny(s, " :·…") && strings.ToLower(s) == s && !strings.HasPrefix(s, "SHA256") {
						missing = append(missing, s)
					}
				}
				walk(m.Sub)
			}
		}
		walk(c.buildMenu())
		if len(missing) > 0 {
			t.Errorf("%s: untranslated %v", lang, missing)
		}
	}
}

type fakeView struct{ shown, hidden int }

func (v *fakeView) show([]byte) { v.shown++ }
func (v *fakeView) hide()       { v.hidden++ }

func TestHintsWaitForTheMenu(t *testing.T) {
	c := testController()
	v := &fakeView{}
	c.hc.view = v
	c.menuOpen = true
	c.hc.show(hint{key: "a", style: hintSuccess, title: "one"})
	c.hc.show(hint{key: "a", style: hintSuccess, title: "two"})
	if v.shown != 0 {
		t.Fatal("a hint showed over the open menu")
	}
	c.menuOpen = false
	c.hc.menuClosed()
	if v.shown != 1 || c.hc.current == nil || c.hc.current.title != "two" {
		t.Fatalf("after the menu closed: shown %d, current %+v", v.shown, c.hc.current)
	}
}

func TestStickyHintsQueue(t *testing.T) {
	c := testController()
	c.hc.view = &fakeView{}
	c.hc.show(hint{key: "n1", style: hintFailure, title: "first", sticky: true})
	c.hc.show(hint{key: "n2", style: hintFailure, title: "second", sticky: true})
	c.hc.show(hint{key: "t", style: hintSuccess, title: "ordinary"})
	if c.hc.current.title != "ordinary" || len(c.hc.queue) != 2 {
		t.Fatalf("current %q, queue %d", c.hc.current.title, len(c.hc.queue))
	}
	c.hc.close()
	if c.hc.current.title != "first" {
		t.Fatalf("the sticky hint did not come back: %q", c.hc.current.title)
	}
}

func TestHintClickOpensAction(t *testing.T) {
	c := testController()
	c.hc.view = &fakeView{}
	clicked := false
	c.hc.show(hint{key: "t", style: hintFailure, title: "failed", onClick: func() { clicked = true }})
	c.hc.action(-2)
	if !clicked || c.hc.current != nil {
		t.Fatal("a click on the hint did not run onClick and close it")
	}
}

func TestHelpers(t *testing.T) {
	if got := duration(5400); got != "1 hour, 30 minutes" {
		t.Errorf("duration(5400) = %q", got)
	}
	if got := duration(3600); got != "1 hour" {
		t.Errorf("duration(3600) = %q", got)
	}
	if got := ago(time.Now().Add(-3 * time.Minute).Format(time.RFC3339)); got != "3 min. ago" {
		t.Errorf("ago = %q", got)
	}
	if ago("") != "" || ago("0001-01-01T00:00:00Z") != "" {
		t.Error("ago of no time is not empty")
	}
	for _, tc := range []struct{ region, want string }{
		{"us-east-1", "https://us-east-1.console.aws.amazon.com/"},
		{"cn-north-1", "https://cn-north-1.console.amazonaws.cn/"},
		{"us-gov-west-1", "https://console.amazonaws-us-gov.com/"},
		{"evil.example.com", ""},
	} {
		if got := consoleURL(tc.region, "i-0123456789abcdef0"); !strings.HasPrefix(got, tc.want) || (tc.want == "") != (got == "") {
			t.Errorf("consoleURL(%s) = %q", tc.region, got)
		}
	}
	if consoleURL("us-east-1", "i-0123;rm") != "" {
		t.Error("consoleURL took a bad instance ID")
	}
}

func TestDiagnosticsHideHome(t *testing.T) {
	c := testController()
	home, _ := os.UserHomeDir()
	c.check.Warnings = []Msg{{Key: "selfcheck.plugin_missing"}}
	d := c.diagnostics(home + "/.ssm-tunnel/config.yaml")
	if strings.Contains(d, home) {
		t.Errorf("diagnostics show the home directory:\n%s", d)
	}
	if !strings.Contains(d, "config: ~/.ssm-tunnel/config.yaml") {
		t.Errorf("no config line:\n%s", d)
	}
}

func TestStopConfirmNamesSharedTunnels(t *testing.T) {
	c := testController()
	var got dialog
	testDialog = func(d dialog) { got = d }
	defer func() { testDialog = nil }()
	c.stopInstance(c.snap.Tunnels[0])
	for _, want := range []string{"web-1, win-jump", "web-1"} {
		if !strings.Contains(got.body, want) {
			t.Errorf("stop confirmation lacks %q:\n%s", want, got.body)
		}
	}
	if !got.destructive {
		t.Error("stop confirmation is not destructive")
	}
}

// driver runs a page in Viva's test driver (no window).
func driver(t *testing.T, view func(ui.C)) *app.Driver {
	t.Helper()
	theme := gfx.LightTheme()
	d, err := app.NewDriver(ui.Configure(ui.NewPage(ui.PageConfig{View: view, Theme: &theme}), app.Config{Width: 980, Height: 600}), nil)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestScanPageSelection(t *testing.T) {
	c := testController()
	s := &scanWindow{profile: "dev", result: &ScanView{ScanID: "x", Profile: "dev", Regions: []string{"us-east-1"},
		Candidates:  []Candidate{{InstanceID: "i-0123456789abcdef1", Region: "us-east-1", Name: "api-1", Platform: "Linux", Writable: true}},
		GoneTunnels: []GoneTunnel{{ID: "g", Name: "old-box", Target: "i-0123456789abcdef2", Region: "us-east-1", LocalPort: 23020}}},
		selected: map[string]bool{"i-0123456789abcdef1": true}, remove: map[string]bool{}}
	d := driver(t, func(cx ui.C) { c.scanPage(cx, s) })
	d.Paint()
	if !hasLabel(d, L("scan.add.one", "count", 1)) {
		t.Fatalf("no %q button", L("scan.add.one", "count", 1))
	}
	clickLabel(t, d, "old-box")
	if !s.remove["g"] {
		t.Fatal("ticking the gone tunnel did not select it")
	}
}

func TestDetailsPage(t *testing.T) {
	c := testController()
	v := DetailsView{Tunnel: c.snap.Tunnels[0], Kind: "ssh", Profile: "dev", Region: "us-east-1", Target: "i-0123456789abcdef0",
		RemotePort: 22, IdleTimeoutSeconds: 1800, Instance: c.snap.Tunnels[0].Instance}
	d := driver(t, func(cx ui.C) { c.detailsPage(cx, &detailsWindow{id: "t1", view: v}) })
	d.Paint()
	for _, want := range []string{L("tunnel.disconnect"), L("details.forget_host_key"), L("details.console")} {
		if !hasLabel(d, want) {
			t.Errorf("no %q", want)
		}
	}
}

func hasLabel(d *app.Driver, label string) bool {
	for _, h := range d.Snapshot().Hits {
		if h.Label == label {
			return true
		}
	}
	return false
}

// clickLabel clicks the control whose label starts with label.
func clickLabel(t *testing.T, d *app.Driver, label string) {
	t.Helper()
	for _, h := range d.Snapshot().Hits {
		if strings.HasPrefix(h.Label, label) {
			r := h.Bounds
			if err := d.Click(r.X+r.Width/2, r.Y+r.Height/2); err != nil {
				t.Fatal(err)
			}
			d.Paint()
			return
		}
	}
	t.Fatalf("no control %q", label)
}

func TestSettingsFormChanges(t *testing.T) {
	set := func(v any) SettingValue { return SettingValue{Value: v, Set: true} }
	def := func(v any) SettingValue { return SettingValue{Value: v} }
	vals := map[string]SettingValue{
		"port_base": def(23000.0), "idle_timeout": set("30m"), "startup_grace": def("2m"), "idle_session_window": def("1m"),
		"generate_ssh_config": def(true), "notify_on_idle": set(true), "ssh.public_key": def(""), "ssh.key_rotation": def("0"),
		"rdp.os_user": def(""), "rdp.group": def([]any{"Remote Desktop Users"}), "rdp.scramble_on_disconnect": def(true),
	}
	f := newSettingsForm("defaults", "", vals)
	if f.dirty() {
		ch, err := f.changes()
		t.Fatalf("a fresh form has changes: %v %v", ch, err)
	}
	*f.text["port_base"] = " 24000 "
	*f.on["notify_on_idle"] = false
	*f.text["rdp.group"] = "Remote Desktop Users, Administrators,"
	f.reset["idle_timeout"] = true
	*f.text["ssh.key_rotation"] = "" // emptied but not set in the file: no change
	ch, err := f.changes()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]any{}
	for _, c := range ch {
		got[c["key"].(string)] = c["value"]
	}
	want := map[string]any{"port_base": 24000, "notify_on_idle": false, "idle_timeout": nil,
		"rdp.group": []string{"Remote Desktop Users", "Administrators"}}
	if len(got) != len(want) {
		t.Fatalf("changes %v", got)
	}
	for k, v := range want {
		if g, ok := got[k]; !ok || strings.Join(strings.Fields(strings.Trim(fmtAny(g), "[]")), " ") != strings.Join(strings.Fields(strings.Trim(fmtAny(v), "[]")), " ") {
			t.Errorf("%s: got %v, want %v", k, g, v)
		}
	}
	*f.text["port_base"] = "24k"
	if _, err := f.changes(); err == nil {
		t.Error("a bad number must be refused")
	}
}

func fmtAny(v any) string {
	return strings.TrimSpace(strings.ReplaceAll(fmt.Sprint(v), "<nil>", "nil"))
}

func TestSettingsPage(t *testing.T) {
	c := testController()
	s := &settingsWindow{tab: tabTunnels, view: &ConfigView{Revision: "r", Defaults: map[string]SettingValue{
		"idle_timeout": {Value: "30m", Set: true}, "port_base": {Value: 23000.0}}}}
	s.form = newSettingsForm("defaults", "", s.view.Defaults)
	d := driver(t, func(cx ui.C) { c.settingsPage(cx, s) })
	d.Paint()
	for _, want := range []string{L("button.save"), L("settings.use_default")} {
		if !hasLabel(d, want) {
			t.Errorf("no %q", want)
		}
	}
	clickLabel(t, d, L("settings.use_default"))
	if !s.form.reset["idle_timeout"] || !s.form.dirty() {
		t.Fatal("Use Default did not mark the setting")
	}
}

func TestTunnelEditorPage(t *testing.T) {
	c := testController()
	set := func(v any) SettingValue { return SettingValue{Value: v, Set: true} }
	ts := TunnelSettings{ID: "dev/us-east-1/i-0123456789abcdef0:22", Region: "us-east-1", Target: "i-0123456789abcdef0",
		RemotePort: 22, Values: map[string]SettingValue{"name": set("web-1"), "local_port": set(23001.0),
			"idle_timeout": set("10m"), "ssh": set(true), "ssh.os_user": set("ec2-user")}}
	e := &tunnelEditor{id: ts.ID, profile: "dev", tunnel: &ts,
		view: &ConfigView{Revision: "r", Profiles: []ProfileSettings{{Profile: "dev", Tunnels: []TunnelSettings{ts}}}}}
	e.form = newSettingsForm("tunnel", ts.ID, ts.Values)
	d := driver(t, func(cx ui.C) { c.tunnelEditorPage(cx, e) })
	d.Paint()
	// name and local_port are required: no Use Default for them, only for idle_timeout, ssh and ssh.os_user.
	if n := countLabel(d, L("settings.use_default")); n != 3 {
		t.Errorf("%d Use Default buttons, want 3", n)
	}
	e.tunnel.RemotePort = 3389 // an RDP tunnel without ssh set: no SSH section, so its Use Default buttons go
	delete(e.form.orig, "ssh")
	delete(e.form.orig, "ssh.os_user")
	d.Paint()
	if n := countLabel(d, L("settings.use_default")); n != 1 {
		t.Errorf("RDP tunnel: %d Use Default buttons, want 1", n)
	}
	*e.form.text["name"] = "web-2"
	ch, err := e.form.changes()
	if err != nil || len(ch) == 0 || ch[0]["key"] != "name" || ch[0]["scope"] != "tunnel" || ch[0]["id"] != ts.ID || ch[0]["value"] != "web-2" {
		t.Fatalf("changes %v %v", ch, err)
	}
}

func TestMappingParams(t *testing.T) {
	m := &mappingWindow{from: TunnelStatus{ID: "dev/us-east-1/i-0123456789abcdef0:22", Name: "web-1"}}
	for _, bad := range []string{"", "x", "0", "70000"} {
		m.remote = bad
		if _, problem := m.mappingParams(); problem == "" {
			t.Errorf("remote port %q accepted", bad)
		}
	}
	m.remote, m.local = " 8080 ", "abc"
	if _, problem := m.mappingParams(); problem == "" {
		t.Error("a bad local port accepted")
	}
	m.local, m.name, m.pushKey, m.osUser = "", " web ", true, "ubuntu"
	p, problem := m.mappingParams()
	if problem != "" {
		t.Fatal(problem)
	}
	if p["remotePort"] != 8080 || p["name"] != "web" || p["pushKey"] != true || p["osUser"] != "ubuntu" || p["from"] != m.from.ID {
		t.Errorf("params %v", p)
	}
	if _, ok := p["localPort"]; ok {
		t.Error("an empty local port must be left to the core")
	}
}

func countLabel(d *app.Driver, label string) int {
	n := 0
	for _, h := range d.Snapshot().Hits {
		if h.Label == label {
			n++
		}
	}
	return n
}

func TestSettingsAccounts(t *testing.T) {
	c := testController()
	c.snap.Accounts = append(c.snap.Accounts, Account{Profile: "keys", Allowed: false})
	if got := c.availableProfiles(); len(got) != 1 || got[0] != "other" {
		t.Fatalf("available %v", got)
	}
	if got := regionsText(SettingValue{}); got != L("accounts.regions.all") {
		t.Error(got)
	}
	if got := regionsText(SettingValue{Value: []any{"us-east-1", "eu-west-1"}, Set: true}); !strings.Contains(got, "us-east-1, eu-west-1") {
		t.Error(got)
	}
	s := &settingsWindow{tab: tabAccounts, view: &ConfigView{Revision: "r", Profiles: []ProfileSettings{
		{Profile: "dev", Values: map[string]SettingValue{}}, {Profile: "prod", Values: map[string]SettingValue{}}}}}
	d := driver(t, func(cx ui.C) { c.settingsPage(cx, s) })
	d.Paint()
	if n := countLabel(d, L("accounts.remove")); n != 2 {
		t.Errorf("%d Remove buttons, want 2", n)
	}
	if !hasLabel(d, L("accounts.add")) || s.addProfile != "other" {
		t.Errorf("no Add for %q", s.addProfile)
	}
	if hasLabel(d, L("button.save")) {
		t.Error("the Accounts page has a Save button; its changes apply at once")
	}
}

func TestRegionsWindow(t *testing.T) {
	r := &regionsWindow{orig: []string{"us-west-2", "ap-northeast-1", "xx-test-1"}, on: map[string]*bool{}}
	r.setList([]string{"ap-northeast-1", "eu-west-1", "us-west-2"})
	if !slices.Contains(r.list, "xx-test-1") || !slices.IsSorted(r.list) {
		t.Fatalf("list %v", r.list) // the profile's own regions stay listed
	}
	if got := r.selected(); !slices.Equal(got, r.orig) {
		t.Fatalf("selected %v", got)
	}
	*r.on["ap-northeast-1"], *r.on["eu-west-1"] = false, true
	if got := r.selected(); !slices.Equal(got, []string{"us-west-2", "xx-test-1", "eu-west-1"}) {
		t.Fatalf("selected %v", got) // existing order kept, new ones after
	}
	r.setList(nil) // the regions the app knows; ticks survive
	if !slices.Contains(r.list, "us-east-1") || !*r.on["eu-west-1"] {
		t.Fatalf("known list %v", r.list)
	}
}

// The General page's switches show values kept elsewhere; a click must still reach them (Changed, not a frame-local
// comparison: Viva writes the click after the frame).
func TestSettingsGeneralSwitch(t *testing.T) {
	c := testController()
	s := &settingsWindow{tab: tabGeneral}
	d := driver(t, func(cx ui.C) { c.settingsPage(cx, s) })
	d.Paint()
	found := false
	var x, y float32
	for _, h := range d.Snapshot().Hits {
		if h.Label == "switch" { // Show Operation Hints is the last one
			found, x, y = true, h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2
		}
	}
	if !found {
		t.Fatal("no switches")
	}
	before := c.prefs.hintsOn()
	d.Click(x, y)
	d.Paint()
	if c.prefs.hintsOn() == before {
		t.Fatal("clicking the hints switch changed nothing")
	}
}
