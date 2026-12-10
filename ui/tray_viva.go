package main

import (
	"strings"

	"github.com/vivaui/viva/app"
)

// tray shows the menu and the icon in the system's tray.
type tray interface {
	// setMenu shows the menu (menu.go, as JSON); false when it has to wait until the open menu closes.
	setMenu(json []byte) bool
	setIcon(s trayIconState)
	open() // opens the menu as a click would (test hook)
}

// vivaTray is Viva's status item and its plain menu, for platforms without a native tray backend yet (and the
// headless test host): titles, check marks and submenus; no colors, columns or ⌥ alternates.
type vivaTray struct {
	c    *controller
	item *app.StatusItem
}

func newVivaTray(c *controller) (tray, error) {
	t := &vivaTray{c: c}
	var err error
	t.item, err = c.a.AddStatusItem(app.StatusItemConfig{
		Tooltip: "SSM Tunnel",
		Icon:    trayIcon(trayIconState{}),
		Menu:    func() []app.MenuItem { return t.items(c.menuItems) },
	})
	return t, err
}

func (t *vivaTray) setMenu([]byte) bool {
	t.item.RefreshMenu()
	return true
}

func (t *vivaTray) setIcon(s trayIconState) { t.item.SetIcon(trayIcon(s)) }

func (t *vivaTray) open() {}

func (t *vivaTray) items(in []menuItem) []app.MenuItem {
	var out []app.MenuItem
	for _, m := range in {
		if m.Alternate {
			continue
		}
		if m.Separator {
			out = append(out, app.MenuItem{Separator: true})
			continue
		}
		title := m.Title
		if len(m.Cols) > 0 {
			var parts []string
			for _, col := range m.Cols {
				if col.Text != "" {
					parts = append(parts, col.Text)
				}
			}
			title = strings.Join(parts, "   ")
		}
		it := app.MenuItem{Title: title, Checked: m.Checked, Disabled: m.Disabled || m.Header}
		if m.Sub != nil {
			it.Submenu, it.Disabled = t.items(m.Sub), false
		} else if act := m.action; act != nil && !m.Disabled {
			it.OnSelect = func() {
				act()
				t.c.changed()
			}
		}
		out = append(out, it)
	}
	return out
}
