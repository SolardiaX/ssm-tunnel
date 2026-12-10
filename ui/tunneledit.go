package main

import (
	"strconv"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

// Editing one tunnel and adding port mappings (4.1, "Editing from the app"; 4.3, "Port mappings"). Both go through
// the core: config.update for the tunnel's settings, tunnel.add for a new mapping.

type tunnelEditor struct {
	w       *app.Window
	id      string
	profile string
	view    *ConfigView
	tunnel  *TunnelSettings
	form    *settingsForm
	gone    bool // the tunnel is no longer in the config
	formState
}

// editTunnel opens the editor for a tunnel, or brings it forward.
func (c *controller) editTunnel(t TunnelStatus) {
	if e := c.editWins[t.ID]; e != nil {
		e.w.Show()
		return
	}
	e := &tunnelEditor{id: t.ID}
	e.w = c.openWindow(L("edit.title", "name", t.Name), 520, 600, func(cx ui.C) { c.tunnelEditorPage(cx, e) },
		func() { delete(c.editWins, t.ID) })
	if e.w == nil {
		return
	}
	c.editWins[t.ID] = e
	c.loadTunnelEditor(e, "")
}

func (c *controller) loadTunnelEditor(e *tunnelEditor, status string) {
	callThen(c, "config.get", nil, func(v ConfigView, err error) {
		if err != nil {
			e.fail(err.Error())
			return
		}
		e.view, e.tunnel, e.form, e.gone = &v, nil, nil, true
		for _, p := range v.Profiles {
			for i := range p.Tunnels {
				if p.Tunnels[i].ID == e.id {
					e.profile, e.tunnel, e.gone = p.Profile, &p.Tunnels[i], false
					e.form = newSettingsForm("tunnel", e.id, p.Tunnels[i].Values)
				}
			}
		}
		e.status, e.failed = status, false
	})
}

func (c *controller) tunnelEditorPage(cx ui.C, e *tunnelEditor) {
	th := cx.Theme()
	ui.Column(cx).Fill().Pad(20).Gap(14).Children(func() {
		switch {
		case e.view == nil:
			ui.Spinner(cx).Size(16, 16)
			return
		case e.view.Error != nil:
			ui.Wrap(cx, e.view.Error.Full()).FontSize(12).Color(th.WarningColor())
			if button(cx, L("settings.edit_config")).Secondary().Clicked() {
				c.later(c.editConfig)
			}
			return
		case e.gone:
			ui.Wrap(cx, L("edit.gone")).FontSize(12).Muted()
			return
		}
		t, f := e.tunnel, e.form
		ui.Scroll(cx).FillWidth().Grow(1).Children(func() {
			ui.Column(cx).FillWidth().Gap(14).Children(func() {
				section(cx, L("edit.section.target"), func() {
					c.kvRow(cx, kv{label: L("details.profile"), value: e.profile, mono: true})
					c.kvRow(cx, kv{label: L("details.region"), value: regionLabel(t.Region)})
					c.kvRow(cx, kv{label: L("details.instance_id"), value: t.Target, mono: true})
					c.kvRow(cx, kv{label: L("details.remote_port"), value: itoa(t.RemotePort), mono: true,
						note: L("edit.identity_note")})
				})
				section(cx, L("edit.section.tunnel"), func() {
					c.textField(cx, f, "name", "", 220)
					c.textField(cx, f, "local_port", "", 120)
					c.durationField(cx, f, "idle_timeout")
				})
				if t.RemotePort != 3389 || f.orig["ssh"].Set {
					section(cx, L("settings.section.ssh"), func() {
						c.boolField(cx, f, "ssh")
						if *f.on["ssh"] {
							c.textField(cx, f, "ssh.os_user", "ec2-user", 160)
							c.publicKeyField(cx, f, "ssh.public_key")
						}
					})
				}
				if t.RemotePort == 3389 || f.orig["rdp.provision_account"].Set {
					section(cx, L("settings.section.rdp"), func() {
						c.boolField(cx, f, "rdp.provision_account")
						if *f.on["rdp.provision_account"] {
							c.textField(cx, f, "rdp.os_user", L("settings.rdp.os_user.placeholder"), 220)
							c.textField(cx, f, "rdp.group", "Remote Desktop Users", 260)
							c.boolField(cx, f, "rdp.scramble_on_disconnect")
						}
					})
				}
			})
		})
		reload := func(status string) { c.loadTunnelEditor(e, status) }
		c.formFooter(cx, &e.formState, f, func() { reload("") }, func() {
			c.saveForm(&e.formState, e.view.Revision, f, reload)
		})
	})
}

// mappingWindow adds a tunnel for another port of an instance the config already has.
type mappingWindow struct {
	w                   *app.Window
	from                TunnelStatus
	remote, local, name string
	osUser              string
	pushKey             bool
	formState
}

// addPortMapping opens the window for a new port mapping on t's instance.
func (c *controller) addPortMapping(t TunnelStatus) {
	m := &mappingWindow{from: t}
	if info, ok := c.infos[t.ID]; ok && info.Kind == "ssh" {
		for _, it := range info.Items {
			if it.Key == "user" {
				m.osUser = it.Value
			}
		}
	}
	m.w = c.openWindow(L("mapping.title", "name", t.Name), 480, 420, func(cx ui.C) { c.mappingPage(cx, m) }, nil)
}

// mappingParams checks the form and returns tunnel.add's params, or the problem to show.
func (m *mappingWindow) mappingParams() (map[string]any, string) {
	remote, err := strconv.Atoi(strings.TrimSpace(m.remote))
	if err != nil || remote < 1 || remote > 65535 {
		return nil, L("msg.tunnel.bad_remote_port")
	}
	p := map[string]any{"from": m.from.ID, "remotePort": remote, "name": strings.TrimSpace(m.name),
		"pushKey": m.pushKey, "osUser": strings.TrimSpace(m.osUser)}
	if s := strings.TrimSpace(m.local); s != "" {
		local, err := strconv.Atoi(s)
		if err != nil {
			return nil, L("settings.bad_number", "field", L("settings.field.local_port"))
		}
		p["localPort"] = local
	}
	return p, ""
}

func (c *controller) mappingPage(cx ui.C, m *mappingWindow) {
	th := cx.Theme()
	ui.Column(cx).Fill().Pad(20).Gap(14).Children(func() {
		ui.Wrap(cx, L("mapping.help", "instance", m.from.Name)).FontSize(12).Muted()
		section(cx, "", func() {
			settingRow(cx, L("details.remote_port"), L("mapping.remote.help"), func() {
				ui.TextField(cx.Key("remote"), &m.remote, "", "8080").Width(120).AutoFocus()
			})
			settingRow(cx, L("settings.field.local_port"), L("mapping.auto.help"), func() {
				ui.TextField(cx.Key("local"), &m.local, "", L("mapping.auto")).Width(120)
			})
			namePlaceholder := L("mapping.auto")
			if port := strings.TrimSpace(m.remote); port != "" {
				namePlaceholder = m.from.Name + "-" + port
			}
			settingRow(cx, L("settings.field.name"), L("settings.field.name.help"), func() {
				ui.TextField(cx.Key("name"), &m.name, "", namePlaceholder).Width(220)
			})
			settingRow(cx, L("settings.field.ssh"), L("mapping.push.help"), func() {
				ui.Switch(cx.Key("push"), &m.pushKey, "")
			})
			if m.pushKey {
				settingRow(cx, L("settings.field.ssh.os_user"), "", func() {
					ui.TextField(cx.Key("user"), &m.osUser, "", "ec2-user").Width(160)
				})
			}
		})
		ui.Column(cx).Grow(1)
		ui.Row(cx).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			if m.working {
				ui.Spinner(cx).Size(14, 14)
			}
			line := ui.Wrap(cx, m.status).FontSize(11).Grow(1).MaxLines(3)
			if m.failed {
				line.Color(th.WarningColor())
			}
			if button(cx, L("button.cancel")).Secondary().Clicked() {
				c.later(func() { m.w.Close() })
			}
			if button(cx, L("mapping.add")).Disabled(m.working || strings.TrimSpace(m.remote) == "").Clicked() {
				c.later(func() { c.submitMapping(m) })
			}
		})
	})
}

func (c *controller) submitMapping(m *mappingWindow) {
	params, problem := m.mappingParams()
	if problem != "" {
		m.fail(problem)
		return
	}
	m.working = true
	callThen(c, "tunnel.add", params, func(added struct {
		Name      string `json:"name"`
		LocalPort int    `json:"localPort"`
	}, err error) {
		if err != nil {
			m.fail(err.Error())
			return
		}
		m.working = false
		m.w.Close()
		c.inform(L("mapping.added", "name", added.Name), L("mapping.added.body", "port", added.LocalPort))
	})
}
