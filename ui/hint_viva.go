package main

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// vivaHints draws hints in a Viva notification window: beside the tray icon when a click on it told where it is,
// otherwise where the platform puts notifications. It never takes focus.
type vivaHints struct {
	c   *controller
	w   *app.Window
	inv *app.Invalidator
	h   hintData
}

type hintData struct {
	Style      string   `json:"style"`
	Title      string   `json:"title"`
	Detail     string   `json:"detail"`
	Actions    []string `json:"actions"`
	More       string   `json:"more"`
	Closable   bool     `json:"closable"`
	CloseLabel string   `json:"closeLabel"`
	Progress   bool     `json:"progress"`
	Clickable  bool     `json:"clickable"`
}

const hintWidth = 320

func newVivaHints(c *controller) hintView {
	if os.Getenv("VIVA_HEADLESS") == "1" {
		return nil
	}
	return &vivaHints{c: c}
}

func (v *vivaHints) show(data []byte) {
	var h hintData
	if json.Unmarshal(data, &h) != nil {
		return
	}
	v.h = h
	if v.w != nil {
		v.w.SetSize(hintWidth, v.height())
		v.inv.Invalidate()
		return
	}
	v.inv = &app.Invalidator{}
	theme := windowTheme()
	hovering := false
	w, err := ui.OpenWindow(v.c.a, app.Config{
		Title: "SSM Tunnel", Width: hintWidth, Height: v.height(), WindowMode: app.WindowNotification,
		Invalidator: v.inv,
		OnPointer: func(e gfx.PointerEvent) gfx.EventResult {
			if on := e.Kind != gfx.PointerExit; on != hovering {
				hovering = on
				v.c.a.Post(func() { v.c.hc.hover(on) })
			}
			return gfx.EventResult{}
		},
		OnClosed: func() { v.w = nil },
	}, ui.PageConfig{View: v.view, Theme: &theme})
	if err == nil {
		v.w = w
	}
}

func (v *vivaHints) hide() {
	if v.w != nil {
		v.w.Close()
	}
}

// height estimates the content: Viva windows don't size themselves.
func (v *vivaHints) height() int {
	per := 38 // display columns per line in the text's width
	lines := func(s string) int {
		n := 0
		for _, l := range strings.Split(s, "\n") {
			n += max(1, (displayWidth(l)+per-1)/per)
		}
		return n
	}
	h := 12 + lines(v.h.Title)*17
	if v.h.Detail != "" {
		h += 4 + lines(v.h.Detail)*16
	}
	if len(v.h.Actions) > 0 {
		h += 8 + 22
	}
	if v.h.More != "" {
		h += 4 + 15
	}
	return max(h+12, 44)
}

func (v *vivaHints) view(cx ui.C) {
	th := cx.Theme()
	h := v.h
	act := func(i int) { v.c.a.Post(func() { v.c.hc.action(i) }) }
	body := ui.Row(cx).Fill().Pad(12).Gap(10).Items(ui.Start)
	if h.Clickable {
		body = body.Hit(ui.ID(cx.Part("hint")), h.Title)
	}
	body = body.Children(func() {
		ui.Row(cx).Width(18).Height(18).Shrink(0).Children(func() {
			switch {
			case h.Progress:
				ui.Spinner(cx).Size(16, 16)
			case h.Style == "success":
				icon(cx, "checkmark.circle.fill", 15, th.Success)
			case h.Style == "info":
				icon(cx, "info.circle", 15, th.Primary)
			default:
				icon(cx, "exclamationmark.triangle.fill", 15, th.WarningColor())
			}
		})
		ui.Column(cx).Grow(1).Gap(4).Children(func() {
			ui.Wrap(cx, h.Title).FontSize(13).Bold()
			if h.Detail != "" {
				ui.Wrap(cx, h.Detail).FontSize(12).Muted()
			}
			if len(h.Actions) > 0 {
				ui.Row(cx).Gap(8).MarginTop(2).Children(func() {
					for i, a := range h.Actions {
						if button(cx.KeyInt(i), a).Secondary().Small().Clicked() {
							act(i)
						}
					}
				})
			}
			if h.More != "" {
				ui.Text(cx, h.More).FontSize(11).Muted()
			}
		})
		if h.Closable {
			cc := cx.Part("close")
			if ui.Button(cc, h.CloseLabel).Ghost().Size(16, 16).PadX(0).Children(func() {
				icon(cc, "xmark", 10, th.MutedForeground)
			}).Clicked() {
				act(-1)
			}
		}
	})
	if h.Clickable && body.Clicked() {
		act(-2)
	}
}
