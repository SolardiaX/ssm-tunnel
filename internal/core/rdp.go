package core

import (
	"context"
	"fmt"
	"strings"
	"time"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/rdp"
	"ssm-tunnel/internal/state"
	"ssm-tunnel/internal/tunnel"
)

const scrambleTimeout = 30 * time.Second

// RDPDeniedKey is the state file key that remembers "this account is not authorized to provision RDP credentials" (section 6, 9.5).
func RDPDeniedKey(profile string) string { return "rdp/" + profile }

type rdpPlan struct {
	tunnel   string
	user     string
	groups   []string
	run      rdp.Runner
	scramble bool
	profile  string
}

// prepareRDP decides whether this connection provisions credentials and asks the user to confirm when needed (4.11).
func prepareRDP(ctx context.Context, t *config.Tunnel, id *auth.Identity, st *state.State, stateDir string, run rdp.Runner, force bool, h Hooks) *rdpPlan {
	if t.RDP == nil {
		return nil
	}
	warn := func(format string, a ...any) {
		h.emit(Event{Tunnel: t.Name, Level: Warn, Text: fmt.Sprintf(format, a...)})
	}
	if _, denied := st.AccessDenied[RDPDeniedKey(t.Profile)]; denied && !force {
		warn("This account is not authorized to provision RDP credentials (AccessDenied earlier); skipping this time")
		return nil
	}
	user := t.RDP.OSUser
	if user == "" {
		u, err := rdp.DeriveUser(id.SessionName)
		if err != nil {
			warn("%v; not provisioning credentials this time", err)
			return nil
		}
		user = u
	}
	tid := t.ID().String()
	// Confirm once the first time it is enabled for a tunnel; after that no more dialogs, so users are not trained to click OK blindly.
	// Changing the account name or groups requires confirming again (4.11).
	if st.RDPNeedsConfirm(tid, user, t.RDP.Groups) {
		c := Confirmation{
			Title: "RDP credential provisioning: modifies an account on the instance",
			Body: fmt.Sprintf("profile   %s (%s)\ninstance  %s (%s)\naccount   %s (created if missing, password reset if present)\ngroups    %s\n\n"+
				"Do not enable this on domain-joined instances: the local rights granted may override stricter domain settings. Never use it on a domain controller.",
				t.Profile, id.Account, t.Target, t.Region, user, strings.Join(t.RDP.Groups, ", ")),
		}
		if h.Confirm == nil || !h.Confirm(ctx, c) {
			warn("RDP credential provisioning not confirmed; skipping it this time, the tunnel is established as usual")
			return nil
		}
		st.ConfirmRDP(tid, user, t.RDP.Groups)
		st.Save(stateDir)
	}
	return &rdpPlan{tunnel: t.Name, user: user, groups: t.RDP.Groups, run: run,
		scramble: t.RDP.ScrambleOnDisconnect, profile: t.Profile}
}

func (p *rdpPlan) provision(ctx context.Context, env *Env, tid string, h Hooks, publish func(func(*TunnelStatus))) {
	pw, err := rdp.Provision(ctx, p.run, p.user, p.groups)
	if err != nil {
		if tunnel.Classify(err) == tunnel.ReasonAccessDenied {
			st, _ := state.Load(env.StateDir)
			if st.AccessDenied == nil {
				st.AccessDenied = map[string]time.Time{}
			}
			st.AccessDenied[RDPDeniedKey(p.profile)] = time.Now().UTC()
			st.Save(env.StateDir)
		}
		// Degrade instead of blocking: the tunnel stays usable (4.11).
		h.emit(Event{Tunnel: p.tunnel, Level: Warn, Notify: true, Text: "RDP credential provisioning failed, the tunnel is still usable: " + err.Error()})
		return
	}
	// The log records only "set a password for account X", never the password itself.
	env.Secrets.put(tid, p.user, pw)
	publish(func(s *TunnelStatus) { s.RDPUser, s.RDPReady = p.user, true })
	h.emit(Event{Tunnel: p.tunnel, Notify: true, Text: "Set a new password for " + p.user})
	if h.ShowSecret != nil {
		h.ShowSecret(p.tunnel, p.user, pw)
	}
}

// finish invalidates the password just shown when disconnecting. It is skipped on crash, forced kill or expired credentials; the next connection rotates it (4.11).
func (p *rdpPlan) finish(h Hooks) {
	if !p.scramble {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), scrambleTimeout)
	defer cancel()
	h.emit(Event{Tunnel: p.tunnel, Text: "Invalidating RDP password..."})
	if err := rdp.Scramble(ctx, p.run, p.user, p.groups); err != nil {
		// If expired credentials prevent that session, only log it; do not show an error.
		h.emit(Event{Tunnel: p.tunnel, Level: Warn, Text: "Could not invalidate the RDP password (it will be rotated on the next connection): " + err.Error()})
	}
}
