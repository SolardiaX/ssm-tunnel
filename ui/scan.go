package main

import (
	"sort"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

// Refresh Instances (4.3): the window opens right away with progress (the core pushes scan.progress), then shows
// the instances found. Applying only appends the selected new instances and never changes existing tunnels; tunnels
// whose instance is gone can be removed, never preselected. Name tags are only display names and always appear next
// to the instance ID.

type scanWindow struct {
	profile  string
	w        *app.Window
	closed   bool
	progKey  string // the progress text as a key plus args, so it follows a language change
	progArgs []any
	result   *ScanView
	failed   string
	selected map[string]bool // instance IDs to add
	remove   map[string]bool // tunnel IDs to remove
}

func (s *scanWindow) progress(p scanProgress) {
	if s.result != nil || s.failed != "" {
		return
	}
	switch {
	case p.Stage == "auth":
		s.progKey, s.progArgs = "scan.progress.auth", nil
	case p.Stage == "regions":
		s.progKey, s.progArgs = "scan.progress.regions", nil
	case p.Total == 0:
		s.progKey, s.progArgs = "scan.progress.scanning", nil
	case p.Region != "":
		s.progKey, s.progArgs = "scan.progress.region_done", []any{"done", p.Done, "total", p.Total, "region", p.Region}
	default:
		s.progKey, s.progArgs = "scan.progress.count", []any{"done", p.Done, "total", p.Total}
	}
}

// scan runs discovery for profile in a new window, or again in the open one ("Scan All Regions").
func (c *controller) scan(profile string, allRegions bool) {
	s := c.scanWin
	if s == nil || s.closed || s.profile != profile || !allRegions {
		if s != nil && !s.closed {
			s.w.Close()
		}
		s = &scanWindow{profile: profile, progKey: "scan.progress.auth"}
		s.w = c.openWindow(L("scan.title", "profile", profile), 980, 480, func(cx ui.C) { c.scanPage(cx, s) }, func() {
			s.closed = true
		})
		if s.w == nil {
			return
		}
		c.scanWin = s
	} else {
		s.result, s.failed, s.progKey, s.progArgs = nil, "", "scan.progress.regions", nil
	}
	c.busy[profile] = L("account.scanning")
	callThen(c, "discovery.scan", map[string]any{"profile": profile, "allRegions": allRegions}, func(v ScanView, err error) {
		delete(c.busy, profile)
		if s.closed {
			return // the user closed the window: drop the result
		}
		switch {
		case err == nil:
			s.result = &v
			s.selected, s.remove = map[string]bool{}, map[string]bool{}
			for _, cand := range v.Candidates {
				if cand.Writable {
					s.selected[cand.InstanceID] = true
				}
			}
		case needsLogin(err):
			// Invalid or expired credentials: offer to sign in, then continue scanning.
			s.w.Close()
			c.openDialog(dialog{title: L("alert.needs_sign_in", "profile", profile), body: L("alert.needs_sign_in.body", "profile", profile),
				ok: L("button.sign_in"), onOK: func() { c.login(profile, false, true) }})
		default:
			s.failed = err.Error()
		}
	})
}

// applyScan adds the selected instances, then removes the selected gone tunnels. Removing is confirmed on its own
// (it is destructive); declining it still adds the selected instances.
func (c *controller) applyScan(s *scanWindow) {
	v := *s.result
	var ids []string
	for _, cand := range v.Candidates {
		if s.selected[cand.InstanceID] && cand.Writable {
			ids = append(ids, cand.InstanceID)
		}
	}
	var gone []GoneTunnel
	for _, g := range v.GoneTunnels {
		if s.remove[g.ID] {
			gone = append(gone, g)
		}
	}
	s.w.Close()
	proceed := func(doRemove bool) {
		thenRemove := func() {
			if doRemove {
				gids := make([]string, len(gone))
				for i, g := range gone {
					gids[i] = g.ID
				}
				c.removeTunnels(gids)
			} else {
				c.refresh()
			}
		}
		if len(ids) == 0 {
			thenRemove()
			return
		}
		// Add first: the scan's plan (names, ports) was computed against the config as it was.
		callThen(c, "discovery.apply", map[string]any{"scanId": v.ScanID, "instanceIds": ids}, func(r struct {
			Written int `json:"written"`
		}, err error) {
			if err != nil {
				c.inform(L("alert.write_failed"), err.Error())
			} else if r.Written > 0 {
				key := "hint.added"
				if r.Written == 1 {
					key = "hint.added.one"
				}
				c.feedback("scan", hintSuccess, L(key, "count", r.Written, "profile", v.Profile), "")
			}
			thenRemove()
		})
	}
	if len(gone) == 0 {
		proceed(false)
		return
	}
	names := make([]string, len(gone))
	for i, g := range gone {
		names[i] = g.Name
	}
	c.confirmRemove(names, func() { proceed(true) }, func() { proceed(false) })
}

func (c *controller) scanPage(cx ui.C, s *scanWindow) {
	th := cx.Theme()
	switch {
	case s.failed != "":
		ui.Column(cx).Fill().Pad(40).Gap(14).Center().Children(func() {
			if !icon(cx, "exclamationmark.triangle.fill", 30, th.WarningColor()) {
				ui.Text(cx, "⚠").FontSize(28).Color(th.WarningColor())
			}
			ui.Text(cx, L("scan.failed")).FontSize(14).Bold()
			ui.Wrap(cx, s.failed).FontSize(12).Muted().TextCenter().MaxWidth(700)
			if button(cx, L("button.close")).AutoFocus().Clicked() {
				c.later(s.w.Close)
			}
		})
		return
	case s.result == nil:
		ui.Column(cx).Fill().Gap(14).Center().Children(func() {
			ui.Spinner(cx).Size(24, 24)
			ui.Text(cx, L(s.progKey, s.progArgs...)).Muted()
			if button(cx, L("button.cancel")).Secondary().Clicked() {
				c.later(s.w.Close)
			}
		})
		return
	}
	v := s.result
	ui.Column(cx).Fill().Pad(20).Gap(10).Children(func() {
		writable := 0
		for _, cand := range v.Candidates {
			if cand.Writable {
				writable++
			}
		}
		header := "scan.header"
		if v.AllRegions {
			header = "scan.header.all"
		}
		ui.Wrap(cx, L(header, "regions", strings.Join(v.Regions, L("list.separator")), "count", len(v.Regions), "found", len(v.Candidates), "new", writable)).FontSize(14).Bold()
		if v.RegionNote != nil {
			ui.Wrap(cx, v.RegionNote.Full()).FontSize(12).Color(th.WarningColor())
		}
		if len(v.Skipped) > 0 {
			ui.Wrap(cx, L("scan.skipped", "count", len(v.Skipped), "regions", strings.Join(v.Skipped, L("list.separator")))).FontSize(12).Muted()
		}
		for _, r := range sortedMsgKeys(v.Failed) {
			ui.Wrap(cx.Key(r), L("scan.region_failed", "region", r, "error", v.Failed[r].Full())).FontSize(12).Color(th.Danger)
		}
		ui.Wrap(cx, L("scan.explain")).FontSize(12).Muted()
		if len(v.NewRegions) > 0 {
			ui.Wrap(cx, L("scan.new_regions", "regions", strings.Join(v.NewRegions, L("list.separator")), "profile", v.Profile)).FontSize(12).Muted()
		}
		ui.Scroll(cx).FillWidth().Grow(1).MinHeight(160).Children(func() {
			ui.Column(cx).FillWidth().Gap(2).Children(func() {
				c.scanTable(cx, s)
				var notes []string
				for _, cand := range v.Candidates {
					if !cand.Writable {
						continue
					}
					name := cand.Name
					if name == "" {
						name = cand.InstanceID
					}
					for _, n := range cand.Notes {
						notes = append(notes, name+L("detail.separator")+n.Full())
					}
				}
				for i, n := range notes {
					ui.Wrap(cx.KeyInt(i), n).FontSize(11).Muted()
				}
				if len(v.GoneTunnels) > 0 {
					ui.Divider(cx).MarginY(6)
					ui.Text(cx, L("scan.gone.header", "count", len(v.GoneTunnels))).FontSize(12)
					for _, g := range v.GoneTunnels {
						on := s.remove[g.ID]
						label := g.Name + "   " + g.Target + " · " + g.Region + " · :" + itoa(g.LocalPort)
						if ui.Checkbox(cx.Key("gone-"+g.ID), &on, label).FontSize(12).Changed() {
							s.remove[g.ID] = on
						}
					}
				}
			})
		})
		ui.Wrap(cx, L("scan.account_level")).FontSize(11).Muted()
		ui.Row(cx).FillWidth().Gap(8).Children(func() {
			if !v.AllRegions && button(cx, L("scan.scan_all")).Secondary().Clicked() {
				// With regions in the config only those are scanned; this finds instances in other regions (4.3).
				c.later(func() { c.scan(s.profile, true) })
			}
			ui.Column(cx).Grow(1)
			if button(cx, L("button.cancel")).Secondary().Clicked() {
				c.later(s.w.Close)
			}
			add, rm := count(s.selected), count(s.remove)
			label := L("scan.add", "count", add)
			switch {
			case rm > 0 && add == 0:
				label = L("scan.remove", "count", rm)
			case rm > 0:
				label = L("scan.apply_both", "add", add, "remove", rm)
			case add == 1:
				label = L("scan.add.one", "count", add)
			}
			if add+rm > 0 {
				if button(cx, label).AutoFocus().Clicked() {
					c.later(func() { c.applyScan(s) })
				}
			} else {
				button(cx, label).Disabled(true)
			}
		})
	})
}

func count(m map[string]bool) int {
	n := 0
	for _, v := range m {
		if v {
			n++
		}
	}
	return n
}

// scanTable is the list of instances found, one checkbox row each; existing and unusable ones can't be chosen.
func (c *controller) scanTable(cx ui.C, s *scanWindow) {
	th := cx.Theme()
	widths := []float32{180, 170, 110, 90, 110, 70}
	titles := []string{L("scan.col.name"), L("scan.col.instance_id"), L("scan.col.region"), L("scan.col.platform"),
		L("scan.col.port_user"), L("scan.col.local_port"), L("scan.col.status")}
	ui.Row(cx).FillWidth().Gap(8).PadY(4).PadX(4).Children(func() {
		ui.Column(cx).Width(checkboxWidth).Shrink(0)
		for i, t := range titles {
			b := ui.Text(cx.KeyInt(i), t).FontSize(11).Bold().Muted().Ellipsis()
			if i < len(widths) {
				b.Width(widths[i]).Shrink(0)
			} else {
				b.Grow(1)
			}
		}
	})
	ui.Divider(cx)
	cands := append([]Candidate(nil), s.result.Candidates...)
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].Writable && !cands[j].Writable })
	for i, cand := range cands {
		cand := cand
		stripe := i%2 == 1 // alternating rows, as a macOS table
		rc := cx.Key(cand.InstanceID)
		name := cand.Name
		if name == "" {
			name = cand.Label
		}
		if name == "" {
			name = "—"
		}
		portUser := "—"
		if cand.RemotePort > 0 {
			portUser = itoa(cand.RemotePort)
			if cand.OSUser != "" {
				portUser += " · " + cand.OSUser
			}
		}
		local := "—"
		if cand.LocalPort > 0 {
			local = itoa(cand.LocalPort)
		}
		status, col := scanStatus(cand)
		row := ui.Row(rc).FillWidth().Gap(8).PadY(4).PadX(4).Radius(4).Items(ui.Center)
		if stripe {
			row = row.Background(th.Muted)
		}
		row.Children(func() {
			on := s.selected[cand.InstanceID]
			box := ui.Checkbox(rc, &on, "").Label(name).Size(14, 14).MarginRight(checkboxWidth - 14).Shrink(0)
			if !cand.Writable {
				box.Disabled(true)
			} else if box.Changed() {
				s.selected[cand.InstanceID] = on
			}
			ui.Text(rc, name).FontSize(12).Width(widths[0]).Shrink(0).Ellipsis()
			ui.Text(rc, cand.InstanceID).FontSize(12).Mono().Width(widths[1]).Shrink(0).Ellipsis()
			ui.Text(rc, cand.Region).FontSize(12).Width(widths[2]).Shrink(0).Ellipsis()
			ui.Text(rc, cand.Platform).FontSize(12).Width(widths[3]).Shrink(0).Ellipsis()
			ui.Text(rc, portUser).FontSize(12).Width(widths[4]).Shrink(0).Ellipsis()
			ui.Text(rc, local).FontSize(12).Mono().Width(widths[5]).Shrink(0)
			st := ui.Text(rc, status).FontSize(12).Grow(1).Ellipsis()
			if c := semantic(th, col); c != nil {
				st.Color(*c)
			}
		})
	}
}

func scanStatus(c Candidate) (string, string) {
	if c.Existing != "" {
		return L("scan.existing", "where", c.Existing), "secondary"
	}
	note := ""
	if len(c.Notes) > 0 {
		note = c.Notes[0].Text()
	}
	if !c.Writable {
		return note, "red"
	}
	// A stopped instance has no PingStatus: show its note ("Stopped: ...") instead.
	text := c.PingStatus
	if text == "" {
		text = note
	}
	if c.PingStatus == "Online" {
		return text, "green"
	}
	return text, "secondary"
}

const checkboxWidth = 24
