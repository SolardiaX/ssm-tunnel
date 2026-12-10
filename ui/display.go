package main

import (
	"strings"
	"time"
	"unicode/utf8"
)

// Display rules of the tray UI (design doc 4.4); tools/genmockup mirrors them for the mockup. Icons are
// SF Symbol names and colors are semantic names; the tray backend maps them (tray_darwin.m).

type shown struct {
	icon, iconColor string
	text, textColor string
	dim             bool
}

// stateIcon is the icon of a tunnel's own state.
func stateIcon(state string) (string, string) {
	switch state {
	case "connected":
		return "circle.fill", "green"
	case "connecting", "retrying":
		return "arrow.triangle.2.circlepath", "blue"
	case "idle", "server_idle":
		return "circle.dotted", "yellow"
	case "error":
		return "exclamationmark.triangle.fill", "orange"
	case "no_access":
		return "nosign", "gray"
	}
	return "circle", "secondary"
}

func stateText(t TunnelStatus) string {
	switch t.State {
	case "connected":
		if t.Active == 1 {
			return L("state.connections.one", "count", t.Active)
		}
		if t.Active > 0 {
			return L("state.connections", "count", t.Active)
		}
		return L("state.connected")
	case "connecting":
		if t.Starting {
			return L("state.starting_instance")
		}
		return L("state.connecting")
	case "retrying":
		return L("state.retrying")
	case "idle":
		return L("state.idle")
	case "server_idle":
		return L("state.server_idle")
	case "error":
		return L("state.error")
	case "no_access":
		return L("state.no_access")
	}
	return ""
}

// display is the icon and text of a tunnel row (4.4). A running tunnel shows its own state; otherwise instance problems
// come first: gone > stopped > not registered with SSM > offline > the tunnel's own state (no access, idle, error…).
func display(t TunnelStatus) shown {
	if i := t.Instance; !t.Running() && i != nil {
		switch {
		case i.Gone:
			return shown{"nosign", "tertiary", L("state.instance_gone"), "tertiary", true}
		case i.State == "stopped":
			return shown{"slash.circle", "gray", L("state.instance_stopped"), "secondary", true}
		case i.State == "stopping":
			return shown{"slash.circle", "gray", L("state.instance_stopping"), "secondary", true}
		case i.Registered != nil && !*i.Registered:
			return shown{"exclamationmark.triangle.fill", "orange", L("state.not_registered"), "red", false}
		case i.PingStatus != "" && i.PingStatus != "Online":
			return shown{"slash.circle", "gray", L("state.instance_offline"), "secondary", true}
		}
	}
	icon, color := stateIcon(t.State)
	text := "secondary"
	switch t.State {
	case "connected":
		text = "connectedText"
	case "error":
		text = "orange"
	case "idle", "server_idle":
		text = "idleText"
	}
	return shown{icon, color, stateText(t), text, t.State == "no_access"}
}

// offlineReason is why connecting needs a confirmation first ("Connect Anyway"), or "" (4.5).
func offlineReason(t TunnelStatus) string {
	i := t.Instance
	if i == nil || i.Gone {
		return ""
	}
	switch {
	case i.State == "stopped":
		return L("offline.stopped")
	case i.Registered != nil && !*i.Registered:
		return L("offline.not_registered")
	case i.PingStatus != "" && i.PingStatus != "Online":
		return L("offline.ping", "status", i.PingStatus)
	}
	return ""
}

// expiresIn is "3h left" / "45m left" from an RFC 3339 expiry, or "" when unknown.
func expiresIn(at string) string {
	d, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return ""
	}
	s := time.Until(d)
	switch {
	case s <= 0:
		return L("account.expired")
	case s < time.Hour:
		return L("account.expires_minutes", "n", max(1, int(s.Minutes())))
	}
	return L("account.expires_hours", "n", int(s.Hours()))
}

// regionLabel is "Tokyo · ap-northeast-1"; unknown regions show only the code.
func regionLabel(region string) string {
	if name := lookup("region."+region, ""); name != "" {
		return name + " · " + region
	}
	return region
}

// short cuts long text to one line of at most n characters, preferably at a clause break.
func short(s string, n int) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	for i, c := range r {
		if i > n {
			break
		}
		if i >= 6 && strings.ContainsRune("，。；：（(;:", c) {
			return string(r[:i]) + "…"
		}
	}
	return string(r[:n]) + "…"
}
