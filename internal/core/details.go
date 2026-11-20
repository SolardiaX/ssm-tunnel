package core

import (
	"context"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ssm"

	"ssm-tunnel/internal/auth"
)

// DetailsView is the content of the Details window (4.4). It contains no credentials or passwords.
type DetailsView struct {
	Tunnel   TunnelStatus    `json:"tunnel"`
	Kind     string          `json:"kind"` // ssh / rdp / port
	Profile  string          `json:"profile"`
	Region   string          `json:"region"`
	Account  string          `json:"accountId,omitempty"` // only when signed in
	Target   string          `json:"target"`
	Remote   int             `json:"remotePort"`
	OSUser   string          `json:"osUser,omitempty"`
	Idle     int             `json:"idleTimeoutSeconds"` // 0 means the app never disconnects automatically
	Instance *InstanceInfo   `json:"instance,omitempty"` // nil when not queried yet
	Detail   *InstanceDetail `json:"detail,omitempty"`
	// CheckedAt is when the instance info was queried; the UI shows "checked 3 minutes ago".
	CheckedAt time.Time `json:"checkedAt,omitzero"`
}

// DetailRefreshMin is the minimum interval between two manual refreshes of the same tunnel, so hammering Refresh does not keep calling AWS.
const DetailRefreshMin = 10 * time.Second

var detailMu sync.Mutex

// Details returns the details of a tunnel. With refresh true it first re-queries the instance (subject to DetailRefreshMin).
func (m *Manager) Details(ctx context.Context, id string, refresh bool) (*DetailsView, error) {
	_, t, err := m.tunnelByID(id)
	if err != nil {
		return nil, err
	}
	if refresh {
		if err := m.refreshOne(ctx, id); err != nil {
			return nil, err
		}
	}
	v := &DetailsView{Kind: "port", Profile: t.Profile, Region: t.Region, Target: t.Target, Remote: t.RemotePort,
		Idle: int(t.IdleTimeout / time.Second)}
	switch {
	case t.SSH != nil:
		v.Kind, v.OSUser = "ssh", t.SSH.OSUser
	case t.RDP != nil:
		v.Kind, v.OSUser = "rdp", t.RDP.OSUser
	}
	for _, s := range m.Snapshot().Tunnels {
		if s.ID == id {
			v.Tunnel = s
		}
	}
	m.mu.Lock()
	if info, ok := m.instances[id]; ok {
		info := info
		v.Instance, v.Detail, v.CheckedAt = &info, info.Detail, info.CheckedAt
	}
	if ident := m.identities[t.Profile]; ident != nil {
		v.Account = ident.Account
	}
	if s, ok := m.status[id]; ok && s.RDPUser != "" && v.Kind == "rdp" {
		v.OSUser = s.RDPUser
	}
	m.mu.Unlock()
	return v, nil
}

// refreshOne queries only this instance, updates the cache and notifies the UI. It returns CredentialsError on invalid credentials so the UI can prompt sign-in.
func (m *Manager) refreshOne(ctx context.Context, id string) error {
	_, t, err := m.tunnelByID(id)
	if err != nil {
		return err
	}
	detailMu.Lock()
	defer detailMu.Unlock()
	m.mu.Lock()
	last := m.instances[id].CheckedAt
	m.mu.Unlock()
	if time.Since(last) < DetailRefreshMin {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	awsCfg, err := auth.LoadConfig(cctx, t.Profile, t.Region)
	if err != nil {
		return &CredentialsError{Profile: t.Profile, Err: err}
	}
	got, err := FetchInstances(cctx, InstanceAPIs{EC2: ec2.NewFromConfig(awsCfg), SSM: ssm.NewFromConfig(awsCfg)}, []string{t.Target})
	if err != nil {
		// On query failure verify the identity once more: if credentials expired, have the UI prompt sign-in instead of showing a raw SDK error (same as on connect).
		if p, ok := auth.Find(m.env.Profiles, t.Profile); ok {
			if _, ierr := auth.CheckIdentity(cctx, p); ierr != nil {
				return &CredentialsError{Profile: t.Profile, Err: ierr}
			}
		}
		return err
	}
	if info, ok := got[t.Target]; ok {
		m.mu.Lock()
		m.instances[id] = info
		m.mu.Unlock()
		m.emitAll()
	}
	return nil
}
