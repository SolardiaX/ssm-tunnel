package main

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework ServiceManagement
#include <stdlib.h>
#include "login_darwin.h"
*/
import "C"

import (
	"errors"
	"syscall"
	"unsafe"
)

// systemVersion is the macOS version ("15.5").
func systemVersion() string {
	v, _ := syscall.Sysctl("kern.osproductversion")
	return v
}

// Launch at login (4.9, optional): SMAppService registers the app itself as a login item. Off by default.

type loginItemStatus int

const (
	loginOff loginItemStatus = iota
	loginOn
	loginNeedsApproval
	loginUnavailable
)

func launchAtLogin() loginItemStatus { return loginItemStatus(C.ssmtLoginItemStatus()) }

// setLaunchAtLogin turns it on or off; it may then need the user's approval in System Settings.
func setLaunchAtLogin(on bool) error {
	var msg *C.char
	enable := C.int(0)
	if on {
		enable = 1
	}
	if C.ssmtLoginItemSet(enable, &msg) != 0 {
		defer C.free(unsafe.Pointer(msg))
		return errors.New(C.GoString(msg))
	}
	return nil
}

func openLoginItemsSettings() { C.ssmtOpenLoginItems() }
