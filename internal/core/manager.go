package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ssm"

	"ssm-tunnel/internal/auth"
	"ssm-tunnel/internal/clipboard"
	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/connectinfo"
	"ssm-tunnel/internal/knownhosts"
	"ssm-tunnel/internal/msg"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/plugin"
	"ssm-tunnel/internal/rdp"
	"ssm-tunnel/internal/state"
	"ssm-tunnel/internal/tunnel"
)

// DisconnectTimeout caps how long a disconnect waits for wrap-up (TerminateSession, RDP password invalidation).
const DisconnectTimeout = 40 * time.Second

// Manager manages multiple tunnels; it is the layer behind ssmt serve (5.4). Its lifetime follows the UI:
// when the UI exits, Shutdown disconnects all tunnels (section 2).
type Manager struct {
	env     *Env
	cfgPath string
	hooks   Hooks
	// SSOOutput receives the output of aws sso login. In serve mode it must be stderr.
	SSOOutput io.Writer

	mu         sync.Mutex
	cfg        *config.Config
	cfgErr     error
	watcher    *config.Watcher
	runs       map[string]*run // keyed by tunnel ID
	status     map[string]TunnelStatus
	rev        uint64 // last TunnelStatus.Rev handed out (under mu)
	identities map[string]*auth.Identity
	scans      map[string]*ScanResult
	clipboard  *clipboard.Board
	instances  map[string]InstanceInfo // keyed by tunnel ID
	instCheck  map[string]time.Time    // last time instance state was queried, per profile

	// now and checkIdentity can be replaced in tests.
	now           func() time.Time
	checkIdentity func(ctx context.Context, p auth.Profile) (*auth.Identity, error)
}

// Silent renewal while running (4.2).
const (
	RenewCheckEvery = time.Minute
	RenewBefore     = 5 * time.Minute // renew when less than this remains
)

// InstanceRefreshEvery is the interval for periodic instance state queries (signed-in profiles only).
const InstanceRefreshEvery = 5 * time.Minute

type run struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// NewManager creates a Manager and loads the config. It keeps running if the config has errors; the error goes into the snapshot.
func NewManager(env *Env, cfgPath string, h Hooks) *Manager {
	m := &Manager{env: env, cfgPath: cfgPath, SSOOutput: os.Stderr,
		runs: map[string]*run{}, status: map[string]TunnelStatus{},
		identities: map[string]*auth.Identity{}, scans: map[string]*ScanResult{}, clipboard: &clipboard.Board{},
		instances: map[string]InstanceInfo{}, instCheck: map[string]time.Time{},
		now: time.Now, checkIdentity: auth.CheckIdentity}
	data, err := os.ReadFile(cfgPath)
	if errors.Is(err, fs.ErrNotExist) {
		data, err = nil, nil
	}
	if err == nil {
		m.cfg, err = config.Parse(data, m.configOptions())
	}
	if err != nil {
		m.cfgErr = err
		m.cfg, _ = config.Parse(nil, config.Options{})
	}
	m.watcher = config.NewWatcher(cfgPath, m.configOptions(), m.cfg, data, 0, m.onConfigEvent)
	h.OnIdentity = m.setIdentity
	m.hooks = h
	return m
}

// setIdentity records a verified identity (verified on sign-in, connect and scan) and tells the UI to refresh the accounts section.
func (m *Manager) setIdentity(profile string, id *auth.Identity) {
	m.mu.Lock()
	m.identities[profile] = id
	recent := time.Since(m.instCheck[profile]) < time.Minute
	m.mu.Unlock()
	m.hooks.emit(Event{AccountsChanged: true})
	if !recent {
		go m.refreshInstances(context.Background(), profile)
	}
}

// refreshInstances queries the state of all instances under this profile in the config, grouped by region, two read-only APIs per region.
func (m *Manager) refreshInstances(ctx context.Context, profile string) {
	m.mu.Lock()
	m.instCheck[profile] = time.Now()
	m.mu.Unlock()
	byRegion := map[string][]*config.Tunnel{}
	for _, t := range m.config().Tunnels() {
		if t.Profile == profile {
			byRegion[t.Region] = append(byRegion[t.Region], t)
		}
	}
	changed := false
	for region, ts := range byRegion {
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		awsCfg, err := auth.LoadConfig(cctx, profile, region)
		var got map[string]InstanceInfo
		if err == nil {
			var targets []string
			for _, t := range ts {
				targets = append(targets, t.Target)
			}
			got, err = FetchInstances(cctx, InstanceAPIs{EC2: ec2.NewFromConfig(awsCfg), SSM: ssm.NewFromConfig(awsCfg)}, targets)
		}
		cancel()
		if err != nil {
			if m.env.Log != nil {
				m.env.Log.Warn("query instance status failed", "profile", profile, "region", region, "err", err)
			}
			if tunnel.Classify(err) == tunnel.ReasonAccessDenied {
				// Without these read permissions the menu can't show stopped or offline instances; say so once per profile
				// instead of on every 5-minute refresh (Section 6).
				st, _ := state.Load(m.env.StateDir)
				if st.MarkShown("instances-denied/"+profile, time.Now()) {
					st.Save(m.env.StateDir)
					m.hooks.emit(Event{Profile: profile, Level: Warn, Notify: true,
						Msg: msg.New("instance.status_denied", "profile", profile).WithErr(err)})
				}
			}
			continue
		}
		if st, _ := state.Load(m.env.StateDir); st.Shown != nil {
			if _, ok := st.Shown["instances-denied/"+profile]; ok {
				delete(st.Shown, "instances-denied/"+profile) // granted now: warn again if it is ever taken away
				st.Save(m.env.StateDir)
			}
		}
		m.mu.Lock()
		for _, t := range ts {
			if info, ok := got[t.Target]; ok {
				m.instances[t.ID().String()] = info
				changed = true
			}
		}
		m.mu.Unlock()
	}
	if changed {
		m.emitAll()
	}
}

