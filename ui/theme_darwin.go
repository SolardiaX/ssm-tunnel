package main

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit
#include <stdlib.h>
#include "theme_darwin.h"
*/
import "C"

import (
	"os"
	"unsafe"

	"github.com/vivaui/viva/gfx"
)

// nativeColors are the system colors of the current appearance (light or dark, the user's accent color).
func nativeColors() (palette, bool) {
	var raw [C.SSMT_COLORS * 4]C.double
	dark := C.ssmtSystemColors(&raw[0]) != 0
	col := func(i int) gfx.Color {
		return gfx.Color{Red: float32(raw[i*4]), Green: float32(raw[i*4+1]), Blue: float32(raw[i*4+2]), Alpha: float32(raw[i*4+3])}
	}
	return palette{
		window: col(0), label: col(1), secondary: col(2), tertiary: col(3), separator: col(4), accent: col(5), link: col(6),
		green: col(7), orange: col(8), red: col(9), control: col(10), text: col(11), selection: col(12), quaternary: col(13),
	}, dark
}

// appIcon is the app's icon at size points (twice the pixels, for Retina screens).
func appIcon(size int) (gfx.Bitmap, bool) {
	px := size * 2
	pix := make([]byte, px*px*4)
	if C.ssmtAppIcon((*C.uchar)(unsafe.Pointer(&pix[0])), C.int(px)) == 0 {
		return gfx.Bitmap{}, false
	}
	return gfx.Bitmap{Pix: pix, Width: px, Height: px, Stride: px * 4, ID: 0x55dd1c0}, true
}

// windowMaterial gives the windows titled title the system window background (see windowTheme).
func windowMaterial(title string) bool {
	ct := C.CString(title)
	defer C.free(unsafe.Pointer(ct))
	C.ssmtWindowMaterial(ct)
	return true
}

const nativeMaterial = true

// nativeAlert shows d as an NSAlert and reports whether it was confirmed. It runs modally: the
// event loop waits until it is answered.
func nativeAlert(d dialog) (ok, shown bool) {
	if os.Getenv("VIVA_HEADLESS") != "" {
		return false, false // headless tests drive Viva's dialog instead
	}
	cs := func(s string) *C.char { return C.CString(s) }
	title, body, okTitle := cs(d.title), cs(d.body), cs(d.ok)
	defer C.free(unsafe.Pointer(title))
	defer C.free(unsafe.Pointer(body))
	defer C.free(unsafe.Pointer(okTitle))
	var cancel *C.char
	if !d.info {
		cancel = cs(L("button.cancel"))
		defer C.free(unsafe.Pointer(cancel))
	}
	return C.ssmtAlert(title, body, okTitle, cancel) != 0, true
}

var symbols = map[symbolKey]gfx.Bitmap{}

type symbolKey struct {
	name   string
	points float32
	color  gfx.Color
}

// symbol is an SF Symbol in color, in a square box of 1.3 × points (twice the pixels, for Retina screens).
func symbol(name string, points float32, color gfx.Color) (gfx.Bitmap, bool) {
	k := symbolKey{name, points, color}
	if b, ok := symbols[k]; ok {
		return b, b.Pix != nil
	}
	px := int(points*1.3*2 + 0.5)
	pix := make([]byte, px*px*4)
	cn := C.CString(name)
	defer C.free(unsafe.Pointer(cn))
	ok := C.ssmtSymbol(cn, C.double(points), C.double(color.Red), C.double(color.Green), C.double(color.Blue), C.double(color.Alpha),
		(*C.uchar)(unsafe.Pointer(&pix[0])), C.int(px)) != 0
	b := gfx.Bitmap{}
	if ok {
		b = gfx.Bitmap{Pix: pix, Width: px, Height: px, Stride: px * 4, ID: 0x55dd2000 + uint64(len(symbols))}
	}
	symbols[k] = b
	return b, ok
}
