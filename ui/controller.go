package main

import (
	"encoding/json"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
)

// controller holds the UI's state. Everything in it is read and written on the event-loop thread only: RPC calls run
// in goroutines and hand their results back with app.Application.Post. The UI never reads or writes the config file,
// never calls AWS and never handles credentials or keys (5.2).
type controller struct {
	a    *app.Application
	tray tray
	core *core
	demo bool

	coreVersion string
	coreDown    string // why the core is not usable; the panel offers Restart
	stateErr    string
	snap        *Snapshot
	check       SelfCheck
	infos       map[string]ConnectInfo
	busy        map[string]string // profile -> what is in progress ("Signing in…")
	pending     map[string]uint64 // tunnels the user just connected, with the rev they had

	menuItems           []menuItem       // the menu last built
	actions, oldActions map[int64]func() // the menu items' actions by id: this build and the one before
	nextID              int64            // ids are never reused, so a late click can't reach another item
	menuOpen, menuStale bool             // the menu is open; a change waits for it to close

	hc       *hintCenter
	notifier notifier
	notifyOK bool               // system notifications are available (else Settings says background events are hints)
	watching map[string]watched // tunnels whose connect or disconnect the user just started
	hintSeq  int

	lastDialog            *app.Window                      // test hook (headless.go)
	windows               map[*app.Window]*app.Invalidator // open Viva windows, repainted when the state changes
	scanWin               *scanWindow
	detailWins            map[string]*detailsWindow // by tunnel ID
	settingsWin           *settingsWindow
	editWins              map[string]*tunnelEditor // by tunnel ID
	aboutWin, licensesWin *app.Window
	quitting              bool

	prefs           prefs
	lang            string // "system", "en", "zh-Hans"
	copied, working bool
	phase           int
}

func newController(a *app.Application) *controller {
	p := loadPrefs()
	c := &controller{a: a, infos: map[string]ConnectInfo{}, busy: map[string]string{}, pending: map[string]uint64{},
		watching: map[string]watched{}, windows: map[*app.Window]*app.Invalidator{}, detailWins: map[string]*detailsWindow{}, editWins: map[string]*tunnelEditor{}, prefs: p, lang: p.Language, notifyOK: true}
	c.hc = &hintCenter{c: c}
	return c
}

// startUI sets up what needs the event loop: the tray, hints and notifications.
func (c *controller) startUI() error {
	var err error
	if c.tray, err = newTray(c); err != nil {
		return err
	}
	c.hc.view = newHintView(c)
	c.notifier = newNotifier(c)
	c.notifier.setup(notifyTitles())
	c.changed()
	// Refresh periodically while the menu is closed (time left, config errors…) so it opens up to date.
	go func() {
		for range time.Tick(30 * time.Second) {
			c.a.Post(func() {
				if !c.menuOpen && c.coreDown == "" && !c.quitting {
					c.refresh()
				}
			})
		}
	}()
	return nil
}

// post runs fn on the event-loop thread and updates the tray.
func (c *controller) post(fn func()) {
	c.a.Post(func() {
		fn()
		c.changed()
	})
}

// changed refreshes what depends on the state: the tray icon, the menu and the open windows.
func (c *controller) changed() {
	c.updateIcon()
	c.updateMenu()
	for _, inv := range c.windows {
		inv.Invalidate()
	}
}

func openPath(p string) { app.OpenPath(p) }

// MARK: core

func (c *controller) startCore() {
	c.coreDown = ""
	k, err := startCore()
	if err != nil {
		c.coreDown = L("ui.core_missing")
		log.Printf("core: %v", err)
		c.changed()
		return
	}
	c.core = k
	k.onNotify = func(method string, params json.RawMessage) { c.post(func() { c.notification(method, params) }) }
	k.onRequest = func(method string, params json.RawMessage, reply func(any)) {
		c.post(func() { c.request(method, params, reply) })
	}
	k.onExit = func(err error) {
		c.post(func() {
			if c.quitting {
				return // quit() finishes quitting
			}
			c.coreDown = L("ui.core_exited", "code", exitCode(err))
			c.snap = nil
		})
	}
	go func() {
		var hello struct {
			Version string `json:"version"`
		}
		err := k.call("hello", map[string]any{"protocol": protocolVersion, "client": "SSM Tunnel"}, &hello)
		c.post(func() {
			if err != nil {
				c.coreDown = err.Error()
				return
			}
			c.coreVersion = hello.Version
			c.refresh()
		})
	}()
}