// renewLoop periodically checks the credentials of signed-in profiles.
func (m *Manager) renewLoop(ctx context.Context) {
	t := time.NewTicker(RenewCheckEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.renewOnce(ctx)
		}
	}
}

// renewOnce is the silent renewal while running (4.2): with auto sign-in on, credentials with less than RenewBefore left are renewed silently
// (SSO via the cached refresh token, credential_process by rerunning it, **never opening a browser**). On failure, or when auto sign-in is
// off and they have expired, the account is marked signed out. No notifications: notify only when expired credentials make an operation
// actually fail, to avoid timer-style noise. Wall-clock differences are used, so it stays correct after wake from sleep (4.12).
func (m *Manager) renewOnce(ctx context.Context) {
	st, _ := state.Load(m.env.StateDir)
	now := m.now()
	m.mu.Lock()
	due := map[string]*auth.Identity{}
	for name, id := range m.identities {
		if id.CanExpire && !id.Expires.IsZero() && id.Expires.Sub(now) < RenewBefore {
			due[name] = id
		}
	}
	m.mu.Unlock()
	for name, id := range due {
		expired := !id.Expires.After(now)
		if st.AutoLogin {
			if p, ok := auth.Find(m.env.Profiles, name); ok && p.Allowed {
				cctx, cancel := context.WithTimeout(ctx, auth.IdentityTimeout)
				fresh, err := m.checkIdentity(cctx, p)
				cancel()
				if err == nil {
					m.setIdentity(name, fresh)
					if m.env.Log != nil {
						m.env.Log.Info("credentials renewed silently", "profile", name, "expires", fresh.Expires)
					}
					continue
				}
				if m.env.Log != nil {
					m.env.Log.Warn("silent renewal failed", "profile", name, "err", err)
				}
				expired = true // cannot renew: mark signed out right away instead of waiting, so the menu does not misleadingly show "Signed in"
			}
		}
		if expired {
			m.mu.Lock()
			delete(m.identities, name)
			m.mu.Unlock()
			m.hooks.emit(Event{AccountsChanged: true})
		}
	}
}

// refreshLoggedIn refreshes the instance state of all signed-in profiles in the background.
func (m *Manager) refreshLoggedIn() {
	m.mu.Lock()
	var profiles []string
	for p := range m.identities {
		profiles = append(profiles, p)
	}
	m.mu.Unlock()
	for _, p := range profiles {
		go m.refreshInstances(context.Background(), p)
	}
}

// refreshLoop periodically refreshes the instance state of signed-in profiles.
func (m *Manager) refreshLoop(ctx context.Context) {
	t := time.NewTicker(InstanceRefreshEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.mu.Lock()
			var profiles []string
			for p := range m.identities {
				profiles = append(profiles, p)
			}
			m.mu.Unlock()
			for _, p := range profiles {
				m.refreshInstances(ctx, p)
			}
		}
	}
}

func (m *Manager) configOptions() config.Options {
	return config.Options{ProfileExists: func(name string) bool {
		p, ok := auth.Find(m.env.Profiles, name)
		return ok && p.Allowed
	}}
}

// Run starts the background work (startup cleanup, config watching, ssh_config generation) until ctx is done.
func (m *Manager) Run(ctx context.Context) {
	StartupCleanup(ctx, m.env.StateDir, m.hooks)
	RegenSSHConfig(m.config(), m.hooks)
	go m.refreshLoop(ctx)
	go m.renewLoop(ctx)
	if err := m.watcher.Run(ctx); err != nil && ctx.Err() == nil {
		m.hooks.emit(Event{Level: Warn, Text: "Config file watching failed; reload manually after editing the config: " + err.Error()})
	}
}

func (m *Manager) config() *config.Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// onConfigEvent handles the result of a config hot reload (4.8).
func (m *Manager) onConfigEvent(e config.Event) {
	if e.Err != nil {
		m.mu.Lock()
		m.cfgErr = e.Err
		m.mu.Unlock()
		m.hooks.emit(Event{Level: Error, Notify: true, Action: "edit-config", Msg: msg.New("config.invalid", "error", e.Err.Error())})
		return
	}
	if e.Unchanged {
		m.mu.Lock()
		m.cfg, m.cfgErr = e.Config, nil
		m.mu.Unlock()
		// Only a manual reload reports this (the menu item or the Settings window): tell the user it was done.
		m.hooks.emit(Event{Notify: true, Msg: msg.New("config.unchanged")})
		return
	}
	m.applyConfig(e.Config, e.Diff, false)
}

