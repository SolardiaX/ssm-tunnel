//go:build vivahead

package main

// Test builds (-tags vivahead), never release builds:
//   - VIVA_HEADLESS=1 serves Viva's headless line protocol on stdin/stdout instead of opening windows, for
//     self-tests and screenshots (the tray is then Viva's status item).
//   - SSMT_UI_OPEN=shot captures the menu (or the submenu SSMT_UI_SHOT_SUB) to SSMT_UI_SHOT and exits, for the
//     README screenshots (tools/readme-shots.sh); SSMT_UI_APPEARANCE=light|dark picks the appearance.
//   - SSMT_UI_OPEN=menu opens the tray menu shortly after launch, so a real menu's look can be checked without
//     clicking the tray; SSMT_UI_OPEN=dialog opens a sample confirmation, hints shows every kind of hint.
//   - SSMT_UI_OPEN=settings, settings-accounts, settings-tunnels and settings-advanced open the Settings window on a
//     made-up config; regions opens the regions picker of its first profile.
//     edit-tunnel opens the first tunnel's editor the same way, add-mapping the Add Port Mapping window.
//   - SSMT_UI_HINT_AT_MAIN=1 (any build) shows hints at the top right of the primary screen instead of under the
//     tray icon, which may be on a screen that screenshots can't capture.
import (
	"os"
	"strings"
	"time"

	"github.com/vivaui/viva/app"

	_ "github.com/vivaui/viva/headless/auto"
)

func init() {
	what := os.Getenv("SSMT_UI_OPEN")
	if what == "" {
		return
	}
	afterStart = func(c *controller) {
		time.AfterFunc(800*time.Millisecond, func() {
			c.a.Post(func() {
				switch what {
				case "shot":
					// README screenshots (tools/readme-shots.sh): the menu, or the submenu SSMT_UI_SHOT_SUB, to SSMT_UI_SHOT.
					switch os.Getenv("SSMT_UI_APPEARANCE") {
					case "light":
						app.SetNativeAppearance(app.AppearanceLight)
					case "dark":
						app.SetNativeAppearance(app.AppearanceDark)
					}
					c.updateMenu()
					trayShot(os.Getenv("SSMT_UI_SHOT"), os.Getenv("SSMT_UI_SHOT_SUB"))
				case "menu":
					c.tray.open()
				case "menu-live":
					// While the menu is open the first tunnel's connection count goes up every second: the open
					// menu must follow in place.
					tick := time.NewTicker(time.Second)
					go func() {
						for range tick.C {
							c.post(func() {
								if c.snap != nil && len(c.snap.Tunnels) > 0 {
									c.snap.Tunnels[0].Active++
								}
							})
						}
					}()
					c.tray.open()
				case "hints":
					// Every kind of hint in turn, the ones without buttons included.
					steps := []hint{
						{key: "t", style: hintInfo, title: L("hint.starting", "name", "web-1"), detail: L("hint.starting.detail"), inProgress: true},
						{key: "t", style: hintSuccess, title: L("hint.connected", "name", "web-1"), detail: "127.0.0.1:23001"},
						{key: "t", style: hintFailure, title: L("hint.connect_failed", "name", "db-1"), detail: "TargetNotConnected"},
						{key: "x", style: hintSuccess, title: L("hint.signed_in", "profile", "dev")},
					}
					for i, h := range steps {
						h := h
						time.AfterFunc(time.Duration(i)*1500*time.Millisecond, func() { c.a.Post(func() { c.hc.show(h) }) })
					}
				case "dialog-close":
					// A dialog closed by its window's close button, then one answered with OK.
					c.openDialog(dialog{title: "Close me", body: "closed by the window", ok: "OK"})
					time.AfterFunc(time.Second, func() { c.a.Post(func() { c.lastDialog.Close() }) })
				case "details":
					c.openDetails(demoDetails(c))
				case "scan":
					c.demoScan()
				case "scan-late":
					// The results arrive a second after the window opened: it must repaint by itself.
					c.demoScan()
					r := c.scanWin.result
					c.scanWin.result = nil
					c.a.PostAfter(time.Second, func() { c.scanWin.result = r; c.changed() })
				case "scan-progress":
					c.demoScan()
					c.scanWin.result = nil
					c.scanWin.progress(scanProgress{Stage: "scan", Done: 1, Total: 3, Region: "eu-west-1"})
				case "settings":
					c.demoSettings(tabGeneral)
				case "settings-tunnels":
					c.demoSettings(tabTunnels)
				case "settings-advanced":
					c.demoSettings(tabAdvanced)
				case "settings-accounts":
					c.demoSettings(tabAccounts)
				case "regions":
					c.demoSettings(tabAccounts)
					if s := c.settingsWin; s != nil && len(s.view.Profiles) > 0 {
						if r := c.editRegions(s, s.view.Profiles[0]); r != nil {
							// No core to list them; close Settings so the screenshot finds the picker.
							r.loading, r.note = false, L("regions.sign_in_note")
							s.w.Close()
						}
					}
				case "edit-tunnel":
					c.demoEditTunnel()
				case "add-mapping":
					c.addPortMapping(c.snap.Tunnels[0])
				case "about":
					c.about()
				case "licenses":
					c.licenses("github.com/aws/session-manager-plugin")
				case "dialog":
					c.openDialog(dialog{title: L("stop.confirm", "name", "web-1"),
						body: L("stop.confirm.body", "instance", "i-0123456789abcdef0", "profile", "dev", "region", "us-east-1"),
						ok:   L("button.stop_instance"), destructive: true})
				}
			})
		})
	}
}

