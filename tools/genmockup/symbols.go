package main

import (
	"sort"
	"strings"
)

// ---------------------------------------------------------------------------- SF Symbols
// Inline SVG stand-ins for the SF Symbols the app uses (names as in the Swift code).
// 16x16 viewBox, drawn in currentColor; ".circle.fill" symbols get a white glyph (palette colors in UI.symbol).

func ring(r, w, extra string) string {
	return `<circle cx="8" cy="8" r="` + r + `" fill="none" stroke="currentColor" stroke-width="` + w + `" ` + extra + `/>`
}

var plainRing = ring("6.2", "1.3", "")

// trayBase is TrayIcon.swift's drawing (a 22x16 template, y flipped for SVG), scaled into the 16x16 box.
const trayBase = `<g transform="translate(0 2.18) scale(0.727)" fill="none" stroke="currentColor" stroke-linecap="round">` +
	`<path d="M1.6 13.4V10A4.4 4.4 0 0 1 10.4 10V13.4" stroke-width="1.6" stroke-linecap="butt" stroke-linejoin="round"/>` +
	`<path d="M0.6 13.4H11.4" stroke-width="1.2"/><path d="M4.4 10.4H11" stroke-width="1.5"/>` +
	`<circle cx="12" cy="10.4" r="0.8" fill="currentColor" stroke="none"/><circle cx="14.2" cy="10.4" r="0.8" fill="currentColor" stroke="none"/>`