func exitCode(err error) int {
	if e, ok := err.(interface{ ExitCode() int }); ok {
		return e.ExitCode()
	}
	return 0
}

// refresh fetches the state, then the connection info of every tunnel.
func (c *controller) refresh() {
	if c.demo || c.core == nil {
		return
	}
	go func() {
		var r StateResult
		err := c.core.call("state.get", nil, &r)
		c.post(func() {
			if err != nil {
				if c.snap == nil {
					c.stateErr = err.Error()
				}
				return
			}
			c.stateErr = ""
			old := map[string]TunnelStatus{}
			if c.snap != nil {
				for _, t := range c.snap.Tunnels {
					old[t.ID] = t
				}
			}
			for i, t := range r.State.Tunnels {
				if o, ok := old[t.ID]; ok {
					r.State.Tunnels[i] = c.merge(t, &o)
				}
			}
			c.snap, c.check = &r.State, r.SelfCheck
			c.refreshDetails()
			for _, t := range r.State.Tunnels {
				t := t
				go func() {
					var info ConnectInfo
					if c.core.call("tunnel.info", map[string]any{"id": t.ID}, &info) == nil {
						c.post(func() { c.infos[t.ID] = info })
					}
				}()
			}
		})
	}()
}

// merge picks the newer of two versions of a tunnel's status: updates can arrive out of order, so the higher rev wins.
// A tunnel the user just connected stays "connecting" until the core publishes a newer rev.
func (c *controller) merge(incoming TunnelStatus, old *TunnelStatus) TunnelStatus {
	if p, ok := c.pending[incoming.ID]; ok {
		if incoming.Rev <= p && old != nil {
			return *old
		}
		delete(c.pending, incoming.ID)
	}
	if old != nil && old.Rev > incoming.Rev {
		return *old
	}
	return incoming
}

func (c *controller) notification(method string, params json.RawMessage) {
	switch method {
	case "state.changed":
		var w struct {
			Tunnel   *TunnelStatus `json:"tunnel"`
			Accounts any           `json:"accounts"`
		}
		json.Unmarshal(params, &w)
		if w.Accounts != nil || w.Tunnel == nil {
			c.refresh()
			return
		}
		if c.snap != nil {
			for i := range c.snap.Tunnels {
				if old := c.snap.Tunnels[i]; old.ID == w.Tunnel.ID {
					c.snap.Tunnels[i] = c.merge(*w.Tunnel, &old)
					c.tunnelHint(old, c.snap.Tunnels[i])
				}
			}
			c.refreshDetails()
		}
	case "login.prompt":
		var p LoginPrompt
		if json.Unmarshal(params, &p) == nil && trustedSSOPage(p.URL) {
			c.busy[p.Profile] = L("account.signing_in_code", "code", p.UserCode)
			app.OpenURL(p.URL)
		}
	case "scan.progress":
		var p scanProgress
		if json.Unmarshal(params, &p) == nil && c.scanWin != nil && c.scanWin.profile == p.Profile {
			c.scanWin.progress(p)
		}
	case "notify":
		var e NotifyEvent
		if json.Unmarshal(params, &e) == nil {
			c.present(e)
			c.refresh() // config reloads, expired credentials etc. all affect the menu
		}
	}
}

// request answers the core's requests: only confirm.request, for operations that modify an instance (4.11).
func (c *controller) request(method string, params json.RawMessage, reply func(any)) {
	if method != "confirm.request" {
		reply(map[string]any{})
		return
	}
	var m Msg
	json.Unmarshal(params, &m)
	c.openDialog(dialog{
		title: m.Text(), body: format(lookup("msg."+m.Key+".body", ""), m.argStrings()), ok: format(lookup("msg."+m.Key+".ok", L("button.confirm")), m.argStrings()),
		onOK: func() { reply(map[string]bool{"ok": true}) }, onCancel: func() { reply(map[string]bool{"ok": false}) },
	})
}