// demoDetails is the Details of the demo state's first tunnel, made up like the rest of it.
func demoDetails(c *controller) DetailsView {
	t := c.snap.Tunnels[0]
	info := c.infos[t.ID]
	yes := true
	return DetailsView{Tunnel: t, Kind: "ssh", Profile: info.Profile, Region: info.Region, AccountID: "123456789012", Target: info.Target,
		RemotePort: 22, OSUser: "ec2-user", IdleTimeoutSeconds: 5400,
		Instance: &InstanceInfo{State: "running", Registered: &yes, PingStatus: "Online", AgentVersion: "3.3.1142.0", Platform: "Linux"},
		Detail: &InstanceDetail{Name: "web-server", InstanceType: "t3.micro", Architecture: "x86_64", PrivateIP: "10.0.1.23",
			AvailabilityZone: info.Region + "a", LaunchTime: "2026-11-02T08:15:00Z", IAMInstanceProfile: "ssm-managed",
			LastPing: time.Now().Add(-90 * time.Second).Format(time.RFC3339)},
		CheckedAt: time.Now().Add(-3 * time.Minute).Format(time.RFC3339)}
}

// demoScan opens the discovery window with made-up results.
func (c *controller) demoScan() {
	c.scan("dev", false) // without a core the call never answers: fill the result in
	s := c.scanWin
	v := ScanView{ScanID: "demo", Profile: "dev", Regions: []string{"eu-west-1", "us-east-1"},
		Candidates: []Candidate{
			{InstanceID: "i-0123456789abcdef0", Region: "eu-west-1", Name: "api-1", Platform: "Linux", PingStatus: "Online", RemotePort: 22, OSUser: "ec2-user", LocalPort: 23010, Writable: true},
			{InstanceID: "i-0123456789abcdef1", Region: "us-east-1", Name: "win-build", Platform: "Windows", PingStatus: "Online", RemotePort: 3389, LocalPort: 23011, Writable: true},
			{InstanceID: "i-0123456789abcdef2", Region: "us-east-1", Label: "i-0123456789abcdef2", Platform: "Linux", Writable: false,
				Notes: []Msg{{Key: "instance.not_registered"}}},
			{InstanceID: "i-0a1b2c3d4e5f60718", Region: "eu-west-1", Name: "win-jump", Platform: "Windows", PingStatus: "Online", Existing: "win-jump"},
		},
		GoneTunnels: []GoneTunnel{{ID: "dev/eu-west-1/i-0fedcba9876543210:22", Name: "old-box", Target: "i-0fedcba9876543210", Region: "eu-west-1", LocalPort: 23020}},
	}
	s.result = &v
	s.selected = map[string]bool{"i-0123456789abcdef0": true, "i-0123456789abcdef1": true}
	s.remove = map[string]bool{}
	delete(c.busy, "dev")
	c.changed()
}

