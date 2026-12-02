// Package core is the single implementation of the tunnel connection flow (design doc 4.5, 5.2). Both ssmt connect and ssmt serve use it:
// the former prints events to the terminal, the latter turns them into JSON-RPC notifications. core **never writes stdout**:
// in serve mode stdout is the RPC channel.
package core

import (
	"context"
	"sync"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/msg"
)

// Level is the severity of an event.
type Level int

const (
	Info Level = iota
	Warn
	Error
)

// Event is an event emitted by core.
type Event struct {
	Tunnel string // tunnel name; empty for global events
	Level  Level
	// Msg is what the user sees (notifications, CLI output). Required when Notify is set.
	Msg msg.M
	// Text is diagnostic English for the log when there is no Msg. It is never shown in the UI.
	Text string
	// Profile is set on account-level notifications, so that a "login" action knows which profile.
	Profile string
	// Status, when non-nil, means the tunnel state changed.
	Status *TunnelStatus
	// Notify means the event deserves a system notification (errors, expired credentials, push failures, etc., 4.4).
	Notify bool
	// Action is the suggested button in the notification, e.g. "force-connect" (Connect anyway), "login", "edit-config".
	Action string
	// AccountsChanged means an account's sign-in state changed and the UI should fetch a new snapshot.
	AccountsChanged bool
}

// TunnelStatus is the externally visible state of a tunnel. **It contains no credentials or passwords** (5.4).
type TunnelStatus struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	State      string `json:"state"` // disconnected / connecting / connected / retrying / idle / server_idle / error / no_access
	Active     int    `json:"active"`
	LocalPort  int    `json:"localPort"`
	RemotePort int    `json:"remotePort"`
	PluginPort int    `json:"pluginPort,omitempty"`
	// Starting is set while State is "connecting" and the core waits for a stopped instance it started (4.5).
	Starting bool `json:"starting,omitempty"`
	// Reason is the stable code of why the last session ended ("idle", "credentials", ...; see tunnel.Reason.Code).
	Reason    string `json:"reason,omitempty"`
	LastError *msg.M `json:"lastError,omitempty"`
	RDPUser   string `json:"rdpUser,omitempty"`
	RDPReady  bool   `json:"rdpReady,omitempty"`
	// LastKeyPush is the time of the most recent public key push (RFC 3339), shown in the menu's Details (4.4).
	LastKeyPush string `json:"lastKeyPush,omitempty"`
	// Rev increases with every change the Manager publishes (across all tunnels). Updates can reach the UI out of
	// order (a snapshot requested before a change can arrive after it), so the UI keeps the higher Rev.
	Rev uint64 `json:"rev,omitempty"`
	// Instance is the instance state (offline, unregistered, gone, old agent); nil when not queried yet.
	Instance *InstanceInfo `json:"instance,omitempty"`
}

// Confirmation is an action that needs user confirmation (4.4 item 12: actions that modify an instance must be
// confirmed). Its key selects the title; "<key>.body" and "<key>.ok" are the body and the confirm button.
type Confirmation = msg.M

// Hooks are the callbacks between core and the UI.
type Hooks struct {
	Emit func(Event)
	// Confirm asks the user to confirm; nil counts as declined.
	Confirm func(ctx context.Context, c Confirmation) bool
	// ShowSecret is for the CLI only: it shows the RDP password directly in the terminal (4.11). When nil the password stays in core's memory
	// and core writes the clipboard itself (tunnel.copySecret); it never goes over RPC.
	ShowSecret func(tunnel, user, password string)
	// SSOPrompt is called during an SSO sign-in with the page to open and the code the browser shows (4.2). The
	// caller opens the page: the CLI starts the browser, the UI gets a login.prompt notification and opens it.
	SSOPrompt func(profile string, p auth.SSOPrompt)
	// OnIdentity is called when credentials are verified, so the Manager can update the account's sign-in state (the menu shows account ID and time left).
	OnIdentity func(profile string, id *auth.Identity)
}

// String is the event's text for the CLI and the log.
func (e Event) String() string {
	if !e.Msg.IsZero() {
		return e.Msg.String()
	}
	return e.Text
}

func (h Hooks) emit(e Event) {
	if h.Emit != nil {
		h.Emit(e)
	}
}

// Secrets holds RDP passwords in memory, keyed by tunnel ID. They are cleared as soon as the tunnel disconnects (4.11).
type Secrets struct {
	mu sync.Mutex
	m  map[string]secret
}

type secret struct{ user, password string }

func (s *Secrets) put(id, user, pw string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]secret{}
	}
	s.m[id] = secret{user, pw}
}

func (s *Secrets) clear(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, id)
}

// Get returns the RDP account and password of a tunnel. Only for core's own clipboard writes.
func (s *Secrets) Get(id string) (user, password string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[id]
	return v.user, v.password, ok
}