// trustedSSOPage is an AWS sign-in page over https (the same rule as auth.TrustedSSOPage in the core).
func trustedSSOPage(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, s := range []string{".amazonaws.com", ".amazonaws.com.cn", ".awsapps.com", ".awsapps.cn", ".amazonaws-us-gov.com", ".signin.aws"} {
		if strings.HasSuffix(host, s) {
			return true
		}
	}
	return false
}

// MARK: actions

// do calls the core in the background and refreshes afterwards; failures go to onErr (a dialog by default).
func (c *controller) do(method string, params map[string]any, onErr func(error)) {
	c.doThen(method, params, nil, onErr)
}

// doThen is do with onOK run after a success.
func (c *controller) doThen(method string, params map[string]any, onOK func(), onErr func(error)) {
	if c.core == nil {
		return
	}
	go func() {
		err := c.core.call(method, params, nil)
		c.post(func() {
			if err == nil && onOK != nil {
				onOK()
			}
			if err != nil {
				if onErr != nil {
					onErr(err)
				} else {
					c.inform(L("alert.failed"), err.Error())
				}
			}
			c.refresh()
		})
	}()
}

// connectAsking connects, asking first for a stopped instance ("Start and Connect") or an offline or unregistered one
// ("Connect Anyway"; PingStatus is cached, so it may be reachable anyway, 4.5).
func (c *controller) connectAsking(t TunnelStatus) {
	switch {
	case t.Instance != nil && t.Instance.State == "stopped":
		c.openDialog(dialog{title: L("start.confirm", "name", t.Name), body: L("start.confirm.body"), ok: L("button.start_and_connect"),
			onOK: func() { c.connect(t, false, true) }})
	case offlineReason(t) != "":
		c.openDialog(dialog{title: L("offline.confirm", "why", offlineReason(t)), body: L("offline.confirm.body"), ok: L("button.connect_anyway"),
			onOK: func() { c.connect(t, true, false) }})
	default:
		c.connect(t, t.State == "no_access", false)
	}
}

// connect shows the tunnel as connecting at once (until the core publishes a newer rev); the outcome is a hint.
func (c *controller) connect(t TunnelStatus, force, start bool) {
	c.watch(t.ID, watchConnect)
	if c.snap != nil {
		for i := range c.snap.Tunnels {
			if s := &c.snap.Tunnels[i]; s.ID == t.ID && !s.Running() {
				c.pending[t.ID] = s.Rev
				s.State, s.Reason, s.LastError = "connecting", "", nil
				// If the core never publishes (it was already running), stop pretending after a while.
				time.AfterFunc(15*time.Second, func() {
					c.post(func() {
						if _, ok := c.pending[t.ID]; ok {
							delete(c.pending, t.ID)
							c.refresh()
						}
					})
				})
			}
		}
	}
	c.do("tunnel.connect", map[string]any{"id": t.ID, "force": force, "startInstance": start}, func(err error) {
		delete(c.pending, t.ID)
		delete(c.watching, t.ID)
		if c.prefs.hintsOn() {
			c.hc.show(hint{key: t.ID, style: hintFailure, title: L("hint.connect_failed", "name", t.Name), detail: err.Error()})
		} else {
			c.inform(L("alert.connect_failed"), err.Error())
		}
	})
}

func (c *controller) disconnect(t TunnelStatus) {
	c.watch(t.ID, watchDisconnect)
	c.do("tunnel.disconnect", map[string]any{"id": t.ID}, nil)
}

// copy puts text on the clipboard; the tray icon shows a check mark for a moment.
func (c *controller) copy(text string) {
	app.SetClipboardText(text)
	c.copied = true
	c.changed()
	time.AfterFunc(1200*time.Millisecond, func() { c.post(func() { c.copied = false }) })
}