// demoSettings opens the Settings window on a made-up config (without a core, config.get never answers).
func (c *controller) demoSettings(tab settingsTab) {
	c.openSettings()
	s := c.settingsWin
	if s == nil {
		return
	}
	set := func(v any) SettingValue { return SettingValue{Value: v, Set: true} }
	def := func(v any) SettingValue { return SettingValue{Value: v} }
	s.view = &ConfigView{Revision: "demo", Path: "~/.config/ssm-tunnel/config.yaml", Defaults: map[string]SettingValue{
		"port_base": def(23000.0), "idle_timeout": set("30m"), "startup_grace": def("2m"), "idle_session_window": def("1m"),
		"generate_ssh_config": def(true), "notify_on_idle": set(true), "ssh.public_key": def(""), "ssh.key_rotation": def("0"),
		"rdp.os_user": def(""), "rdp.group": def([]any{"Remote Desktop Users"}), "rdp.scramble_on_disconnect": def(true),
	}}
	for i, a := range c.snap.Accounts {
		if !a.InConfig {
			continue
		}
		ps := ProfileSettings{Profile: a.Profile, Values: map[string]SettingValue{"regions": def(nil)}}
		if i == 0 {
			ps.Values["regions"] = set([]any{"ap-northeast-1", "us-east-1"})
		}
		for _, t := range c.snap.Tunnels {
			if strings.HasPrefix(t.ID, a.Profile+"/") {
				ps.Tunnels = append(ps.Tunnels, TunnelSettings{ID: t.ID, Values: map[string]SettingValue{"name": set(t.Name)}})
			}
		}
		s.view.Profiles = append(s.view.Profiles, ps)
	}
	s.form = newSettingsForm("defaults", "", s.view.Defaults)
	s.tab = tab
	c.changed()
}

// demoEditTunnel opens the editor of the demo state's first tunnel on a made-up config.
func (c *controller) demoEditTunnel() {
	t := c.snap.Tunnels[0]
	c.editTunnel(t)
	e := c.editWins[t.ID]
	if e == nil {
		return
	}
	info := c.infos[t.ID]
	set := func(v any) SettingValue { return SettingValue{Value: v, Set: true} }
	def := func(v any) SettingValue { return SettingValue{Value: v} }
	ts := TunnelSettings{ID: t.ID, Region: info.Region, Target: info.Target, RemotePort: 22, Values: map[string]SettingValue{
		"name": set(t.Name), "local_port": set(float64(t.LocalPort)), "idle_timeout": def("30m"), "ssh": set(true),
		"ssh.os_user": set("ec2-user"), "ssh.public_key": def(""), "rdp.provision_account": def(false),
		"rdp.os_user": def(""), "rdp.group": def([]any{"Remote Desktop Users"}), "rdp.scramble_on_disconnect": def(true),
	}}
	e.view = &ConfigView{Revision: "demo", Profiles: []ProfileSettings{{Profile: info.Profile, Tunnels: []TunnelSettings{ts}}}}
	e.profile, e.tunnel = info.Profile, &e.view.Profiles[0].Tunnels[0]
	e.form = newSettingsForm("tunnel", t.ID, ts.Values)
	c.changed()
}
