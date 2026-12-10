//go:build darwin

package main

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit
#include <stdlib.h>
#include "tray_darwin.h"
*/
import "C"

import (
	"os"
	"unsafe"
)

// nativeTray is the macOS tray: an NSStatusItem with an NSMenu (tray_darwin.m), so the menu looks and behaves as the
// system's own: hover, submenus, ⌥ alternates, keyboard navigation, the menu material.
type nativeTray struct{}

// theTray receives the menu's callbacks; there is one tray per process.
var theTray *controller

func newTray(c *controller) (tray, error) {
	if os.Getenv("VIVA_HEADLESS") == "1" {
		return newVivaTray(c) // no AppKit in the headless test host
	}
	theTray = c
	C.ssmtTrayStart()
	return nativeTray{}, nil
}

func (nativeTray) setMenu(json []byte) bool {
	s := C.CString(string(json))
	defer C.free(unsafe.Pointer(s))
	return C.ssmtTraySetMenu(s) != 0
}

func (nativeTray) setIcon(s trayIconState) {
	state := 0
	switch {
	case s.down:
		state = 4
	case s.copied:
		state = 3
	case s.working:
		state = 2
	case s.connected:
		state = 1
	}
	C.ssmtTraySetIcon(C.int(state), C.int(s.phase))
}

func (nativeTray) open() { C.ssmtTrayOpen() }

//export ssmtGoChosen
func ssmtGoChosen(id C.longlong) {
	if c := theTray; c != nil {
		c.a.Post(func() { c.choose(int64(id)) })
	}
}

//export ssmtGoMenuOpened
func ssmtGoMenuOpened() {
	if c := theTray; c != nil {
		c.a.Post(c.menuOpened)
	}
}

//export ssmtGoMenuClosed
func ssmtGoMenuClosed() {
	if c := theTray; c != nil {
		c.a.Post(c.menuClosed)
	}
}

// trayShot captures the menu, or the submenu at sub ("web-1/Connection Info"), to out and exits (README screenshots).
func trayShot(out, sub string) {
	co, cs := C.CString(out), C.CString(sub)
	defer C.free(unsafe.Pointer(co))
	defer C.free(unsafe.Pointer(cs))
	C.ssmtTrayShot(co, cs)
}
