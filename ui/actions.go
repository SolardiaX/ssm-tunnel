package main

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// User actions that call the core and answer with a dialog or a hint.

// callThen calls the core in the background and runs done with the result on the event loop (then updates the UI).
func callThen[T any](c *controller, method string, params map[string]any, done func(T, error)) {
	if c.core == nil {
		return
	}
	go func() {
		var out T
		err := c.core.call(method, params, &out)
		c.post(func() { done(out, err) })
	}()
}

func needsLogin(err error) bool {
	var e *rpcError
	return errors.As(err, &e) && e.Code == errNeedsLogin
}

func (c *controller) login(profile string, force, thenScan bool) {
	if c.core == nil {
		return
	}
	hadTunnels, sso := false, false
	if c.snap != nil {
		for _, g := range c.snap.Groups {
			hadTunnels = hadTunnels || g.Profile == profile
		}
		if a := c.account(profile); a != nil {
			sso = a.Kind == "sso"
		}
	}
	if sso {
		c.busy[profile] = L("account.signing_in_browser")
	} else {
		c.busy[profile] = L("account.signing_in")
	}
	callThen(c, "profile.login", map[string]any{"profile": profile, "force": force}, func(_ struct{}, err error) {
		delete(c.busy, profile)
		if err != nil {
			c.inform(L("alert.sign_in_failed", "profile", profile), err.Error())
			return
		}
		c.refresh()
		c.feedback("login."+profile, hintSuccess, L("hint.signed_in", "profile", profile), "")
		// The first sign-in with no tunnels for it yet starts discovery (4.3); so does coming from "Refresh Instances".
		if !hadTunnels || thenScan {
			c.scan(profile, false)
		}
	})
}

// stopInstance changes an AWS resource: confirm every time, naming the tunnels that share the instance and those
// that will be disconnected (4.5; section 7, rule 12). The core disconnects this app's tunnels first.
func (c *controller) stopInstance(t TunnelStatus) {
	info, ok := c.infos[t.ID]
	if !ok || c.snap == nil || info.Target == "" {
		return
	}
	var group *Group
	for i := range c.snap.Groups {
		if contains(c.snap.Groups[i].Tunnels, t.ID) {
			group = &c.snap.Groups[i]
		}
	}
	if group == nil {
		return
	}
	var shared, running []string
	for _, s := range c.snap.Tunnels {
		if contains(group.Tunnels, s.ID) && c.infos[s.ID].Target == info.Target {
			shared = append(shared, s.Name)
			if s.Running() {
				running = append(running, s.Name)
			}
		}
	}
	body := L("stop.confirm.body", "instance", info.Target, "profile", group.Profile, "region", group.Region)
	if len(shared) > 1 {
		body += "\n\n" + L("stop.confirm.shared", "names", strings.Join(shared, ", "))
	}
	if len(running) > 0 {
		body += "\n\n" + L("stop.confirm.running", "names", strings.Join(running, ", "))
	}
	c.openDialog(dialog{title: L("stop.confirm", "name", t.Name), body: body, ok: L("button.stop_instance"), destructive: true,
		onOK: func() {
			c.doThen("instance.stop", map[string]any{"id": t.ID}, func() {
				c.feedback(t.ID, hintInfo, L("hint.stopping", "name", t.Name), L("hint.stopping.detail"))
			}, func(err error) { c.inform(L("alert.stop_failed"), err.Error()) })
		}})
}

// confirmRemove asks before removing tunnels from the config, naming them; their host keys go too (4.3, 4.6).
func (c *controller) confirmRemove(names []string, onOK, onCancel func()) {
	title := L("remove.confirm", "count", len(names))
	if len(names) == 1 {
		title = L("remove.confirm.one", "name", names[0])
	}
	c.openDialog(dialog{title: title, body: L("remove.confirm.body", "names", strings.Join(names, ", ")), ok: L("button.remove"),
		destructive: true, onOK: onOK, onCancel: onCancel})
}

func (c *controller) removeTunnel(t TunnelStatus) {
	c.confirmRemove([]string{t.Name}, func() { c.removeTunnels([]string{t.ID}) }, nil)
}

func (c *controller) removeTunnels(ids []string) {
	callThen(c, "tunnel.remove", map[string]any{"ids": ids}, func(r RemoveResult, err error) {
		if err != nil {
			c.inform(L("alert.remove_failed"), err.Error())
		} else {
			key := "hint.removed"
			if len(r.Removed) == 1 {
				key = "hint.removed.one"
			}
			c.feedback("remove", hintSuccess, L(key, "count", len(r.Removed), "names", strings.Join(r.Removed, ", ")), "")
		}
		c.refresh()
	})
}

