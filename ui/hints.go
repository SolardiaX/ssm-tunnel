package main

import (
	"encoding/json"
	"time"
)

// Operation hints (4.4): a small panel under the tray icon that answers what the user
// just did ("web-1 connected", "Could not connect db-1"). It never takes focus and goes away on its own. Background
// events are system notifications instead, because a hint is gone before anyone who stepped away sees it; only when
// system notifications are unavailable do they fall back to hints, which then stay until dismissed. This decides
// what shows and when; the platform draws it (hint_darwin.m).

type hintStyle string

const (
	hintSuccess hintStyle = "success"
	hintInfo    hintStyle = "info"
	hintFailure hintStyle = "failure"
)

type hintAction struct {
	title string
	run   func()
}

type hint struct {
	key        string // hints with the same key replace each other in place ("Starting…" becomes "Connected")
	style      hintStyle
	title      string
	detail     string
	actions    []hintAction
	inProgress bool   // a spinner; stays until replaced (waiting for an instance to start)
	sticky     bool   // a background event shown because notifications are unavailable: stays, and queues
	onClick    func() // a click on the hint itself (a connect failure opens Details)
}

// hintView draws hints on a platform.
type hintView interface {
	show(json []byte)
	hide()
}

type hintCenter struct {
	c        *controller
	view     hintView
	current  *hint
	waiting  *hint // the latest hint that arrived while the menu was open
	queue    []hint
	timerGen int // a timer only closes the hint it was armed for
	hovering bool
}

// show presents h, or keeps it until the menu closes: the menu shows the state itself, and a panel over it would be
// in the way.
func (hc *hintCenter) show(h hint) {
	if hc.c.menuOpen {
		if h.sticky {
			hc.queue = append(hc.queue, h)
		} else {
			hc.waiting = &h
		}
		return
	}
	if cur := hc.current; cur != nil && cur.sticky && cur.key != h.key {
		// Never push a sticky hint away; ordinary ones replace it only for the same subject.
		if h.sticky {
			hc.queue = append(hc.queue, h)
			hc.render()
		} else {
			hc.queue = append([]hint{*cur}, hc.queue...)
			hc.present(h)
		}
		return
	}
	hc.present(h)
}

// menuClosed shows what arrived while the menu was open.
func (hc *hintCenter) menuClosed() {
	if w := hc.waiting; w != nil {
		hc.waiting = nil
		hc.show(*w)
	} else if hc.current == nil && len(hc.queue) > 0 {
		next := hc.queue[0]
		hc.queue = hc.queue[1:]
		hc.present(next)
	}
}

func (hc *hintCenter) dismiss(key string) {
	if hc.current != nil && hc.current.key == key {
		hc.close()
	}
	kept := hc.queue[:0]
	for _, h := range hc.queue {
		if h.key != key {
			kept = append(kept, h)
		}
	}
	hc.queue = kept
}

func (hc *hintCenter) present(h hint) {
	hc.current = &h
	hc.render()
	hc.arm()
}

// render draws the current hint (again, e.g. when the queue behind it grew).
func (hc *hintCenter) render() {
	h := hc.current
	if h == nil || hc.view == nil {
		return
	}
	titles := []string{} // [] in JSON, not null
	for _, a := range h.actions {
		titles = append(titles, a.title)
	}
	more := ""
	if len(hc.queue) > 0 {
		more = L("hint.more", "count", len(hc.queue))
	}
	data, _ := json.Marshal(map[string]any{
		"style": h.style, "title": h.title, "detail": h.detail, "actions": titles, "more": more,
		"closable": h.sticky || h.style == hintFailure, "closeLabel": L("button.close"), "progress": h.inProgress, "clickable": h.onClick != nil,
	})
	hc.view.show(data)
}

// arm closes the hint after success 2.5 s, info 4 s, failure 8 s; not while the pointer is over it. Sticky and
// in-progress hints stay.
func (hc *hintCenter) arm() {
	hc.timerGen++
	h := hc.current
	if h == nil || h.sticky || h.inProgress || hc.hovering {
		return
	}
	d := 2500 * time.Millisecond
	switch h.style {
	case hintFailure:
		d = 8 * time.Second
	case hintInfo:
		d = 4 * time.Second
	}
	gen := hc.timerGen
	time.AfterFunc(d, func() {
		hc.c.a.Post(func() {
			if hc.timerGen == gen {
				hc.close()
			}
		})
	})
}

func (hc *hintCenter) close() {
	hc.timerGen++
	hc.current, hc.hovering = nil, false
	if len(hc.queue) > 0 {
		next := hc.queue[0]
		hc.queue = hc.queue[1:]
		hc.present(next)
		return
	}
	if hc.view != nil {
		hc.view.hide()
	}
}

// action is a click on the hint's button i, on its close button (-1), or on the hint itself (-2).
func (hc *hintCenter) action(i int) {
	h := hc.current
	if h == nil {
		return
	}
	hc.close()
	if i >= 0 && i < len(h.actions) {
		h.actions[i].run()
		hc.c.changed()
	} else if i == -2 && h.onClick != nil {
		h.onClick()
		hc.c.changed()
	}
}

func (hc *hintCenter) hover(on bool) {
	hc.hovering = on
	if on {
		hc.timerGen++ // pause
	} else {
		hc.arm()
	}
}

// MARK: what the user just did

type watchOp int

const (
	watchConnect watchOp = iota + 1
	watchDisconnect
)

type watched struct {
	op    watchOp
	since time.Time
}

