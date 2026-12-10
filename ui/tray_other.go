//go:build !darwin

package main

// Without a native tray backend yet: Viva's status item with the system's plain menu.
func newTray(c *controller) (tray, error) { return newVivaTray(c) }

func trayShot(string, string) {} // menu screenshots are macOS only
