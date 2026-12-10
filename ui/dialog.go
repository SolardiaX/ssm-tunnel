package main

import (
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// Dialogs are NSAlerts on macOS and small Viva windows elsewhere: a confirmation before anything that modifies an
// instance or deletes something (section 7, item 12), or a message.

type dialog struct {
	title, body, ok string
	destructive     bool
	info            bool // one button only
	onOK, onCancel  func()
}

const dialogWidth = 420

func (c *controller) inform(title, body string) {
	c.openDialog(dialog{title: title, body: body, ok: L("button.ok"), info: true})
}

// openDialog opens d in a window of its own. Closing the window is Cancel.
// testDialog, set by tests, takes dialogs instead of opening windows.
var testDialog func(dialog)

func (c *controller) openDialog(d dialog) {
	if testDialog != nil {
		testDialog(d)
		return
	}
	if d.ok == "" {
		d.ok = L("button.ok")
	}
	if ok, shown := nativeAlert(d); shown {
		// Answered after the modal loop returned: run the outcome as the event loop's next step.
		c.a.Post(func() {
			if ok && d.onOK != nil {
				d.onOK()
			} else if !ok && d.onCancel != nil {
				d.onCancel()
			}
			c.changed()
		})
		return
	}
	var w *app.Window
	done, closed := false, false
	finish := func(fn func()) {
		if done {
			return
		}
		done = true
		if w != nil && !closed {
			w.Close()
		}
		if fn != nil {
			fn()
		}
		c.changed()
	}
	view := func(cx ui.C) {
		ui.Column(cx).Fill().Pad(20).Gap(10).Children(func() {
			ui.Wrap(cx, d.title).Bold().FontSize(14)
			if d.body != "" {
				ui.Wrap(cx, d.body).FontSize(12).Muted()
			}
			ui.Column(cx).Grow(1)
			ui.Row(cx).Gap(8).Children(func() {
				ui.Column(cx).Grow(1)
				if !d.info && button(cx, L("button.cancel")).Secondary().Clicked() {
					c.a.Post(func() { finish(d.onCancel) })
				}
				ok := button(cx, d.ok).AutoFocus()
				if d.destructive {
					ok = ok.Destructive()
				}
				if ok.Clicked() {
					c.a.Post(func() { finish(d.onOK) })
				}
			})
		})
	}
	var err error
	w, err = c.openStyled(app.Config{
		Title: "SSM Tunnel", Width: dialogWidth, Height: dialogHeight(d),
		OnKey: func(e gfx.KeyEvent) gfx.EventResult {
			if e.Key == gfx.KeyEscape && !e.Release {
				c.a.Post(func() { finish(d.onCancel) })
			}
			return gfx.EventResult{}
		},
		OnClosed: func() {
			closed = true // by its close button: don't close it again
			finish(d.onCancel)
		},
	}, view)
	c.lastDialog = w
	if err != nil {
		done = true
		if d.onCancel != nil {
			d.onCancel()
		}
	}
}

// dialogHeight estimates the content height: Viva windows don't size themselves to their content.
func dialogHeight(d dialog) int {
	const perLine = 56 // display columns per line at 12 points in the dialog's width
	lines := func(s string, per int) int {
		n := 0
		for _, l := range strings.Split(s, "\n") {
			n += max(1, (displayWidth(l)+per-1)/per)
		}
		return n
	}
	h := 20 + lines(d.title, perLine*12/14)*20 + 10 + 20 + 28 + 20
	if d.body != "" {
		h += lines(d.body, perLine)*17 + 10
	}
	return min(h, 600)
}
