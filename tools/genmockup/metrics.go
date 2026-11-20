package main

import (
	"strings"
	"unicode"
)

// ---------------------------------------------------------------------------- text metrics
// AppKit computes tab stops from the measured width of each column (UI.tabs). We can't measure
// here, so estimate SF Pro / SF Mono advances generously; the result is the same tab-stop layout.

const (
	narrowChars = "iljI.,:;'|!()[]` "
	semiChars   = "frt-/"
	wideChars   = "mwMW@%"
)

// eastAsianWide reports the ranges UI.displayWidth treats as two columns.
func eastAsianWide(o rune) bool {
	return (0x1100 <= o && o <= 0x115F) || (0x2E80 <= o && o <= 0xA4CF) || (0xAC00 <= o && o <= 0xD7A3) ||
		(0xF900 <= o && o <= 0xFAFF) || (0xFE30 <= o && o <= 0xFE4F) || (0xFF00 <= o && o <= 0xFF60) ||
		(0xFFE0 <= o && o <= 0xFFE6)
}

// pyIsUpper mirrors Python's str.isupper() for one character (the Unicode Uppercase property).
func pyIsUpper(r rune) bool {
	return unicode.IsUpper(r) || unicode.Is(unicode.Other_Uppercase, r)
}

// digitType holds the BMP characters with Unicode Numeric_Type=Digit (superscripts, circled
// digits, ...), which Python's str.isdigit() accepts besides decimal digits.
var digitType = &unicode.RangeTable{R16: []unicode.Range16{
	{0x00B2, 0x00B3, 1}, {0x00B9, 0x00B9, 1}, {0x1369, 0x1371, 1}, {0x19DA, 0x19DA, 1},
	{0x2070, 0x2070, 1}, {0x2074, 0x2079, 1}, {0x2080, 0x2089, 1}, {0x2460, 0x2468, 1},
	{0x2474, 0x247C, 1}, {0x2488, 0x2490, 1}, {0x24EA, 0x24EA, 1}, {0x24F5, 0x24FD, 1},
	{0x24FF, 0x24FF, 1}, {0x2776, 0x277E, 1}, {0x2780, 0x2788, 1}, {0x278A, 0x2792, 1},
}}

// pyIsDigit mirrors Python's str.isdigit() for one character.
func pyIsDigit(r rune) bool {
	return unicode.IsDigit(r) || unicode.Is(digitType, r)
}

func charW(ch rune, size float64, mono bool) float64 {
	switch {
	case eastAsianWide(ch):
		return size * 1.0
	case mono:
		return size * 0.61
	case strings.ContainsRune(narrowChars, ch):
		return size * 0.27
	case strings.ContainsRune(semiChars, ch):
		return size * 0.38
	case strings.ContainsRune(wideChars, ch):
		return size * 0.86
	case pyIsUpper(ch):
		return size * 0.67
	case pyIsDigit(ch):
		return size * 0.6
	}
	return size * 0.55
}

type font struct {
	size float64
	mono bool
	k    float64
}

var fonts = map[string]font{
	"menu":  {13, false, 1.0},
	"bold":  {13, false, 1.06},
	"mono":  {12, true, 1.0},
	"small": {11, false, 1.0},
}

// textW estimates the width of s in points. The float operations run in the same order as in
// the Python version so the rounding (and therefore the output) is identical.
func textW(s, fontName string) int {
	f := fonts[fontName]
	sum := 0.0
	for _, c := range s {
		sum += charW(c, f.size, f.mono)
	}
	return int(sum*f.k*1.04 + 0.999)
}

// cell is one measured text of a column: the text and its font name.
type cell struct{ text, font string }

// tabs ports UI.tabs: tab stops per column, the widest content of the column plus a gap.
func tabs(columns [][]cell, gap, minimum int) []int {
	x := 0
	var out []int
	for _, col := range columns {
		w := minimum
		for _, c := range col {
			w = max(w, textW(c.text, c.font))
		}
		x += w + gap
		out = append(out, x)
	}
	return out
}

// short ports UI.short: one menu line, unchanged if it fits; otherwise cut at the first clause
// break or after mx characters.
func short(s string, mx int) string {
	line := []rune(strings.SplitN(s, "\n", 2)[0])
	if len(line) <= mx {
		return string(line)
	}
	for i, c := range line {
		if strings.ContainsRune("，。；：（(;:", c) {
			if 6 <= i && i <= mx {
				return string(line[:i]) + "…"
			}
			break
		}
	}
	return string(line[:mx]) + "…"
}

// displayWidth ports UI.displayWidth: East Asian wide characters count as two columns.
func displayWidth(s string) int {
	n := 0
	for _, c := range s {
		if eastAsianWide(c) {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// duration30m is UI.duration(1800) as DateComponentsFormatter writes it.
var duration30m = map[string]string{"en": "30 minutes", "zh": "30分钟"}