// hostKeys clears known_hosts entries (scope "stale" or "all") after listing them for confirmation, then says how
// many went and where the backup is (4.6).
func (c *controller) hostKeys(scope string) {
	callThen(c, "hostkey.preview", map[string]any{"scope": scope}, func(v HostKeyView, err error) {
		if err != nil {
			c.inform(L("hostkey.preview_failed"), err.Error())
			return
		}
		var skipped []string
		for _, k := range sortedMsgKeys(v.Skipped) {
			skipped = append(skipped, k+L("detail.separator")+v.Skipped[k].Full())
		}
		if len(v.Entries) == 0 {
			body := L("hostkey.nothing.body", "path", v.Path)
			if len(skipped) > 0 {
				body = L("hostkey.skipped", "list", strings.Join(skipped, "\n"))
			}
			c.inform(L("hostkey.nothing"), body)
			return
		}
		lines := make([]string, len(v.Entries))
		for i, e := range v.Entries {
			lines[i] = L("hostkey.entry", "line", e.Line, "host", e.Host, "type", e.KeyType)
		}
		body := strings.Join(lines, "\n")
		if v.Hashed > 0 {
			body += "\n\n" + L("hostkey.hashed", "count", v.Hashed)
		}
		c.openDialog(dialog{title: L("hostkey.confirm", "path", v.Path, "count", len(v.Entries)), body: body, ok: L("button.delete"),
			destructive: true, onOK: func() {
				callThen(c, "hostkey.forget", map[string]any{"scope": scope}, func(done HostKeyView, err error) {
					if err != nil {
						c.inform(L("hostkey.clean_failed"), err.Error())
						return
					}
					c.inform(L("hostkey.deleted", "count", len(done.Entries)), backupNote(done.Backup))
				})
			}})
	})
}

// forgetHostKey clears one tunnel's instance from known_hosts (Details).
func (c *controller) forgetHostKey(t TunnelStatus) {
	callThen(c, "hostkey.forget", map[string]any{"scope": "tunnel", "id": t.ID}, func(v HostKeyView, err error) {
		if err != nil {
			c.inform(L("hostkey.clear_failed"), err.Error())
			return
		}
		title := L("hostkey.none_for_instance")
		switch n := len(v.Entries); {
		case n == 1:
			title = L("hostkey.cleared.one", "count", n)
		case n > 1:
			title = L("hostkey.cleared", "count", n)
		}
		c.inform(title, backupNote(v.Backup))
	})
}

func backupNote(path string) string {
	if path == "" {
		return ""
	}
	return L("hostkey.backup", "path", path)
}

// copySecret copies an RDP password: the UI never sees the plaintext, the core writes the clipboard itself (4.11).
func (c *controller) copySecret(t TunnelStatus) {
	c.doThen("tunnel.copySecret", map[string]any{"id": t.ID}, nil, func(err error) { c.inform(L("alert.copy_failed"), err.Error()) })
}

// rdpForget deletes the accounts the app created on the instance: destructive, so confirmed every time, listing
// them (4.11).
func (c *controller) rdpForget(t TunnelStatus) {
	callThen(c, "rdp.list", map[string]any{"id": t.ID}, func(v struct {
		Users []string `json:"users"`
	}, err error) {
		if err != nil {
			c.inform(L("rdp.list_failed"), err.Error())
			return
		}
		if len(v.Users) == 0 {
			c.inform(L("rdp.no_accounts"), "")
			return
		}
		c.openDialog(dialog{title: L("rdp.delete.title", "count", len(v.Users), "name", t.Name),
			body: strings.Join(v.Users, "\n") + "\n\n" + L("rdp.delete.body"), ok: L("button.delete"), destructive: true,
			onOK: func() {
				callThen(c, "rdp.forget", map[string]any{"id": t.ID, "users": v.Users}, func(d struct {
					Deleted []string `json:"deleted"`
				}, err error) {
					if err != nil {
						c.inform(L("rdp.delete_failed"), err.Error())
						return
					}
					c.inform(L("rdp.deleted", "count", len(d.Deleted)), "")
				})
			}})
	})
}

func (c *controller) rotateKey() {
	c.openDialog(dialog{title: L("ssh.rotate.title"), body: L("ssh.rotate.body"), ok: L("ssh.rotate.ok"), onOK: func() {
		callThen(c, "sshkey.rotate", nil, func(k KeyInfo, err error) {
			if err != nil {
				c.inform(L("ssh.rotate_failed"), err.Error())
			} else {
				c.inform(L("ssh.rotated"), L("ssh.rotated.body", "fingerprint", k.Fingerprint))
			}
			c.refresh()
		})
	}})
}

// editConfig opens config.yaml in a text editor. The UI never writes it: discovery generates it, or the user does.
func (c *controller) editConfig() {
	callThen(c, "config.path", nil, func(v struct {
		Path string `json:"path"`
	}, err error) {
		if err != nil || v.Path == "" {
			return
		}
		if _, err := os.Stat(v.Path); err != nil {
			c.inform(L("alert.no_config"), v.Path+"\n\n"+L("alert.no_config.body"))
			return
		}
		openInEditor(v.Path)
	})
}

// openInEditor opens a file in the plain-text editor (TextEdit unless the user chose another), not in whatever
// app claims .yaml.
func openInEditor(path string) {
	if runtime.GOOS == "darwin" {
		if exec.Command("/usr/bin/open", "-t", path).Run() == nil {
			return
		}
	}
	openPath(path)
}

func openLogs() {
	os.MkdirAll(logDir(), 0o700)
	openPath(logDir())
}

// quit closes the pipe: the core disconnects every tunnel, ends its child processes and exits; then the UI exits
// (section 3, step 7). It waits up to 45 s for the core.
func (c *controller) quit() {
	if c.quitting {
		return
	}
	if c.core == nil || c.coreDown != "" || c.core.hasExited() {
		c.a.Quit()
		return
	}
	c.quitting = true
	k := c.core
	k.stop()
	go func() {
		k.wait(45 * time.Second)
		c.a.Post(c.a.Quit)
	}()
}
