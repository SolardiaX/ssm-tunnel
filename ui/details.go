package main

import (
	"regexp"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// The tunnel Details window (4.4): tunnel, instance and account sections plus common actions. A Name tag only ever
// renders as text (4.3).

type detailsWindow struct {
	id         string
	w          *app.Window
	view       DetailsView
	refreshing bool
	err        string
}

// details opens a tunnel's Details window, or brings it forward. It opens from the cache (no AWS calls), then
// refreshes instance info once in the background (the core rate-limits it).
func (c *controller) details(t TunnelStatus) {
	if d := c.detailWins[t.ID]; d != nil {
		d.w.Show()
		return
	}
	callThen(c, "tunnel.details", map[string]any{"id": t.ID, "refresh": false}, func(v DetailsView, err error) {
		if err != nil {
			c.inform(L("alert.details_failed"), err.Error())
			return
		}
		if d := c.openDetails(v); d != nil {
			c.loadDetails(d, true)
		}
	})
}

func (c *controller) loadDetails(d *detailsWindow, refresh bool) {
	if refresh {
		d.refreshing = true
	}
	callThen(c, "tunnel.details", map[string]any{"id": d.id, "refresh": refresh}, func(v DetailsView, err error) {
		if refresh {
			d.refreshing = false
		}
		switch {
		case err == nil:
			d.view, d.err = v, ""
		case needsLogin(err):
			d.err = L("details.needs_sign_in")
		default:
			d.err = L("details.refresh_failed", "error", short(err.Error(), 80))
		}
	})
}

// refreshDetails updates open Details windows after a state change (cache only, no AWS calls).
func (c *controller) refreshDetails() {
	for _, d := range c.detailWins {
		c.loadDetails(d, false)
	}
}

var (
	regionRE   = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]+$`)
	instanceRE = regexp.MustCompile(`^i-[0-9a-f]{8,17}$`)
)

// consoleURL is the instance's page in the EC2 console: a fixed-format link that doesn't go through the core and
// carries no credentials; whether it opens depends on the user's own console sign-in in the browser.
func consoleURL(region, instance string) string {
	if !regionRE.MatchString(region) || !instanceRE.MatchString(instance) {
		return ""
	}
	host := region + ".console.aws.amazon.com"
	switch {
	case strings.HasPrefix(region, "cn-"):
		host = region + ".console.amazonaws.cn"
	case strings.HasPrefix(region, "us-gov-"):
		host = "console.amazonaws-us-gov.com"
	}
	return "https://" + host + "/ec2/home?region=" + region + "#InstanceDetails:instanceId=" + instance
}

// semantic maps the menu's color names to the theme.
func semantic(th *gfx.Theme, name string) *gfx.Color {
	var col gfx.Color
	switch name {
	case "green", "connectedText":
		col = th.Success
	case "orange", "yellow", "idleText":
		col = th.WarningColor()
	case "red":
		col = th.Danger
	case "blue":
		col = th.Primary
	case "secondary", "tertiary", "gray":
		col = th.MutedForeground
	default:
		return nil
	}
	return &col
}

func (c *controller) detailsPage(cx ui.C, d *detailsWindow) {
	v := d.view
	t := v.Tunnel
	// The tunnel's live state comes from the menu's snapshot when it is newer.
	if c.snap != nil {
		for _, s := range c.snap.Tunnels {
			if s.ID == t.ID && s.Rev >= t.Rev {
				t = s
			}
		}
	}
	th := cx.Theme()
	running := t.Running()
	s := display(t)
	ui.Column(cx).Fill().Pad(20).Gap(14).Children(func() {
		// Header: name, kind and address, state.
		ui.Row(cx).FillWidth().Gap(10).Items(ui.Center).Children(func() {
			if col := semantic(th, s.iconColor); col != nil {
				icon(cx, s.icon, 13, *col)
			} else {
				icon(cx, s.icon, 13, th.MutedForeground)
			}
			ui.Column(cx).Grow(1).Gap(2).Children(func() {
				ui.Text(cx, t.Name).FontSize(15).Bold()
				ui.Text(cx, strings.ToUpper(v.Kind)+" · 127.0.0.1:"+itoa(t.LocalPort)).FontSize(12).Mono().Muted()
			})
			state := s.text
			if state == "" {
				state = L("state.disconnected")
			}
			st := ui.Text(cx, state).FontSize(12)
			if col := semantic(th, s.textColor); col != nil {
				st.Color(*col)
			}
		})
		ui.Scroll(cx).FillWidth().Grow(1).Children(func() {
			ui.Column(cx).FillWidth().Gap(14).Children(func() {
				section(cx, L("details.section.tunnel"), func() { c.detailsTunnel(cx, v, t) })
				section(cx, L("details.section.instance"), func() { c.detailsInstance(cx, v, t) })
				section(cx, L("details.section.account"), func() {
					c.kvRow(cx, kv{label: L("details.profile"), value: v.Profile, mono: true})
					c.kvRow(cx, kv{label: L("details.region"), value: regionLabel(v.Region)})
					if v.AccountID != "" {
						c.kvRow(cx, kv{label: L("details.account_id"), value: v.AccountID, mono: true, copy: true})
					} else {
						c.kvRow(cx, kv{label: L("details.account_id"), value: L("details.account_id.after_sign_in"), color: &th.MutedForeground})
					}
				})
			})
		})
		// Footer: when it was checked, refresh; connect, copy, forget the host key, the console.
		ui.Row(cx).FillWidth().Gap(6).Children(func() {
			if d.refreshing {
				ui.Spinner(cx).Size(14, 14)
			}
			if d.err != "" {
				ui.Wrap(cx, d.err).FontSize(11).Color(th.WarningColor()).Grow(1).MaxLines(2)
			} else {
				when := L("details.never_checked")
				if a := ago(v.CheckedAt); a != "" {
					when = L("details.checked_at", "when", a)
				}
				ui.Text(cx, when).FontSize(11).Muted().Grow(1)
			}
			if !d.refreshing && button(cx, L("button.refresh")).Secondary().Clicked() {
				c.later(func() { c.loadDetails(d, true) })
			}
		})
		ui.Row(cx).FillWidth().Gap(8).Children(func() {
			if v.Instance == nil || !v.Instance.Gone || running {
				label := L("tunnel.connect")
				if running {
					label = L("tunnel.disconnect")
				}
				if button(cx, label).Clicked() {
					c.later(func() {
						if running {
							c.disconnect(t)
						} else {
							c.connectAsking(t)
						}
					})
				}
			}
			if button(cx, L("details.copy_info")).Secondary().Clicked() {
				c.later(func() {
					if info, ok := c.infos[d.id]; ok {
						c.copy(infoText(info))
					}
				})
			}
			if button(cx, L("tunnel.edit")).Secondary().Clicked() {
				c.later(func() { c.editTunnel(t) })
			}
			if v.Kind == "ssh" && button(cx, L("details.forget_host_key")).Secondary().Clicked() {
				c.later(func() { c.forgetHostKey(t) })
			}
			ui.Column(cx).Grow(1)
			if u := consoleURL(v.Region, v.Target); u != "" && consoleLink(cx) {
				c.later(func() { app.OpenURL(u) })
			}
		})
	})
}

func (c *controller) detailsTunnel(cx ui.C, v DetailsView, t TunnelStatus) {
	th := cx.Theme()
	c.kvRow(cx, kv{label: L("details.local_address"), value: "127.0.0.1:" + itoa(t.LocalPort), mono: true, copy: true})
	c.kvRow(cx, kv{label: L("details.remote_port"), value: itoa(v.RemotePort), mono: true})
	if v.OSUser != "" {
		label := L("details.os_user")
		if v.Kind == "rdp" {
			label = L("details.rdp_user")
		}
		c.kvRow(cx, kv{label: label, value: v.OSUser, mono: true, copy: true})
	}
	idle := L("details.idle.never")
	if v.IdleTimeoutSeconds > 0 {
		idle = L("details.idle.after", "duration", duration(v.IdleTimeoutSeconds))
	}
	c.kvRow(cx, kv{label: L("details.idle"), value: idle})
	if k := ago(t.LastKeyPush); k != "" {
		c.kvRow(cx, kv{label: L("details.last_key_push"), value: k})
	}
	if t.Reason != "" {
		c.kvRow(cx, kv{label: L("details.end_reason"), value: L("msg.reason." + t.Reason)})
	}
	if t.LastError != nil {
		c.kvRow(cx, kv{label: L("details.last_error"), value: t.LastError.Full(), color: semantic(th, "orange")})
	}
}

func (c *controller) detailsInstance(cx ui.C, v DetailsView, t TunnelStatus) {
	th := cx.Theme()
	c.kvRow(cx, kv{label: L("details.instance_id"), value: v.Target, mono: true, copy: true})
	if dt := v.Detail; dt != nil {
		// Skipped when it equals the tunnel name (discovery names tunnels after the Name tag by default).
		if dt.Name != "" && dt.Name != t.Name {
			c.kvRow(cx, kv{label: L("details.name_tag"), value: dt.Name, note: L("details.name_tag.note")})
		}
		if dt.InstanceType != "" {
			c.kvRow(cx, kv{label: L("details.instance_type"), value: strings.Trim(dt.InstanceType+" · "+dt.Architecture, " ·")})
		}
	}
	if i := v.Instance; i != nil {
		switch {
		case i.Gone:
			c.kvRow(cx, kv{label: L("details.ec2_state"), value: L("state.instance_gone"), color: &th.MutedForeground})
		case i.State != "":
			col := &th.MutedForeground
			if i.State == "running" {
				col = &th.Success
			}
			c.kvRow(cx, kv{label: L("details.ec2_state"), value: i.State, color: col})
		}
		platform := strings.TrimSpace(i.Platform)
		if platform == "" && v.Detail != nil {
			platform = v.Detail.PlatformDetails
		}
		if platform != "" {
			c.kvRow(cx, kv{label: L("details.platform"), value: platform})
		}
	}
	if dt := v.Detail; dt != nil {
		if dt.PrivateIP != "" {
			c.kvRow(cx, kv{label: L("details.private_ip"), value: dt.PrivateIP, mono: true, copy: true})
		}
		if dt.PublicIP != "" {
			c.kvRow(cx, kv{label: L("details.public_ip"), value: dt.PublicIP, mono: true, copy: true})
		}
		if dt.AvailabilityZone != "" {
			c.kvRow(cx, kv{label: L("details.az"), value: dt.AvailabilityZone, mono: true})
		}
		if l := absolute(dt.LaunchTime); l != "" {
			c.kvRow(cx, kv{label: L("details.launch_time"), value: l})
		}
		if dt.IAMInstanceProfile != "" {
			c.kvRow(cx, kv{label: L("details.instance_profile"), value: dt.IAMInstanceProfile, mono: true})
		}
	}
	i := v.Instance
	switch {
	case i == nil:
		ui.Text(cx, L("details.not_queried")).FontSize(11).Muted()
	case i.Registered != nil && *i.Registered:
		ping := i.PingStatus
		if ping == "" {
			ping = "?"
		}
		if i.AgentVersion != "" {
			ping += " · agent " + i.AgentVersion
		}
		col := th.WarningColor()
		if i.PingStatus == "Online" {
			col = th.Success
		}
		note := ""
		if i.OldAgent {
			note = L("tunnel.old_agent")
		}
		c.kvRow(cx, kv{label: "SSM", value: ping, color: &col, note: note})
		if v.Detail != nil {
			if p := ago(v.Detail.LastPing); p != "" {
				c.kvRow(cx, kv{label: L("details.last_ping"), value: p})
			}
		}
	case !i.Gone:
		c.kvRow(cx, kv{label: "SSM", value: L("details.ssm.not_registered"), color: &th.Danger, note: L("details.ssm.not_registered.note")})
	}
}

// openDetails opens the window for v (nil when it is already open or can't open).
func (c *controller) openDetails(v DetailsView) *detailsWindow {
	id := v.Tunnel.ID
	if c.detailWins[id] != nil {
		return nil // opened twice quickly
	}
	d := &detailsWindow{id: id, view: v}
	d.w = c.openWindow(L("details.title", "name", v.Tunnel.Name), 480, 660, func(cx ui.C) { c.detailsPage(cx, d) },
		func() { delete(c.detailWins, id) })
	if d.w == nil {
		return nil
	}
	c.detailWins[id] = d
	return d
}

// consoleLink is "AWS Console" with the arrow.up.forward.square symbol, as a link.
func consoleLink(cx ui.C) bool {
	cx = cx.Part("console")
	th := cx.Theme()
	return ui.Button(cx, L("details.console")).Ghost().PadX(4).Children(func() {
		ui.Row(cx).Gap(4).Items(ui.Center).Children(func() {
			if !icon(cx, "arrow.up.forward.square", 12, th.Primary) {
				ui.Text(cx, "↗").Color(th.Primary)
			}
			ui.Text(cx, L("details.console")).Color(th.Primary)
		})
	}).Clicked()
}