var symbols = map[string]string{
	// The menu bar icon (TrayIcon.swift): hollow port when idle, filled when a tunnel is connected.
	"tray.idle":      trayBase + `<circle cx="19.2" cy="10.4" r="1.9" stroke-width="1.4"/></g>`,
	"tray.connected": trayBase + `<circle cx="19.2" cy="10.4" r="2.6" fill="currentColor" stroke="none"/></g>`,
	"circle.fill":    `<circle cx="8" cy="8" r="6.6" fill="currentColor"/>`,
	"circle":         plainRing,
	"circle.dotted":  ring("6.2", "1.7", `stroke-linecap="round" stroke-dasharray="0.01 2.73"`),
	"circle.dashed":  ring("6.2", "1.3", `stroke-dasharray="2.6 1.3"`),
	"arrow.triangle.2.circlepath": `<g fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round">` +
		`<path d="M2.6 7.2A5.5 5.5 0 0 1 12.4 4.6"/><path d="M13.4 8.8A5.5 5.5 0 0 1 3.6 11.4"/></g>` +
		`<path d="M13.6 1.9v4.2h-4.2z M2.4 14.1V9.9h4.2z" fill="currentColor"/>`,
	"exclamationmark.triangle.fill": `<path d="M8 1.4c.5 0 .9.3 1.2.8l6 10.7c.5.9-.1 1.9-1.1 1.9H1.9c-1 0-1.6-1-1.1-1.9l6-10.7c.3-.5.7-.8 1.2-.8z" fill="currentColor"/>` +
		`<rect x="7.2" y="5" width="1.6" height="5" rx=".8" fill="#fff"/><circle cx="8" cy="12" r=".95" fill="#fff"/>`,
	"exclamationmark.triangle": `<path d="M8 1.9 14.6 13.6H1.4z" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linejoin="round"/>` +
		`<rect x="7.35" y="5.6" width="1.3" height="4.4" rx=".65" fill="currentColor"/><circle cx="8" cy="11.7" r=".8" fill="currentColor"/>`,
	"nosign":       ring("6.2", "1.4", "") + `<path d="M3.7 3.7 12.3 12.3" stroke="currentColor" stroke-width="1.4"/>`,
	"slash.circle": ring("6.2", "1.3", "") + `<path d="M10.7 4.2 5.3 11.8" stroke="currentColor" stroke-width="1.3" stroke-linecap="round"/>`,
	"checkmark.circle.fill": `<circle cx="8" cy="8" r="6.8" fill="currentColor"/>` +
		`<path d="M4.9 8.2 7.1 10.4 11.2 5.8" fill="none" stroke="#fff" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>`,
	"checkmark.circle": plainRing + `<path d="M4.9 8.2 7.1 10.4 11.2 5.8" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" stroke-linejoin="round"/>`,
	"exclamationmark.circle.fill": `<circle cx="8" cy="8" r="6.8" fill="currentColor"/>` +
		`<rect x="7.2" y="3.8" width="1.6" height="5.4" rx=".8" fill="#fff"/><circle cx="8" cy="11.4" r=".95" fill="#fff"/>`,
	"ellipsis.circle.fill": `<circle cx="8" cy="8" r="6.8" fill="currentColor"/>` +
		`<circle cx="4.9" cy="8" r="1" fill="#fff"/><circle cx="8" cy="8" r="1" fill="#fff"/><circle cx="11.1" cy="8" r="1" fill="#fff"/>`,
	"xmark.circle":           plainRing + `<path d="M5.6 5.6 10.4 10.4M10.4 5.6 5.6 10.4" stroke="currentColor" stroke-width="1.3" stroke-linecap="round"/>`,
	"play.circle":            plainRing + `<path d="M6.5 5.2v5.6l4.6-2.8z" fill="currentColor"/>`,
	"stop.circle":            plainRing + `<rect x="5.6" y="5.6" width="4.8" height="4.8" rx=".8" fill="currentColor"/>`,
	"bolt.horizontal.circle": plainRing + `<path d="M3.9 8.6 7.4 6.2v1.5h4.7L8.6 10.1V8.6z" fill="currentColor"/>`,
	"person.2": `<g fill="none" stroke="currentColor" stroke-width="1.2"><circle cx="5.8" cy="5.4" r="2.3"/>` +
		`<path d="M1.6 13.2c.3-2.4 2-3.7 4.2-3.7s3.9 1.3 4.2 3.7z"/><circle cx="11" cy="5" r="1.9"/>` +
		`<path d="M11.4 9.1c1.9.1 3 1.3 3.2 3.4h-2.9"/></g>`,
	"terminal": `<rect x="1.6" y="2.6" width="12.8" height="10.8" rx="2.2" fill="none" stroke="currentColor" stroke-width="1.2"/>` +
		`<path d="M4.4 6.1 6.5 8 4.4 9.9M7.6 10.2h3.6" fill="none" stroke="currentColor" stroke-width="1.2" stroke-linecap="round" stroke-linejoin="round"/>`,
	"gearshape": `<circle cx="8" cy="8" r="5.1" fill="none" stroke="currentColor" stroke-width="2.6" stroke-dasharray="2 2"/>` +
		`<circle cx="8" cy="8" r="4.1" fill="none" stroke="currentColor" stroke-width="1.2"/><circle cx="8" cy="8" r="1.6" fill="none" stroke="currentColor" stroke-width="1.1"/>`,
	"info.circle": plainRing + `<rect x="7.35" y="7" width="1.3" height="4.6" rx=".65" fill="currentColor"/><circle cx="8" cy="5" r=".85" fill="currentColor"/>`,
	"power": `<path d="M5.1 4.1A5.3 5.3 0 1 0 10.9 4.1" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"/>` +
		`<path d="M8 1.6v6" stroke="currentColor" stroke-width="1.4" stroke-linecap="round"/>`,
	"doc.on.doc": `<g fill="none" stroke="currentColor" stroke-width="1.15"><rect x="5.2" y="1.6" width="8.4" height="10" rx="1.6"/>` +
		`<path d="M3.6 4.4h-.4A1.6 1.6 0 0 0 2.4 6v7.2c0 .9.7 1.4 1.6 1.4h5.6c.9 0 1.6-.6 1.6-1.4v-.3"/></g>`,
	"doc.on.clipboard": `<g fill="none" stroke="currentColor" stroke-width="1.15"><path d="M5 2.6H3.6c-.9 0-1.6.7-1.6 1.6v8.8c0 .9.7 1.6 1.6 1.6h3"/>` +
		`<rect x="5" y="1.4" width="5" height="2.4" rx="1"/><rect x="7.6" y="6" width="6.6" height="8.4" rx="1.4"/></g>`,
	"checkmark.seal.fill": `<path d="M8 .9l1.7 1.3 2.1-.2.6 2 1.8 1.1-.7 2 .7 2-1.8 1.1-.6 2-2.1-.2L8 15.1 6.3 13.8l-2.1.2-.6-2L1.8 10.9l.7-2-.7-2 1.8-1.1.6-2 2.1.2z" fill="currentColor"/>` +
		`<path d="M5.2 8.1 7.1 10 10.8 6.2" fill="none" stroke="#fff" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"/>`,
	"arrow.up.forward.square": `<rect x="2" y="2" width="12" height="12" rx="2.6" fill="none" stroke="currentColor" stroke-width="1.2"/>` +
		`<path d="M6 10 10.2 5.8M6.6 5.6h3.8v3.8" fill="none" stroke="currentColor" stroke-width="1.2" stroke-linecap="round" stroke-linejoin="round"/>`,
	"chevron.right": `<path d="M6 3.5 10.5 8 6 12.5" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>`,
	"checkmark":     `<path d="M3.4 8.4 6.6 11.6 12.6 4.6" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/>`,
	"minus":         `<path d="M4 8h8" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"/>`,
}

// sprite is the hidden <svg> that defines every symbol once; rows reference them with <use>.
func sprite() string {
	names := make([]string, 0, len(symbols))
	for n := range symbols {
		names = append(names, n)
	}
	sort.Strings(names)
	out := []string{`<svg width="0" height="0" style="position:absolute" aria-hidden="true">`}
	for _, n := range names {
		out = append(out, `<symbol id="sf-`+n+`" viewBox="0 0 16 16">`+symbols[n]+`</symbol>`)
	}
	out = append(out, "</svg>")
	return strings.Join(out, "\n")
}

// sf renders one symbol; color is a k-* palette class.
func sf(name, color, cls string) string {
	if _, ok := symbols[name]; !ok {
		fail("no SVG for SF Symbol %s", name)
	}
	return `<svg class="` + cls + ` k-` + color + `" aria-label="` + esc(name) + `"><use href="#sf-` + name + `"/></svg>`
}