// applyConfig makes a new config current and carries out what changed (4.8). quiet is for changes saved from the
// settings window, which showed their effects before saving: no "reloaded" or "renamed" notifications then.
func (m *Manager) applyConfig(cfg *config.Config, diff config.Diff, quiet bool) {
	m.mu.Lock()
	old := m.cfg
	m.cfg, m.cfgErr = cfg, nil
	m.mu.Unlock()
	for _, t := range diff.Removed {
		m.Disconnect(t.Name, t.ID().String())
	}
	for _, c := range diff.Changed {
		if c.Reconnect {
			// Connection parameters changed: disconnect connected tunnels first, and do not reconnect with the new config automatically (4.8).
			m.Disconnect(c.New.Name, c.New.ID().String())
		}
		if c.Renamed && !quiet {
			m.hooks.emit(Event{Tunnel: c.New.Name, Level: Warn, Notify: true,
				Msg: msg.New("tunnel.renamed", "old", c.Old.Name, "new", c.New.Name)})
		}
	}
	// The snippet also depends on the defaults (generate_ssh_config, the public key).
	if diff.SSHConfigAffected || old == nil || old.Defaults != cfg.Defaults {
		RegenSSHConfig(cfg, m.hooks)
	}
	if len(diff.Added) > 0 {
		m.refreshLoggedIn() // newly added tunnels have no instance state yet
	}
	if !quiet {
		m.hooks.emit(Event{Notify: true, Msg: msg.New("config.reloaded",
			"added", len(diff.Added), "changed", len(diff.Changed), "removed", len(diff.Removed))})
	}
	m.emitAll()
}

func (m *Manager) emitAll() {
	for _, s := range m.Snapshot().Tunnels {
		s := s
		m.hooks.emit(Event{Tunnel: s.Name, Status: &s})
	}
}

// freshIdentity reports whether a verified identity can be trusted without asking STS again: it doesn't expire, or
// expires later than RenewBefore from now.
func freshIdentity(id *auth.Identity, now time.Time) bool {
	return !id.CanExpire || id.Expires.IsZero() || id.Expires.Sub(now) > RenewBefore
}

// Account is one profile in the snapshot.
type Account struct {
	Profile   string `json:"profile"`
	Kind      string `json:"kind"`
	Allowed   bool   `json:"allowed"`
	Reason    *msg.M `json:"reason,omitempty"` // why the profile is not allowed
	LoggedIn  bool   `json:"loggedIn"`
	AccountID string `json:"accountId,omitempty"`
	// ExpiresAt is when the credentials expire (RFC 3339); empty when they don't expire. The UI shows the time left.
	ExpiresAt string `json:"expiresAt,omitempty"`
	// Expired means the last known credentials have expired (the account row asks to sign in again).
	Expired bool `json:"expired,omitempty"`
	// InConfig means config.yaml uses this profile. The UI's accounts section shows only these; the rest go under "Other profiles".
	InConfig bool `json:"inConfig"`
}

// Snapshot is the complete state the UI needs (state.get). **It contains no tokens, credentials, private keys or RDP passwords** (5.4).
type Snapshot struct {
	Accounts  []Account      `json:"accounts"`
	Tunnels   []TunnelStatus `json:"tunnels"`
	Groups    []Group        `json:"groups"`
	SSHKey    *KeyInfo       `json:"sshKey,omitempty"`
	Config    ConfigInfo     `json:"config"`
	AutoLogin bool           `json:"autoLogin"`
	Plugin    string         `json:"plugin"`
}

// Group is a profile · region group in the menu.
type Group struct {
	Profile string   `json:"profile"`
	Region  string   `json:"region"`
	Tunnels []string `json:"tunnels"` // tunnel IDs, in config order
}

// KeyInfo is the public information of the app-managed key. The public key is not a secret; the menu's "Copy public key" uses it.
type KeyInfo struct {
	Path        string `json:"path"`
	Fingerprint string `json:"fingerprint"`
	PublicKey   string `json:"publicKey"`
}

// ConfigInfo is the config file path and error.
type ConfigInfo struct {
	Path  string `json:"path"`
	Error *msg.M `json:"error,omitempty"`
}

