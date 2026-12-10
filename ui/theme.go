package main

import (
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
)

// The windows' look: the platform's own colors and control sizes (on macOS the AppKit system colors, 13-point text,
// small push buttons), so they read like AppKit windows rather than like a web page.

type palette struct {
	window, label, secondary, tertiary, quaternary, separator  gfx.Color
	accent, link, green, orange, red, control, text, selection gfx.Color
}

func systemDark() bool { return app.SystemAppearance() == app.AppearanceDark }

// over is c at its alpha (times a) over the opaque bg.
func over(c gfx.Color, a float32, bg gfx.Color) gfx.Color {
	a *= c.Alpha
	mix := func(x, y float32) float32 { return x*a + y*(1-a) }
	return gfx.Color{Red: mix(c.Red, bg.Red), Green: mix(c.Green, bg.Green), Blue: mix(c.Blue, bg.Blue), Alpha: 1}
}

// windowTheme is the theme of every Viva window.
func windowTheme() gfx.Theme {
	p, dark := nativeColors()
	t := gfx.LightTheme()
	if dark {
		t = gfx.DarkTheme()
	}
	bg := p.window
	// Over the window material (macOS) shades are translucent, so its desktop tint shows through as in AppKit.
	shade := func(a float32) gfx.Color {
		if nativeMaterial {
			return p.label.WithAlpha(a * p.label.Alpha)
		}
		return over(p.label, a, bg)
	}
	white := gfx.RGB(255, 255, 255)
	t.Background, t.Foreground = bg, p.label
	t.Card, t.CardForeground, t.CardElevated = over(p.label, 0.05, bg), p.label, over(p.label, 0.08, bg)
	t.Popover, t.PopoverForeground = over(p.label, 0.08, bg), p.label
	// Muted is the shade of a section (the label color at 5%, as AppKit grouped boxes); its text is secondary.
	t.Muted, t.MutedForeground = shade(0.05), p.secondary
	t.Border = over(p.separator, 1, bg)
	t.Hover = shade(0.08)
	t.Input = p.text
	t.Primary, t.PrimaryForeground = p.accent, white
	t.Selection, t.SelectionForeground = p.selection, p.label
	// A push button: light gray on dark, white on light.
	if dark {
		t.Secondary = white.WithAlpha(0.20)
		if !nativeMaterial {
			t.Secondary = over(white, 0.20, bg)
		}
	} else {
		t.Secondary = white
	}
	t.SecondaryForeground = p.label
	t.Accent, t.AccentForeground = shade(0.10), p.label
	t.Ring = p.accent.WithAlpha(0.5)
	t.Success, t.Danger, t.Warning = p.green, p.red, p.orange
	t.DangerForeground = white
	// AppKit's regular controls: 13-point text, 22-point push buttons with a 5-point radius.
	t.Metrics.ControlHeight = 22
	t.Metrics.RadiusControl = 5
	t.Metrics.RadiusSurface = 8
	t.Metrics.FontSizeS = 11
	t.Metrics.FontSizeM = 13
	t.Metrics.FontSizeL = 17
	t.Metrics.PadControlX = 10
	t.Metrics.PadSurface = 12
	t.Metrics.GapItem = 6
	return t
}
