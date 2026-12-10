package main

import (
	"math"

	"github.com/vivaui/viva/app"
)

// The tray icon for Viva's status item (platforms without a native tray backend): the tunnel shape of
// the tray icon's drawing (tray_darwin.m draws the same on macOS), rasterized into a template bitmap.

// trayIconState selects the tray icon: idle, connected (a filled port), working (the dots move), copied (a check).
type trayIconState struct {
	connected, working, copied, down bool
	phase                            int
}

// trayIcon rasterizes the tray icon's drawing (22×16 points) at 2× into a square template bitmap: only alpha, the
// platform tints it to suit the bar.
func trayIcon(s trayIconState) app.StatusIcon {
	const n = 44     // pixels; 22 points at 2×
	const scale = 2  // pixels per point
	const yOff = 3.0 // points: centers the 16-point-high drawing in the 22-point square
	alpha := make([]float64, n*n)
	// The drawing has y up from the bottom (as AppKit); the bitmap's rows go down.
	px := func(x, y float64) (float64, float64) { return x * scale, (22 - (y + yOff)) * scale }
	stroke := func(pts [][2]float64, width float64) {
		for i := 0; i+1 < len(pts); i++ {
			x1, y1 := px(pts[i][0], pts[i][1])
			x2, y2 := px(pts[i+1][0], pts[i+1][1])
			drawSegment(alpha, n, x1, y1, x2, y2, width*scale/2)
		}
	}
	disc := func(cx, cy, r float64) {
		x, y := px(cx, cy)
		drawDisc(alpha, n, x, y, r*scale)
	}
	const ground, cx, r, wall = 2.6, 6.0, 4.4, 3.4
	arch := [][2]float64{{cx - r, ground}, {cx - r, ground + wall}}
	for i := 0; i <= 16; i++ { // the half circle over the walls
		a := math.Pi - math.Pi*float64(i)/16
		arch = append(arch, [2]float64{cx + r*math.Cos(a), ground + wall + r*math.Sin(a)})
	}
	arch = append(arch, [2]float64{cx + r, ground})
	stroke(arch, 1.6)
	stroke([][2]float64{{0.6, ground}, {11.4, ground}}, 1.2)
	const y = 5.6
	stroke([][2]float64{{cx - 1.6, y}, {cx + r + 0.6, y}}, 1.5)
	shift := 0.0
	if s.working {
		shift = float64(s.phase%3) * 0.6
	}
	for i := 0; i < 2; i++ {
		disc(12.0+float64(i)*2.2+shift, y, 0.8)
	}
	switch {
	case s.copied:
		stroke([][2]float64{{17.0, y}, {18.9, y - 2.1}, {21.0, y + 3.0}}, 1.6)
	case s.connected:
		disc(19.2, y, 2.6)
	default:
		// The port as a ring.
		var ring [][2]float64
		for i := 0; i <= 24; i++ {
			a := 2 * math.Pi * float64(i) / 24
			ring = append(ring, [2]float64{19.2 + 2.0*math.Cos(a), y + 2.0*math.Sin(a)})
		}
		stroke(ring, 1.2)
	}
	rgba := make([]byte, n*n*4)
	for i, a := range alpha {
		rgba[i*4+3] = byte(math.Min(1, a) * 255)
	}
	return app.StatusIcon{Size: n, RGBA: rgba, Template: true}
}

// drawSegment adds an anti-aliased round-capped line of half width hw.
func drawSegment(alpha []float64, n int, x1, y1, x2, y2, hw float64) {
	minX, maxX := int(math.Min(x1, x2)-hw-1), int(math.Max(x1, x2)+hw+1)
	minY, maxY := int(math.Min(y1, y2)-hw-1), int(math.Max(y1, y2)+hw+1)
	dx, dy := x2-x1, y2-y1
	l2 := dx*dx + dy*dy
	for py := max(0, minY); py <= min(n-1, maxY); py++ {
		for px := max(0, minX); px <= min(n-1, maxX); px++ {
			cx, cy := float64(px)+0.5, float64(py)+0.5
			t := 0.0
			if l2 > 0 {
				t = math.Max(0, math.Min(1, ((cx-x1)*dx+(cy-y1)*dy)/l2))
			}
			d := math.Hypot(cx-(x1+t*dx), cy-(y1+t*dy))
			if c := hw + 0.5 - d; c > 0 {
				alpha[py*n+px] = math.Max(alpha[py*n+px], math.Min(1, c))
			}
		}
	}
}

// drawDisc adds an anti-aliased filled circle.
func drawDisc(alpha []float64, n int, cx, cy, r float64) { drawSegment(alpha, n, cx, cy, cx, cy, r) }