// Snapshot returns the current state.
func (m *Manager) Snapshot() Snapshot {
	m.mu.Lock()
	cfg, cfgErr := m.cfg, m.cfgErr
	ids := make(map[string]*auth.Identity, len(m.identities))
	for k, v := range m.identities {
		ids[k] = v
	}
	status := make(map[string]TunnelStatus, len(m.status))
	for k, v := range m.status {
		status[k] = v
	}
	instances := make(map[string]InstanceInfo, len(m.instances))
	for k, v := range m.instances {
		instances[k] = v
	}
	m.mu.Unlock()

	st, _ := state.Load(m.env.StateDir)
	// Emit [] rather than null for empty lists: these fields are arrays in the protocol (having no tunnels in the config yet is normal).
	snap := Snapshot{AutoLogin: st.AutoLogin, Plugin: m.env.PluginPath, Config: ConfigInfo{Path: m.cfgPath},
		Accounts: []Account{}, Tunnels: []TunnelStatus{}, Groups: []Group{}}
	if cfgErr != nil {
		snap.Config.Error = msg.FromPtr(cfgErr)
	}
	now := time.Now()
	used := map[string]bool{}
	for _, p := range cfg.Profiles {
		used[p.Name] = true
	}
	for _, p := range m.env.Profiles {
		a := Account{Profile: p.Name, Kind: string(p.Kind), Allowed: p.Allowed, Reason: p.Reason.Ptr(), InConfig: used[p.Name]}
		if id, ok := ids[p.Name]; ok {
			a.LoggedIn, a.AccountID = true, id.Account
			if id.CanExpire && !id.Expires.IsZero() {
				a.ExpiresAt = id.Expires.UTC().Format(time.RFC3339)
				a.Expired = !now.Before(id.Expires)
				a.LoggedIn = !a.Expired
			}
		}
		snap.Accounts = append(snap.Accounts, a)
	}
	groups := map[string]*Group{}
	var order []string
	for _, t := range cfg.Tunnels() {
		tid := t.ID().String()
		s, ok := status[tid]
		if !ok {
			s = TunnelStatus{ID: tid, Name: t.Name, LocalPort: t.LocalPort, RemotePort: t.RemotePort, State: "disconnected"}
			if _, denied := st.AccessDenied["start-session/"+tid]; denied {
				s.State = "no_access"
			}
		}
		s.Name, s.LocalPort, s.RemotePort = t.Name, t.LocalPort, t.RemotePort
		if info, ok := instances[tid]; ok {
			s.Instance = &info
		}
		snap.Tunnels = append(snap.Tunnels, s)
		key := t.Profile + "\x00" + t.Region
		if groups[key] == nil {
			groups[key] = &Group{Profile: t.Profile, Region: t.Region}
			order = append(order, key)
		}
		groups[key].Tunnels = append(groups[key].Tunnels, tid)
	}
	for _, k := range order {
		snap.Groups = append(snap.Groups, *groups[k])
	}
	if store, err := KeyStore(); err == nil {
		if k, err := store.Load(); err == nil {
			snap.SSHKey = &KeyInfo{Path: paths.ManagedKeyDisplay, Fingerprint: k.Fingerprint, PublicKey: k.Authorized}
		}
	}
	return snap
}

func (m *Manager) tunnelByID(id string) (*config.Config, *config.Tunnel, error) {
	cfg := m.config()
	for _, t := range cfg.Tunnels() {
		if t.ID().String() == id {
			return cfg, t, nil
		}
	}
	// Accept only IDs of tunnels already in the config; never trust any value sent by the UI (5.4).
	return nil, nil, &UsageError{msg.Errorf("tunnel.not_found", "id", id)}
}

