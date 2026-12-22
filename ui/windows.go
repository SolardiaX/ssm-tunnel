package main

import (
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// Windows other than the menu (Details, discovery, About) are Viva windows. The page reads the controller's state as
// it paints; changed() repaints every open window when the state changes.

// openWindow opens a window that repaints with the state. Escape closes it; onClosed runs when it is gone.
func (c *controller) openWindow(title string, width, height int, view func(ui.C), onClosed func()) *app.Window {
	inv := &app.Invalidator{}
	var w *app.Window
	w, err := c.openStyled(app.Config{
		Title: title, Width: width, Height: height, Invalidator: inv,
		OnKey: func(e gfx.KeyEvent) gfx.EventResult {
			if e.Key == gfx.KeyEscape && !e.Release {
				c.a.Post(func() { w.Close() })
			}
			return gfx.EventResult{}
		},
		OnClosed: func() {
			delete(c.windows, w)
			if onClosed != nil {
				onClosed()
			}
		},
	}, view)
	if err != nil {
		c.inform(L("alert.failed"), err.Error())
		return nil
	}
	c.windows[w] = inv
	c.lastDialog = w
	return w
}

// openStyled opens a window in the platform's look: the system colors and, on macOS, the window background material
// behind the page (transparent where nothing is drawn), as AppKit windows have.
func (c *controller) openStyled(cfg app.Config, view func(ui.C)) (*app.Window, error) {
	theme := windowTheme()
	page := ui.PageConfig{View: view, Theme: &theme}
	if nativeMaterial {
		clear := gfx.Color{}
		cfg.Transparent, page.Background = true, &clear
	}
	w, err := ui.OpenWindow(c.a, cfg, page)
	if err == nil && nativeMaterial {
		title := cfg.Title
		c.a.Post(func() { windowMaterial(title) })
	}
	return w, err
}

// later runs fn after the paint that saw the click: actions change the state the page is reading.
func (c *controller) later(fn func()) {
	if c.a == nil { // tests: no app loop, so run it now
		fn()
		return
	}
	c.a.Post(func() { fn(); c.changed() })
}

// section is a titled, shaded group of rows (the Details and About sections).
func section(cx ui.C, title string, rows func()) {
	ui.Column(cx).FillWidth().Gap(6).Children(func() {
		if title != "" {
			ui.Text(cx, title).FontSize(11).Bold().Muted()
		}
		ui.Column(cx).FillWidth().Pad(12).Gap(7).Radius(8).Background(cx.Theme().Muted).Children(rows)
	})
}

// kv is one row of a section: a label and a value, with an optional copy button and note.
type kv struct {
	label, value string
	mono, copy   bool
	color        *gfx.Color
	note         string
}

func (c *controller) kvRow(cx ui.C, r kv) {
	cx = cx.Key(r.label)
	ui.Row(cx).FillWidth().Gap(14).Children(func() {
		ui.Text(cx, r.label).FontSize(12).Muted().Width(120).Shrink(0).Ellipsis()
		ui.Column(cx).Grow(1).Gap(2).Children(func() {
			ui.Row(cx).Gap(6).Children(func() {
				v := ui.Wrap(cx, r.value).FontSize(12)
				if r.mono {
					v = v.Mono()
				}
				if r.color != nil {
					v.Color(*r.color)
				}
				if r.copy && copyButton(cx, cx.Theme()) {
					value := r.value
					c.later(func() { c.copy(value) })
				}
			})
			if r.note != "" {
				ui.Wrap(cx, r.note).FontSize(11).Muted()
			}
		})
	})
}

// button is a push button in AppKit's regular weight (Viva's are semibold).
func button(cx ui.C, label string) ui.Box { return ui.Button(cx, label).Weight(gfx.WeightRegular) }

// icon draws an SF Symbol of points in color, or its Lucide counterpart where the platform has none; reports
// whether it drew anything.
func icon(cx ui.C, name string, points float32, color gfx.Color) bool {
	if b, ok := symbol(name, points, color); ok {
		ui.Image(cx.Key(name), b).Size(points*1.3, points*1.3).Shrink(0)
		return true
	}
	if ic, ok := lucide[name]; ok {
		ui.Icon(cx.Key(name), ic).Size(points*1.2, points*1.2).Color(color).Shrink(0)
		return true
	}
	return false
}

// copyButton is the borderless copy button beside a value (doc.on.doc).
func copyButton(cx ui.C, th *gfx.Theme) bool {
	cx = cx.Part("copy")
	return ui.Button(cx, L("button.copy")).Ghost().Size(20, 18).PadX(0).Tooltip(L("button.copy")).Children(func() {
		icon(cx, "doc.on.doc", 11, th.MutedForeground)
	}).Clicked()
}
