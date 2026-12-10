//go:build !darwin

package main

import "github.com/vivaui/viva/gfx"

// Elsewhere the windows use Viva's own light and dark themes, with AppKit's sizes from windowTheme.
func nativeColors() (palette, bool) {
	dark := systemDark()
	t := gfx.LightTheme()
	if dark {
		t = gfx.DarkTheme()
	}
	return palette{window: t.Background, label: t.Foreground, secondary: t.MutedForeground, tertiary: t.MutedForeground,
		separator: t.Border, accent: t.Primary, link: t.Primary, green: t.Success, orange: t.Warning, red: t.Danger,
		control: t.Secondary, text: t.Input, selection: t.Selection, quaternary: t.Border}, dark
}

func windowMaterial(string) bool { return false }

const nativeMaterial = false

func nativeAlert(dialog) (ok, shown bool)                  { return false, false }
func symbol(string, float32, gfx.Color) (gfx.Bitmap, bool) { return gfx.Bitmap{}, false }
