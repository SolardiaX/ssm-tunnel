package main

import (
	"log"

	"github.com/vivaui/viva/app"
)

// fallbackNotifier is for platforms without notification buttons, the demo and tests: an event that asks for an
// action becomes a sticky hint (which has the button); others are Viva's plain system notifications.
type fallbackNotifier struct{ c *controller }

func (fallbackNotifier) setup(map[string]string) {}

func (n fallbackNotifier) post(e NotifyEvent, title, body string, fallback func()) {
	if e.Action != "" || n.c.demo {
		fallback()
		return
	}
	if err := app.SendNotification(app.Notification{Title: title, Body: body}); err != nil {
		log.Printf("notification: %v", err)
		fallback()
	}
}

func (fallbackNotifier) check() {}