// Connect establishes a tunnel in the background. Returns immediately if it is already running.
func (m *Manager) Connect(id string, opts ConnectOptions) error {
	cfg, t, err := m.tunnelByID(id)
	if err != nil {
		return err
	}
	m.mu.Lock()
	if _, running := m.runs[id]; running {
		m.mu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &run{cancel: cancel, done: make(chan struct{})}
	m.runs[id] = r
	if ident := m.identities[t.Profile]; ident != nil && freshIdentity(ident, m.now()) {
		opts.Verified = ident
	}
	m.mu.Unlock()

	h := m.hooks
	h.Emit = func(e Event) {
		if e.Status != nil {
			// Merge in the instance state and the last key push time: Connect only knows the tunnel itself, so forwarding its event to the UI as is would overwrite them.
			s := *e.Status
			m.mu.Lock()
			if m.status[id].Starting && !s.Starting {
				// The core just started the instance (4.5): the cached "stopped" is stale, so re-read it.
				go m.refreshInstances(context.Background(), t.Profile)
			}
			if s.LastKeyPush == "" {
				s.LastKeyPush = m.status[id].LastKeyPush
			}
			if info, ok := m.instances[id]; ok {
				s.Instance = &info
			}
			m.rev++
			s.Rev = m.rev
			m.status[id] = s
			m.mu.Unlock()
			e.Status = &s
		}
		m.hooks.emit(e)
	}
	go func() {
		defer close(r.done)
		reason, err := Connect(ctx, m.env, cfg, t, opts, h)
		var nf *NeedsForce
		var ns *NeedsStart
		switch {
		case errors.As(err, &nf):
			// PingStatus is a cached value: the prompt must offer "Connect anyway" instead of blocking the user (4.5).
			m.hooks.emit(Event{Tunnel: t.Name, Level: Warn, Notify: true, Action: "force-connect", Msg: nf.Msg})
		case errors.As(err, &ns):
			// The instance is stopped: offer "Start and Connect"; the UI confirms before it starts anything (4.5).
			m.hooks.emit(Event{Tunnel: t.Name, Level: Warn, Notify: true, Action: "start-connect", Msg: ns.Msg})
		}
		if reason == tunnel.ReasonAccessDenied {
			// Remember the first AccessDenied failure; from then on the menu shows "Not authorized" directly (4.5).
			st, _ := state.Load(m.env.StateDir)
			if st.AccessDenied == nil {
				st.AccessDenied = map[string]time.Time{}
			}
			st.AccessDenied["start-session/"+id] = time.Now().UTC()
			st.Save(m.env.StateDir)
		} else if err == nil {
			st, _ := state.Load(m.env.StateDir)
			if _, ok := st.AccessDenied["start-session/"+id]; ok {
				delete(st.AccessDenied, "start-session/"+id)
				st.Save(m.env.StateDir)
			}
		}
		m.mu.Lock()
		delete(m.runs, id)
		m.mu.Unlock()
	}()
	return nil
}

// Disconnect disconnects a tunnel and waits for its wrap-up. name is only used in messages.
func (m *Manager) Disconnect(name, id string) {
	m.mu.Lock()
	r := m.runs[id]
	m.mu.Unlock()
	if r == nil {
		return
	}
	r.cancel()
	select {
	case <-r.done:
	case <-time.After(DisconnectTimeout):
		m.hooks.emit(Event{Tunnel: name, Level: Warn, Text: "Disconnect timed out; the AWS session is left for cleanup on next startup"})
	}
}

// DisconnectAll disconnects all tunnels ("Disconnect all" in the menu, and UI exit).
func (m *Manager) DisconnectAll() {
	m.mu.Lock()
	ids := make([]string, 0, len(m.runs))
	for id := range m.runs {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func() { defer wg.Done(); m.Disconnect("", id) }()
	}
	wg.Wait()
}

// Info returns the connection info (4.10.1). **It does not include the RDP password.**
func (m *Manager) Info(id string) (*connectinfo.Info, error) {
	_, t, err := m.tunnelByID(id)
	if err != nil {
		return nil, err
	}
	rdpUser := ""
	if t.RDP != nil {
		rdpUser = t.RDP.OSUser
		m.mu.Lock()
		if s, ok := m.status[id]; ok && s.RDPUser != "" {
			rdpUser = s.RDPUser // the account actually provisioned
		} else if ident := m.identities[t.Profile]; rdpUser == "" && ident != nil {
			// Not connected yet: derive it from the known identity like the connect flow does (no AWS call).
			rdpUser, _ = rdp.DeriveUser(ident.SessionName)
		}
		m.mu.Unlock()
	}
	return connectinfo.Build(t, rdpUser), nil
}

// Login signs in to a profile. When SSO is invalid it runs aws sso login to authorize in the browser, only when the user explicitly clicked "Sign in";
// it never opens a browser automatically at startup or during silent renewal (4.2).
// With force true ("Sign in again" in the menu) SSO profiles skip the identity check and open the browser directly:
// while credentials are still valid the check would just succeed and nothing would happen on click; the check itself also takes 1-2 s.
func (m *Manager) Login(ctx context.Context, profile string, force bool) (*auth.Identity, error) {
	p, ok := auth.Find(m.env.Profiles, profile)
	if !ok {
		return nil, &UsageError{msg.Errorf("profile.not_found", "profile", profile)}
	}
	if !p.Allowed {
		return nil, &UsageError{msg.Errorf("profile.unavailable", "profile", p.Name, "reason", p.Reason)}
	}
	var id *auth.Identity
	var err error
	if force && p.Kind == auth.KindSSO {
		err = errors.New("sign in again")
	} else {
		id, err = auth.CheckIdentity(ctx, p)
	}
	if err != nil && p.Kind == auth.KindSSO && !errors.Is(err, auth.ErrEnvCredentials) {
		if lerr := m.ssoLogin(ctx, p); lerr != nil {
			return nil, lerr
		}
		id, err = auth.CheckIdentity(ctx, p)
	}
	if err != nil {
		return nil, err
	}
	m.setIdentity(profile, id)
	rememberLogin(m.env.StateDir, profile, true)
	return id, nil
}

// ssoLogin signs an SSO profile in: natively (device authorization, 4.2), or with `aws sso login` when
// SSMT_SSO_LOGIN=aws-cli (kept as a fallback for one release).
func (m *Manager) ssoLogin(ctx context.Context, p auth.Profile) error {
	if os.Getenv("SSMT_SSO_LOGIN") == "aws-cli" {
		return auth.SSOLogin(ctx, p, m.SSOOutput)
	}
	return auth.NativeSSOLogin(ctx, p, func(pr auth.SSOPrompt) {
		if m.hooks.SSOPrompt != nil {
			m.hooks.SSOPrompt(p.Name, pr)
		}
	})
}

// SilentLogin silently renews a previously signed-in profile: failure only returns an error and never opens a browser (4.2).
func (m *Manager) SilentLogin(ctx context.Context) map[string]error {
	st, _ := state.Load(m.env.StateDir)
	out := map[string]error{}
	if !st.AutoLogin {
		return out
	}
	for _, name := range st.LoggedInProfiles {
		p, ok := auth.Find(m.env.Profiles, name)
		if !ok || !p.Allowed {
			continue
		}
		id, err := auth.CheckIdentity(ctx, p)
		if err != nil {
			out[name] = err
			continue
		}
		m.setIdentity(name, id)
	}
	return out
}

// Logout removes the profile from the auto sign-in list. The app stores no credentials; they live in the AWS CLI / SDK's own cache.
func (m *Manager) Logout(profile string) {
	auth.Forget(profile)
	m.mu.Lock()
	delete(m.identities, profile)
	m.mu.Unlock()
	rememberLogin(m.env.StateDir, profile, false)
}

// rawMap turns error texts keyed by region or profile into messages.
func rawMap(m map[string]string) map[string]msg.M {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]msg.M, len(m))
	for k, v := range m {
		out[k] = msg.New(msg.KeyError, "error", v)
	}
	return out
}

// notesExcept drops notes the UI shows another way (an existing tunnel has its own column).
func notesExcept(notes []msg.M, key string) []msg.M {
	return slices.DeleteFunc(slices.Clone(notes), func(m msg.M) bool { return m.Key == key })
}

