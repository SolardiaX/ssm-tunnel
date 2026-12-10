//go:build !darwin

package main

// Hints are Viva notification windows; system notifications are Viva's plain ones (no buttons), with sticky hints
// for what can't be posted.
func newHintView(c *controller) hintView { return newVivaHints(c) }

func newNotifier(c *controller) notifier { return fallbackNotifier{c} }