// infoText is "Copy All": aligned columns in the UI language (4.10.1).
func infoText(info ConnectInfo) string {
	var b strings.Builder
	b.WriteString(info.Tunnel + " (" + info.Profile + " · " + info.Region + " · " + info.Target + ")\n")
	width := 0
	for _, it := range info.Items {
		width = max(width, displayWidth(L("info."+it.Key)))
	}
	for _, it := range info.Items {
		label := L("info." + it.Key)
		b.WriteString(label + strings.Repeat(" ", width-displayWidth(label)+2) + it.Value + "\n")
	}
	if info.Remark != nil {
		b.WriteString(info.Remark.Text() + "\n")
	}
	return b.String()
}

// displayWidth counts East Asian wide characters as two columns, as a terminal does.
func displayWidth(s string) int {
	n := 0
	for _, r := range s {
		switch {
		case r >= 0x1100 && r <= 0x115F, r >= 0x2E80 && r <= 0xA4CF, r >= 0xAC00 && r <= 0xD7A3, r >= 0xF900 && r <= 0xFAFF,
			r >= 0xFE30 && r <= 0xFE4F, r >= 0xFF00 && r <= 0xFF60, r >= 0xFFE0 && r <= 0xFFE6:
			n += 2
		default:
			n++
		}
	}
	return n
}

func (c *controller) tunnelNamed(name string) (TunnelStatus, bool) {
	if c.snap != nil {
		for _, t := range c.snap.Tunnels {
			if t.Name == name {
				return t, true
			}
		}
	}
	return TunnelStatus{}, false
}

func (c *controller) profileOf(id string) string {
	if c.snap != nil {
		for _, g := range c.snap.Groups {
			for _, t := range g.Tunnels {
				if t == id {
					return g.Profile
				}
			}
		}
	}
	return ""
}

// MARK: tray icon

func (c *controller) updateIcon() {
	if c.tray == nil {
		return
	}
	connected, working := false, len(c.busy) > 0
	if c.snap != nil {
		for _, t := range c.snap.Tunnels {
			connected = connected || t.State == "connected"
			working = working || t.State == "connecting" || t.State == "retrying"
		}
	}
	c.tray.setIcon(trayIconState{connected: connected, working: working && !c.copied, copied: c.copied, down: c.coreDown != "", phase: c.phase})
	if working && !c.working {
		c.working = true
		go c.animate()
	}
	c.working = working
}

// animate moves the working icon's dots while something is in progress.
func (c *controller) animate() {
	for {
		time.Sleep(250 * time.Millisecond)
		done := make(chan bool, 1)
		c.a.Post(func() {
			c.phase++
			c.updateIcon()
			done <- c.working
		})
		if !<-done {
			return
		}
	}
}

func languageName(l string) string {
	return lookup("language."+l, l) // endonyms, the same in every language
}

func (c *controller) setLang(l string) {
	c.lang = l
	c.prefs.Language = l
	savePrefs(c.prefs)
	setLanguage(l)
	c.notifier.setup(notifyTitles()) // the buttons' titles
	c.changed()
}

// MARK: preferences (UI only: the language)

type prefs struct {
	Language string `json:"language"`
	HintsOff bool   `json:"hintsOff,omitempty"` // "Show Operation Hints" is on by default
}

func (p prefs) hintsOn() bool { return !p.HintsOff }

// prefsPath is the UI's own preferences file; SSMT_UI_PREFS overrides it (tests).
func prefsPath() string {
	if p := os.Getenv("SSMT_UI_PREFS"); p != "" {
		return p
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "ssm-tunnel", "viva-ui.json")
}

func loadPrefs() prefs {
	p := prefs{Language: "system"}
	if data, err := os.ReadFile(prefsPath()); err == nil {
		json.Unmarshal(data, &p)
	}
	return p
}

func savePrefs(p prefs) {
	path := prefsPath()
	if path == "" {
		return
	}
	os.MkdirAll(filepath.Dir(path), 0o700)
	data, _ := json.Marshal(p)
	os.WriteFile(path, data, 0o600)
}

// sortedKeys is for deterministic output.
func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
