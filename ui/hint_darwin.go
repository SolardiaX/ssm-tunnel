//go:build darwin

package main

/*
#cgo LDFLAGS: -framework UserNotifications
#include <stdlib.h>
#include "hint_darwin.h"
*/
import "C"

import (
	"encoding/json"
	"os"
	"unsafe"
)

// nativeHints draws hints as an NSPanel under the tray icon (hint_darwin.m).
type nativeHints struct{}

func newHintView(*controller) hintView {
	if os.Getenv("VIVA_HEADLESS") == "1" {
		return nil
	}
	return nativeHints{}
}

func (nativeHints) show(data []byte) {
	s := C.CString(string(data))
	defer C.free(unsafe.Pointer(s))
	C.ssmtHintShow(s)
}

func (nativeHints) hide() { C.ssmtHintHide() }

//export ssmtGoHintAction
func ssmtGoHintAction(i C.int) {
	if c := theTray; c != nil {
		c.a.Post(func() { c.hc.action(int(i)) })
	}
}

//export ssmtGoHintHover
func ssmtGoHintHover(on C.int) {
	if c := theTray; c != nil {
		c.a.Post(func() { c.hc.hover(on != 0) })
	}
}

// nativeNotifier posts through UNUserNotificationCenter, with the event's action as a button.
type nativeNotifier struct {
	fallbacks map[int64]func() // posts waiting to hear whether notifications are available
	token     int64
}

func newNotifier(c *controller) notifier {
	if os.Getenv("SSMT_UI_DEMO") != "" || os.Getenv("VIVA_HEADLESS") == "1" {
		return fallbackNotifier{c}
	}
	n := &nativeNotifier{fallbacks: map[int64]func(){}}
	theNotifier = n
	return n
}

var theNotifier *nativeNotifier

func (n *nativeNotifier) setup(titles map[string]string) {
	data, _ := json.Marshal(titles)
	s := C.CString(string(data))
	defer C.free(unsafe.Pointer(s))
	C.ssmtNotifySetup(s)
}

func (n *nativeNotifier) post(e NotifyEvent, title, body string, fallback func()) {
	n.token++
	n.fallbacks[n.token] = fallback
	cs := []*C.char{C.CString(title), C.CString(body), C.CString(e.Action), C.CString(e.Tunnel), C.CString(e.Profile)}
	defer func() {
		for _, s := range cs {
			C.free(unsafe.Pointer(s))
		}
	}()
	C.ssmtNotifyPost(C.longlong(n.token), cs[0], cs[1], cs[2], cs[3], cs[4])
}

func (n *nativeNotifier) check() { C.ssmtNotifyCheck() }

//export ssmtGoNotifyPosted
func ssmtGoNotifyPosted(token C.longlong, ok C.int) {
	c, n := theTray, theNotifier
	if c == nil || n == nil {
		return
	}
	c.a.Post(func() {
		fb := n.fallbacks[int64(token)]
		delete(n.fallbacks, int64(token))
		if ok == 0 && fb != nil {
			fb()
		}
	})
}

//export ssmtGoNotifyAvailable
func ssmtGoNotifyAvailable(ok C.int) {
	if c := theTray; c != nil {
		c.a.Post(func() {
			if c.notifyOK != (ok != 0) {
				c.notifyOK = ok != 0
				c.changed()
			}
		})
	}
}

//export ssmtGoNotifyAction
func ssmtGoNotifyAction(action, tunnel, profile *C.char) {
	a, t, p := C.GoString(action), C.GoString(tunnel), C.GoString(profile)
	if c := theTray; c != nil {
		c.a.Post(func() {
			c.notificationAction(a, t, p)
			c.changed()
		})
	}
}
