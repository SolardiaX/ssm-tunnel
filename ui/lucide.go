package main

import (
	"math"

	"github.com/vivaui/viva/gfx"
)

// Lucide icons (ISC license, https://lucide.dev) for the SF Symbols the UI names, where the platform has none.
// Lucide draws on a 24-unit grid with 2-unit round strokes; circles and rounded corners are cubic curves here.

const kappa = 0.5523 // a quarter circle as a cubic curve

func circle(cx, cy, r float32) []gfx.PathCommand {
	k := r * kappa
	return []gfx.PathCommand{
		gfx.MoveTo(cx+r, cy),
		gfx.CubicTo(cx+r, cy+k, cx+k, cy+r, cx, cy+r),
		gfx.CubicTo(cx-k, cy+r, cx-r, cy+k, cx-r, cy),
		gfx.CubicTo(cx-r, cy-k, cx-k, cy-r, cx, cy-r),
		gfx.CubicTo(cx+k, cy-r, cx+r, cy-k, cx+r, cy),
		gfx.ClosePath(),
	}
}

func line(x1, y1, x2, y2 float32) []gfx.PathCommand {
	return []gfx.PathCommand{gfx.MoveTo(x1, y1), gfx.LineTo(x2, y2)}
}

// dot is Lucide's "h.01": a point the round cap makes round.
func dot(x, y float32) []gfx.PathCommand { return line(x, y, x+0.01, y) }