// ScanView is the scan result shown to the UI (scan confirmation dialog, 4.3).
type ScanView struct {
	ScanID     string           `json:"scanId"`
	Profile    string           `json:"profile"`
	Regions    []string         `json:"regions"`
	AllRegions bool             `json:"allRegions"`           // scanned all enabled regions of the account
	Skipped    []string         `json:"skipped,omitempty"`    // regions silently skipped for lack of access
	RegionNote *msg.M           `json:"regionNote,omitempty"` // e.g. the note when ec2:DescribeRegions permission is missing
	NewRegions []string         `json:"newRegions,omitempty"` // regions newly recorded for this profile on write
	Failed     map[string]msg.M `json:"failed,omitempty"`
	Candidates []CandidateView  `json:"candidates"`
	Gone       []string         `json:"gone,omitempty"` // IDs of tunnels whose instance no longer exists
	// GoneTunnels describes the same tunnels for the window, which offers to remove them (4.3).
	GoneTunnels []GoneView `json:"goneTunnels,omitempty"`
}

// GoneView is a tunnel whose instance no longer exists, as listed in the scan window.
type GoneView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Target    string `json:"target"`
	Region    string `json:"region"`
	LocalPort int    `json:"localPort"`
}

// CandidateView is one row in the scan confirmation dialog. The Name tag is for display only and always shown with the instance ID (4.3).
type CandidateView struct {
	InstanceID string  `json:"instanceId"`
	Region     string  `json:"region"`
	Label      string  `json:"label"`
	Platform   string  `json:"platform"`
	PingStatus string  `json:"pingStatus,omitempty"`
	Name       string  `json:"name,omitempty"`
	RemotePort int     `json:"remotePort,omitempty"`
	OSUser     string  `json:"osUser,omitempty"`
	LocalPort  int     `json:"localPort,omitempty"`
	Writable   bool    `json:"writable"`
	Existing   string  `json:"existing,omitempty"`
	Notes      []msg.M `json:"notes,omitempty"`
}

// Scan scans for instances and keeps the result in core until the user confirms and writes it with ScanID.
func (m *Manager) Scan(ctx context.Context, profile string, opts ScanOptions) (*ScanView, error) {
	cfg := m.config()
	m.mu.Lock()
	id := m.identities[profile]
	m.mu.Unlock()
	// The menu shows signed in and far from expiry: no need to verify the identity again.
	opts.Verified = id != nil && freshIdentity(id, m.now())
	res, err := Scan(ctx, m.env, cfg, profile, opts)
	if err != nil {
		return nil, err
	}
	b := make([]byte, 8)
	rand.Read(b)
	sid := hex.EncodeToString(b)
	m.mu.Lock()
	m.scans = map[string]*ScanResult{sid: res} // keep only the latest one
	m.mu.Unlock()
	v := &ScanView{ScanID: sid, Profile: profile, Regions: res.Regions, Failed: rawMap(res.Failed),
		AllRegions: res.AllRegions, Skipped: res.Skipped, RegionNote: res.RegionNote.Ptr(), Candidates: []CandidateView{}}
	have := map[string]bool{}
	for _, r := range configuredRegions(cfg, profile) {
		have[r] = true
	}
	for _, c := range res.Plan.Candidates {
		if r := c.Instance.Region; c.Writable && c.Existing == nil && !have[r] {
			have[r] = true
			v.NewRegions = append(v.NewRegions, r)
		}
	}
	sort.Strings(v.NewRegions)
	for _, c := range res.Plan.Candidates {
		platform := strings.TrimSpace(c.Instance.PlatformName + " " + c.Instance.PlatformVer)
		if platform == "" {
			platform = c.Instance.PlatformDetails // no SSM record (stopped): EC2's coarser value, e.g. Linux/UNIX
		}
		cv := CandidateView{InstanceID: c.Instance.ID, Region: c.Instance.Region, Label: c.Instance.Name, Platform: platform,
			PingStatus: c.Instance.PingStatus, Writable: c.Writable && c.Existing == nil, Notes: notesExcept(c.Notes, "scan.note.existing")}
		if c.Existing != nil {
			cv.Existing = c.Existing.Profile + " / " + c.Existing.Name
		} else if c.Writable {
			cv.Name, cv.RemotePort, cv.OSUser, cv.LocalPort = c.Tunnel.Name, c.Tunnel.RemotePort, c.Tunnel.OSUser, c.Tunnel.LocalPort
		}
		v.Candidates = append(v.Candidates, cv)
	}
	for _, t := range res.Plan.Gone {
		v.Gone = append(v.Gone, t.ID().String())
		v.GoneTunnels = append(v.GoneTunnels, GoneView{ID: t.ID().String(), Name: t.Name, Target: t.Target, Region: t.Region, LocalPort: t.LocalPort})
	}
	return v, nil
}

// Apply writes the instances the user selected in the confirmation dialog to the config (appends new instances only, 4.3).
func (m *Manager) Apply(scanID string, instanceIDs []string) (int, error) {
	m.mu.Lock()
	res := m.scans[scanID]
	m.mu.Unlock()
	if res == nil {
		return 0, &UsageError{msg.Errorf("scan.expired")}
	}
	sel := map[string]bool{}
	for _, id := range instanceIDs {
		sel[id] = true
	}
	out, newCfg, n, err := Apply(m.env, m.cfgPath, res, sel, m.configOptions())
	if err != nil || n == 0 {
		return n, err
	}
	// Content written by the app itself: hot reload does not notify for it (4.8).
	m.watcher.NoteWritten(out, newCfg)
	m.mu.Lock()
	m.cfg, m.cfgErr = newCfg, nil
	m.mu.Unlock()
	RegenSSHConfig(newCfg, m.hooks)
	m.emitAll()
	go m.refreshInstances(context.Background(), res.Profile)
	return n, nil
}