// watch marks a tunnel whose connect or disconnect the user just started: its outcome becomes a hint instead of a
// system notification. Cleared on the outcome, or after 10 minutes (an instance start takes at most 5).
func (c *controller) watch(id string, op watchOp) {
	since := time.Now()
	c.watching[id] = watched{op, since}
	time.AfterFunc(10*time.Minute, func() {
		c.a.Post(func() {
			if w, ok := c.watching[id]; ok && w.since == since {
				delete(c.watching, id)
			}
		})
	})
}

// feedback is a hint for something the user just did; nothing when hints are off.
func (c *controller) feedback(key string, style hintStyle, title, detail string) {
	if c.prefs.hintsOn() {
		c.hc.show(hint{key: key, style: style, title: title, detail: detail})
	}
}

// tunnelHint is the outcome of a connect or disconnect the user started, from the tunnel's state changes. Failures
// come as a notify event right after the state (with the reason and a suggested action), so they are handled in
// present; the state only covers a failure that brings no event.
func (c *controller) tunnelHint(old, t TunnelStatus) {
	w, ok := c.watching[t.ID]
	if !ok {
		return
	}
	running := t.State == "connecting" || t.State == "retrying"
	switch {
	case w.op == watchConnect && t.Starting && !old.Starting:
		if c.prefs.hintsOn() {
			c.hc.show(hint{key: t.ID, style: hintInfo, title: L("hint.starting", "name", t.Name), detail: L("hint.starting.detail"), inProgress: true})
		}
	case w.op == watchConnect && t.State == "connected":
		delete(c.watching, t.ID)
		local := "127.0.0.1:" + itoa(t.LocalPort)
		detail := local
		if t.RemotePort > 0 {
			detail = L("tunnel.tip_mapping", "local", local, "remote", itoa(t.RemotePort))
		}
		c.feedback(t.ID, hintSuccess, L("hint.connected", "name", t.Name), detail)
	case w.op == watchConnect && !running:
		// Ended without connecting. Give the notify event a moment to arrive and take over.
		time.AfterFunc(500*time.Millisecond, func() {
			c.a.Post(func() {
				if cur, ok := c.watching[t.ID]; !ok || cur.since != w.since {
					return
				}
				delete(c.watching, t.ID)
				if t.LastError != nil {
					c.feedback(t.ID, hintFailure, L("hint.connect_failed", "name", t.Name), t.LastError.Full())
				} else {
					c.hc.dismiss(t.ID) // canceled while waiting for the instance
				}
			})
		})
	case w.op == watchDisconnect && !running && t.State != "connected":
		delete(c.watching, t.ID)
		c.feedback(t.ID, hintSuccess, L("hint.disconnected", "name", t.Name), "")
	}
}

// present shows a notify event from the core. The failure of a connect the user just started is a hint, not a
// notification (they are looking at it); everything else is a system notification, or a sticky hint when those are
// unavailable.
func (c *controller) present(e NotifyEvent) {
	m := e.Msg()
	t, found := c.tunnelNamed(e.Tunnel)
	failure := e.Level == "error" || e.Action == "force-connect" || e.Action == "start-connect" || e.Action == "login"
	if w, ok := c.watching[t.ID]; found && ok && failure && w.op == watchConnect && c.prefs.hintsOn() {
		delete(c.watching, t.ID)
		c.hc.show(hint{key: t.ID, style: hintFailure, title: L("hint.connect_failed", "name", t.Name), detail: m.Full(), actions: c.hintActions(e),
			onClick: func() { c.details(t) }})
		return
	}
	title := m.Text()
	if e.Tunnel != "" {
		title += " · " + e.Tunnel
	}
	c.notifier.post(e, title, m.Detail(), func() {
		style := hintFailure
		if e.Level == "info" {
			style = hintInfo
		}
		c.hc.show(hint{key: "notify." + itoa(c.nextHint()), style: style, title: title, detail: m.Detail(),
			actions: c.hintActions(e), sticky: true})
	})
}

var notifyActionTitles = map[string]string{
	"login": "notify.action.login", "force-connect": "notify.action.force_connect",
	"start-connect": "notify.action.start_connect", "edit-config": "notify.action.edit_config",
}

// hintActions is a notification's button, as a hint button.
func (c *controller) hintActions(e NotifyEvent) []hintAction {
	key, ok := notifyActionTitles[e.Action]
	if !ok {
		return nil
	}
	return []hintAction{{L(key), func() { c.notificationAction(e.Action, e.Tunnel, e.Profile) }}}
}

// notificationAction is a click on a notification's (or a hint's) button.
func (c *controller) notificationAction(action, tunnel, profile string) {
	t, found := c.tunnelNamed(tunnel)
	switch action {
	case "login":
		// Sign-in notifications carry the profile; tunnel ones are resolved through the tunnel's group.
		if profile == "" && found {
			profile = c.profileOf(t.ID)
		}
		if profile != "" {
			c.login(profile, true, false)
		}
	case "force-connect":
		if found {
			c.connect(t, true, false)
		}
	case "start-connect":
		// The button is not the confirmation: starting an instance is confirmed in a dialog (4.5).
		if found {
			c.connectAsking(t)
		}
	case "edit-config":
		c.editConfig()
	}
}

// notifyTitles is the notification buttons' titles in the UI language.
func notifyTitles() map[string]string {
	out := map[string]string{}
	for a, key := range notifyActionTitles {
		out[a] = L(key)
	}
	return out
}

func (c *controller) nextHint() int {
	c.hintSeq++
	return c.hintSeq
}

// notifier posts system notifications with the event's action as a button (4.4).
type notifier interface {
	// setup asks for permission and registers the buttons' titles; again when the language changes.
	setup(titles map[string]string)
	// post shows a notification, or calls fallback when notifications are unavailable.
	post(e NotifyEvent, title, body string, fallback func())
	// check updates available (Settings shows a note when notifications are off).
	check()
}