func join(parts ...[]gfx.PathCommand) []gfx.PathCommand {
	var out []gfx.PathCommand
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func stroked(cmds ...[]gfx.PathCommand) gfx.Icon {
	return gfx.Icon{ViewBox: 24, Stroke: 2, Cap: gfx.CapRound, Join: gfx.JoinRound, Commands: join(cmds...)}
}

// roundRect is a rectangle with corner radius r.
func roundRect(x, y, w, h, r float32) []gfx.PathCommand {
	k := r * kappa
	return []gfx.PathCommand{
		gfx.MoveTo(x+r, y), gfx.LineTo(x+w-r, y), gfx.CubicTo(x+w-r+k, y, x+w, y+r-k, x+w, y+r),
		gfx.LineTo(x+w, y+h-r), gfx.CubicTo(x+w, y+h-r+k, x+w-r+k, y+h, x+w-r, y+h),
		gfx.LineTo(x+r, y+h), gfx.CubicTo(x+r-k, y+h, x, y+h-r+k, x, y+h-r),
		gfx.LineTo(x, y+r), gfx.CubicTo(x, y+r-k, x+r-k, y, x+r, y), gfx.ClosePath(),
	}
}

var (
	ring        = circle(12, 12, 10)
	circleCheck = stroked(ring, []gfx.PathCommand{gfx.MoveTo(9, 12), gfx.LineTo(11, 14), gfx.LineTo(15, 10)})
	circleAlert = stroked(ring, line(12, 8, 12, 12), dot(12, 16))
	triangle    = stroked([]gfx.PathCommand{gfx.MoveTo(10.3, 3.9), gfx.LineTo(1.8, 18), gfx.CubicTo(1.1, 19.3, 2, 21, 3.5, 21),
		gfx.LineTo(20.5, 21), gfx.CubicTo(22, 21, 22.9, 19.3, 22.2, 18), gfx.LineTo(13.7, 3.9), gfx.CubicTo(12.9, 2.6, 11.1, 2.6, 10.3, 3.9),
		gfx.ClosePath()}, line(12, 9, 12, 13), dot(12, 17))
	lucide = map[string]gfx.Icon{
		"checkmark.circle.fill":         circleCheck,
		"checkmark.seal.fill":           circleCheck,
		"exclamationmark.circle.fill":   circleAlert,
		"exclamationmark.triangle.fill": triangle,
		"info.circle":                   stroked(ring, line(12, 16, 12, 12), dot(12, 8)),
		"xmark.circle.fill":             stroked(ring, line(15, 9, 9, 15), line(9, 9, 15, 15)),
		"xmark.circle":                  stroked(ring, line(15, 9, 9, 15), line(9, 9, 15, 15)),
		"stop.circle":                   stroked(ring, roundRect(9, 9, 6, 6, 1)),
		"xmark":                         stroked(line(18, 6, 6, 18), line(6, 6, 18, 18)),
		"circle.fill":                   {ViewBox: 24, Commands: circle(12, 12, 6)},
		"circle.dashed":                 stroked(circle(12, 12, 9)),
		"circle.dotted":                 stroked(circle(12, 12, 9)),
		"slash.circle":                  stroked(ring, line(4.9, 4.9, 19.1, 19.1)),
		"play.circle":                   stroked(ring, []gfx.PathCommand{gfx.MoveTo(10, 8), gfx.LineTo(16, 12), gfx.LineTo(10, 16), gfx.ClosePath()}),
		"ellipsis.circle.fill":          stroked(ring, dot(7, 12), dot(12, 12), dot(17, 12)),
		"bolt.horizontal.circle":        stroked(ring, []gfx.PathCommand{gfx.MoveTo(13, 7), gfx.LineTo(9, 12.5), gfx.LineTo(15, 11.5), gfx.LineTo(11, 17)}),
		"doc.on.doc": stroked(roundRect(8, 8, 14, 14, 2), []gfx.PathCommand{gfx.MoveTo(4, 16), gfx.CubicTo(2.9, 16, 2, 15.1, 2, 14),
			gfx.LineTo(2, 4), gfx.CubicTo(2, 2.9, 2.9, 2, 4, 2), gfx.LineTo(14, 2), gfx.CubicTo(15.1, 2, 16, 2.9, 16, 4)}),
		"arrow.up.forward.square": stroked([]gfx.PathCommand{gfx.MoveTo(21, 13), gfx.LineTo(21, 19), gfx.CubicTo(21, 20.1, 20.1, 21, 19, 21),
			gfx.LineTo(5, 21), gfx.CubicTo(3.9, 21, 3, 20.1, 3, 19), gfx.LineTo(3, 5), gfx.CubicTo(3, 3.9, 3.9, 3, 5, 3), gfx.LineTo(11, 3)},
			line(21, 3, 12, 12), []gfx.PathCommand{gfx.MoveTo(15, 3), gfx.LineTo(21, 3), gfx.LineTo(21, 9)}),
	}
)

func init() { lucide["doc.on.clipboard"] = lucide["doc.on.doc"] }

// arc is the arc of the circle at (cx, cy) with radius r from angle a0 to a1 (degrees, clockwise on screen from the
// positive x axis), as cubic curves of at most 90 degrees; it starts with a MoveTo unless cont.
func arc(cx, cy, r, a0, a1 float32, cont bool) []gfx.PathCommand {
	rad := func(d float32) float64 { return float64(d) * math.Pi / 180 }
	n := int(math.Ceil(math.Abs(float64(a1-a0)) / 90))
	n = max(n, 1)
	step := (a1 - a0) / float32(n)
	k := float32(4.0/3.0*math.Tan(rad(step)/4)) * r
	pt := func(a float32) (float32, float32) {
		return cx + r*float32(math.Cos(rad(a))), cy + r*float32(math.Sin(rad(a)))
	}
	var out []gfx.PathCommand
	x0, y0 := pt(a0)
	if cont {
		out = append(out, gfx.LineTo(x0, y0))
	} else {
		out = append(out, gfx.MoveTo(x0, y0))
	}
	for i := 0; i < n; i++ {
		a, b := a0+step*float32(i), a0+step*float32(i+1)
		xa, ya := pt(a)
		xb, yb := pt(b)
		sa, ca := float32(math.Sin(rad(a))), float32(math.Cos(rad(a)))
		sb, cb := float32(math.Sin(rad(b))), float32(math.Cos(rad(b)))
		out = append(out, gfx.CubicTo(xa-k*sa, ya+k*ca, xb+k*sb, yb-k*cb, xb, yb))
	}
	return out
}

func poly(pts ...float32) []gfx.PathCommand {
	out := []gfx.PathCommand{gfx.MoveTo(pts[0], pts[1])}
	for i := 2; i+1 < len(pts); i += 2 {
		out = append(out, gfx.LineTo(pts[i], pts[i+1]))
	}
	return out
}

func init() {
	gear := [][]gfx.PathCommand{circle(12, 12, 3), circle(12, 12, 7)}
	for i := 0; i < 8; i++ {
		a := float64(i) * math.Pi / 4
		c, s := float32(math.Cos(a)), float32(math.Sin(a))
		gear = append(gear, line(12+7*c, 12+7*s, 12+9.5*c, 12+9.5*s))
	}
	more := map[string]gfx.Icon{
		"circle":    stroked(circle(12, 12, 9)),
		"nosign":    lucide["slash.circle"],
		"power":     stroked(line(12, 2, 12, 12), arc(12, 13, 9, -48, 228, false)),
		"terminal":  stroked(roundRect(3, 3, 18, 18, 2), poly(7, 9, 10, 12, 7, 15), line(12, 15, 16, 15)),
		"gearshape": stroked(gear...),
		"person.2": stroked(circle(9, 7, 4), arc(9, 21, 6, 180, 360, false),
			arc(17.5, 7, 3.5, -70, 70, false), arc(16, 21, 5.5, 240, 360, false)),
		"arrow.triangle.2.circlepath": stroked(arc(12, 12, 9, 180, 315, false), poly(21, 3, 21, 8, 16, 8),
			arc(12, 12, 9, 0, 135, false), poly(3, 21, 3, 16, 8, 16)),
		"key": stroked(circle(7.5, 15.5, 5.5), line(11.4, 11.6, 21, 2), poly(15.5, 7.5, 18.5, 10.5, 22, 7, 19, 4)),
	}
	for k, v := range more {
		lucide[k] = v
	}
}