// ReloadConfig reloads manually ("Reload" in the menu, for network file systems where fsnotify is unreliable).
func (m *Manager) ReloadConfig() { m.watcher.Reload(true) }

// ConfigPath returns the config file path, which the UI opens with the system editor.
func (m *Manager) ConfigPath() string { return m.cfgPath }

// Settings changes preferences in the state file.
func (m *Manager) Settings(key, value string) error {
	st, _ := state.Load(m.env.StateDir)
	switch {
	case key == "autoLogin":
		st.AutoLogin = value == "true"
	case strings.HasPrefix(key, "ui."):
		if st.Prefs == nil {
			st.Prefs = map[string]string{}
		}
		st.Prefs[strings.TrimPrefix(key, "ui.")] = value
	default:
		return &UsageError{fmt.Errorf("unknown setting %q", key)}
	}
	return st.Save(m.env.StateDir)
}

// CopySecret has core itself write the RDP password to the system clipboard and clear it after 60 s unless it was changed (4.11).
// The UI only sends the command and never sees the plaintext.
func (m *Manager) CopySecret(id string) error {
	_, pw, ok := m.env.Secrets.Get(id)
	if !ok {
		return &UsageError{msg.Errorf("rdp.no_password")}
	}
	return m.clipboard.WriteSecret(pw)
}

// Shutdown disconnects all tunnels. Called when the UI exits (pipe closed): core's lifetime follows the UI (section 2).
func (m *Manager) Shutdown() { m.DisconnectAll() }

// SelfCheck is the result of the startup self-check (4.9), shown at the top of the menu.
type SelfCheck struct {
	Plugin        string `json:"plugin"`
	PluginVersion string `json:"pluginVersion,omitempty"`
	// TestedVersion is the verified plugin version, the release compiled into ssmt (5.1); the UI's About marks it
	// "Verified" based on this.
	TestedVersion string  `json:"testedVersion"`
	Warnings      []msg.M `json:"warnings,omitempty"`
}

// Check runs the startup self-check.
func (m *Manager) Check(ctx context.Context) SelfCheck {
	sc := SelfCheck{Plugin: m.env.PluginPath, PluginVersion: plugin.SourceVersion, TestedVersion: plugin.SourceVersion}
	if w := awsFilesMismatch(m.env.StateDir); !w.IsZero() {
		sc.Warnings = append(sc.Warnings, w)
	}
	return sc
}

// awsFilesMismatch compares the AWS config files recorded by the command line with the ones this process reads.
// The UI app is launched from Finder or a login item and does not inherit shell environment variables such as AWS_CONFIG_FILE.
func awsFilesMismatch(stateDir string) msg.M {
	st, _ := state.Load(stateDir)
	cli := st.CLIAWSFiles
	if cli == nil {
		return msg.M{}
	}
	mine, err := auth.DefaultFiles()
	if err != nil || (mine.Config == cli.Config && mine.Credentials == cli.Credentials) {
		return msg.M{}
	}
	return msg.New("check.aws_files_mismatch", "cli", cli.Config, "app", mine.Config)
}

func rememberLogin(stateDir, profile string, remember bool) {
	st, _ := state.Load(stateDir)
	has := slices.Contains(st.LoggedInProfiles, profile)
	switch {
	case remember && !has:
		st.LoggedInProfiles = append(st.LoggedInProfiles, profile)
		sort.Strings(st.LoggedInProfiles)
	case !remember && has:
		st.LoggedInProfiles = slices.DeleteFunc(st.LoggedInProfiles, func(p string) bool { return p == profile })
	default:
		return
	}
	st.Save(stateDir)
}

// HostKeyEntry is a host key entry that will be removed.
type HostKeyEntry struct {
	Line    int    `json:"line"`
	Host    string `json:"host"`
	KeyType string `json:"keyType"`
}

// HostKeyView is the preview or result of clearing host key entries (4.6).
type HostKeyView struct {
	Path    string           `json:"path"`
	Entries []HostKeyEntry   `json:"entries"`
	Hashed  int              `json:"hashed"`            // hashed entries whose owner cannot be determined; the user is told to handle them manually
	Skipped map[string]msg.M `json:"skipped,omitempty"` // profiles that could not be scanned for stale
	Backup  string           `json:"backup,omitempty"`  // only present after an actual removal
}

func (m *Manager) hostKeyTargets(ctx context.Context, scope HostKeyScope, id string) ([]string, map[string]msg.M, error) {
	cfg := m.config()
	var t *config.Tunnel
	if scope == ScopeTunnel {
		var err error
		if _, t, err = m.tunnelByID(id); err != nil {
			return nil, nil, err
		}
	}
	return HostKeyTargets(ctx, m.env, cfg, scope, t)
}

func hostKeyView(plan *knownhostsPlan, path string, skipped map[string]msg.M) *HostKeyView {
	v := &HostKeyView{Path: path, Skipped: skipped, Entries: []HostKeyEntry{}}
	if plan != nil {
		v.Hashed = plan.Hashed
		for _, e := range plan.Remove {
			v.Entries = append(v.Entries, HostKeyEntry{Line: e.Line, Host: e.Host, KeyType: e.KeyType})
		}
	}
	return v
}

