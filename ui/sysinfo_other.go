//go:build !darwin

package main

func systemVersion() string { return "" }

// Launch at login is offered on macOS only for now.

type loginItemStatus int

const (
	loginOff loginItemStatus = iota
	loginOn
	loginNeedsApproval
	loginUnavailable
)

func launchAtLogin() loginItemStatus { return loginUnavailable }
func setLaunchAtLogin(bool) error    { return nil }
func openLoginItemsSettings()        {}