// HostKeyPreview lists the entries that would be removed. "All" and "Gone" must be previewed and confirmed by the user before calling HostKeyForget.
func (m *Manager) HostKeyPreview(ctx context.Context, scope HostKeyScope, id string) (*HostKeyView, error) {
	ids, skipped, err := m.hostKeyTargets(ctx, scope, id)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		path, _ := paths.KnownHosts()
		return hostKeyView(nil, path, skipped), nil
	}
	plan, path, err := HostKeyPreview(ids)
	if err != nil {
		return nil, err
	}
	return hostKeyView(plan, path, skipped), nil
}

// HostKeyForget removes the entries.
func (m *Manager) HostKeyForget(ctx context.Context, scope HostKeyScope, id string) (*HostKeyView, error) {
	ids, skipped, err := m.hostKeyTargets(ctx, scope, id)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		path, _ := paths.KnownHosts()
		return hostKeyView(nil, path, skipped), nil
	}
	plan, path, err := HostKeyForget(m.env.StateDir, ids)
	if err != nil {
		return nil, err
	}
	v := hostKeyView(plan, path, skipped)
	if len(plan.Remove) > 0 {
		v.Backup = path + knownhostsBackupSuffix
	}
	return v, nil
}

// RDPList lists the ssmt- accounts on the instance (listed first so the user can confirm before deleting, 4.11).
func (m *Manager) RDPList(ctx context.Context, id string) ([]string, error) {
	_, t, err := m.tunnelByID(id)
	if err != nil {
		return nil, err
	}
	run, err := RDPRunner(ctx, m.env, t)
	if err != nil {
		return nil, err
	}
	users, err := rdp.List(ctx, run)
	if users == nil {
		users = []string{}
	}
	return users, err
}

// RDPForget deletes the given ssmt- accounts on the instance. Only accounts with the ssmt- prefix are deleted; deletion is destructive, so the UI must confirm every time (4.11).
func (m *Manager) RDPForget(ctx context.Context, id string, users []string) ([]string, error) {
	if len(users) == 0 {
		return nil, &UsageError{fmt.Errorf("no accounts to delete")}
	}
	for _, u := range users {
		if !rdp.ValidUser(strings.ToLower(u)) {
			return nil, &UsageError{fmt.Errorf("invalid account name %q: only accounts with the ssmt- prefix can be deleted", u)}
		}
	}
	_, t, err := m.tunnelByID(id)
	if err != nil {
		return nil, err
	}
	run, err := RDPRunner(ctx, m.env, t)
	if err != nil {
		return nil, err
	}
	deleted, err := rdp.Delete(ctx, run, users)
	if err != nil {
		return nil, err
	}
	st, _ := state.Load(m.env.StateDir)
	delete(st.RDPConfirmed, id)
	st.Save(m.env.StateDir)
	return deleted, nil
}

type knownhostsPlan = knownhosts.Plan

const knownhostsBackupSuffix = knownhosts.BackupSuffix

// StopInstance stops the instance behind a tunnel ("Stop Instance…" in the menu, 4.5). The UI confirms first (section
// 7, rule 12). This manager's tunnels on that instance are disconnected first so their sessions end cleanly; the
// stop itself returns once EC2 accepted it, and the status is refreshed again when the instance has stopped.
func (m *Manager) StopInstance(id string) error {
	cfg, t, err := m.tunnelByID(id)
	if err != nil {
		return err
	}
	ctx := context.Background()
	p, err := NewPower(ctx, t)
	if err != nil {
		return err
	}
	for _, o := range cfg.Tunnels() {
		if o.Profile == t.Profile && o.Region == t.Region && o.Target == t.Target {
			m.Disconnect(o.Name, o.ID().String())
		}
	}
	if _, err := p.Stop(ctx); err != nil {
		if tunnel.Classify(err) == tunnel.ReasonCredentials {
			return &CredentialsError{Profile: t.Profile, Err: err}
		}
		return err
	}
	go m.refreshInstances(ctx, t.Profile) // shows "stopping" right away
	go func() {
		if err := p.WaitStopped(ctx); err != nil {
			m.hooks.emit(Event{Tunnel: t.Name, Level: Warn, Notify: true, Msg: msg.From(err)})
		}
		m.refreshInstances(ctx, t.Profile)
	}()
	return nil
}

// RemoveTunnels removes tunnels from the config ("Remove from Config…" in the menu and the scan window, 4.3). The UI
// confirms first. Only IDs of tunnels in the config are accepted (5.4); running ones are disconnected first.
func (m *Manager) RemoveTunnels(ids []string) (*RemoveResult, error) {
	var ts []*config.Tunnel
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		_, t, err := m.tunnelByID(id)
		if err != nil {
			return nil, err
		}
		ts = append(ts, t)
	}
	if len(ts) == 0 {
		return &RemoveResult{}, nil
	}
	for _, t := range ts {
		m.Disconnect(t.Name, t.ID().String())
	}
	out, newCfg, res, err := RemoveTunnels(m.env, m.cfgPath, ts, m.configOptions())
	if err != nil {
		return nil, err
	}
	m.watcher.NoteWritten(out, newCfg) // our own write: hot reload does not notify (4.8)
	m.mu.Lock()
	m.cfg, m.cfgErr = newCfg, nil
	for _, t := range ts {
		delete(m.status, t.ID().String())
		delete(m.instances, t.ID().String())
	}
	m.mu.Unlock()
	RegenSSHConfig(newCfg, m.hooks)
	m.emitAll()
	return res, nil
}
