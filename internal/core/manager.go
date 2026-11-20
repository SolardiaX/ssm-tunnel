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
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/plugin"
	"ssm-tunnel/internal/rdp"
	"ssm-tunnel/internal/state"
	"ssm-tunnel/internal/tunnel"
)

// DisconnectTimeout 是断开时等收尾（TerminateSession、RDP 密码失效）的上限。
const DisconnectTimeout = 40 * time.Second

// Manager 管理多条隧道，是 ssmt serve 背后的那一层（5.4）。它的生命周期跟随界面：
// 界面退出时 Shutdown 断开所有隧道（第 2 节）。
type Manager struct {
	env     *Env
	cfgPath string
	hooks   Hooks
	// SSOOutput 接收 aws sso login 的输出。serve 模式下必须是 stderr。
	SSOOutput io.Writer

	mu         sync.Mutex
	cfg        *config.Config
	cfgErr     error
	watcher    *config.Watcher
	runs       map[string]*run // 键是隧道标识
	status     map[string]TunnelStatus
	identities map[string]*auth.Identity
	scans      map[string]*ScanResult
	clipboard  *clipboard.Board
	instances  map[string]InstanceInfo // 键是隧道标识
	instCheck  map[string]time.Time    // 每个 profile 最近一次查询实例状态的时间

	// now 和 checkIdentity 可以在测试里替换。
	now           func() time.Time
	checkIdentity func(ctx context.Context, p auth.Profile) (*auth.Identity, error)
}

// 运行期间的静默续期（4.2）。
const (
	RenewCheckEvery = time.Minute
	RenewBefore     = 5 * time.Minute // 剩不到这么久就续期
)

// InstanceRefreshEvery 是定时查询实例状态的间隔（只针对已登录的 profile）。
const InstanceRefreshEvery = 5 * time.Minute

type run struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// NewManager 创建 Manager 并加载配置。配置有错时继续运行，错误放在快照里。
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

// setIdentity 记下验证过的身份（登录、连接、扫描时都会验证），并通知界面刷新账号区。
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

// refreshInstances 查询配置里这个 profile 下所有实例的状态，按 region 分组，每个 region 两个只读 API。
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
				m.env.Log.Warn("查询实例状态失败", "profile", profile, "region", region, "err", err)
			}
			continue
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

// renewLoop 定时检查已登录 profile 的凭证。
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

// renewOnce 是运行期间的静默续期（4.2）：开了自动登录时，凭证剩不到 RenewBefore 就静默续期
// （SSO 用缓存的刷新令牌、credential_process 重新运行，**绝不打开浏览器**）；失败、或者没开自动登录而已经过期，
// 就把账号标成未登录。都不发通知：只在凭证过期导致某个操作真的失败时才通知，避免定时提醒式的噪音。
// 判断用墙钟差值，睡眠醒来后也正确（4.12）。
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
						m.env.Log.Info("凭证已静默续期", "profile", name, "expires", fresh.Expires)
					}
					continue
				}
				if m.env.Log != nil {
					m.env.Log.Warn("静默续期失败", "profile", name, "err", err)
				}
				expired = true // 续不上：不等到点，直接标成未登录，免得菜单显示"已登录"误导人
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

// refreshLoggedIn 在后台刷新所有已登录 profile 的实例状态。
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

// refreshLoop 定时刷新已登录 profile 的实例状态。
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

// Run 启动后台工作（启动清理、配置监听、ssh_config 生成），直到 ctx 结束。
func (m *Manager) Run(ctx context.Context) {
	StartupCleanup(ctx, m.env.StateDir, m.hooks)
	RegenSSHConfig(m.config(), m.hooks)
	go m.refreshLoop(ctx)
	go m.renewLoop(ctx)
	if err := m.watcher.Run(ctx); err != nil && ctx.Err() == nil {
		m.hooks.emit(Event{Level: Warn, Text: "配置文件监听失败，改了配置请手动重新加载：" + err.Error()})
	}
}

func (m *Manager) config() *config.Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// onConfigEvent 处理配置的热加载结果（4.8）。
func (m *Manager) onConfigEvent(e config.Event) {
	if e.Err != nil {
		m.mu.Lock()
		m.cfgErr = e.Err
		m.mu.Unlock()
		m.hooks.emit(Event{Level: Error, Notify: true, Text: "配置有错误，仍使用上一份配置：\n" + e.Err.Error()})
		return
	}
	m.mu.Lock()
	m.cfg, m.cfgErr = e.Config, nil
	m.mu.Unlock()
	if e.Unchanged {
		m.hooks.emit(Event{Text: "配置没有变化"})
		return
	}
	for _, t := range e.Diff.Removed {
		m.Disconnect(t.Name, t.ID().String())
	}
	for _, c := range e.Diff.Changed {
		if c.Reconnect {
			// 改了连接参数：已连接的隧道先断开，不自动用新配置重连（4.8）。
			m.Disconnect(c.New.Name, c.New.ID().String())
		}
		if c.Renamed {
			m.hooks.emit(Event{Tunnel: c.New.Name, Level: Warn, Notify: true, Text: fmt.Sprintf(
				"%s 改名为 %s：SSH 别名会跟着变，VS Code、脚本或工具里保存的目标会失效", c.Old.Name, c.New.Name)})
		}
	}
	if e.Diff.SSHConfigAffected {
		RegenSSHConfig(e.Config, m.hooks)
	}
	if len(e.Diff.Added) > 0 {
		m.refreshLoggedIn() // 新加的隧道还没有实例状态
	}
	m.hooks.emit(Event{Notify: true, Text: "配置已重新加载：" + e.Diff.Summary()})
	m.emitAll()
}

func (m *Manager) emitAll() {
	for _, s := range m.Snapshot().Tunnels {
		s := s
		m.hooks.emit(Event{Tunnel: s.Name, Status: &s})
	}
}

// Account 是快照里的一个 profile。
type Account struct {
	Profile   string `json:"profile"`
	Kind      string `json:"kind"`
	Allowed   bool   `json:"allowed"`
	Reason    string `json:"reason,omitempty"`
	LoggedIn  bool   `json:"loggedIn"`
	AccountID string `json:"accountId,omitempty"`
	ExpiresIn string `json:"expiresIn,omitempty"`
	// InConfig 表示 config.yaml 里用到了这个 profile。界面的账号区只显示这些，其余收进"其他 profile"。
	InConfig bool `json:"inConfig"`
}

// Snapshot 是界面需要的完整状态（state.get）。**不含任何 token、凭证、私钥或 RDP 密码**（5.4）。
type Snapshot struct {
	Accounts  []Account      `json:"accounts"`
	Tunnels   []TunnelStatus `json:"tunnels"`
	Groups    []Group        `json:"groups"`
	SSHKey    *KeyInfo       `json:"sshKey,omitempty"`
	Config    ConfigInfo     `json:"config"`
	AutoLogin bool           `json:"autoLogin"`
	Plugin    string         `json:"plugin"`
}

// Group 是菜单里按 profile · region 的分组。
type Group struct {
	Profile string   `json:"profile"`
	Region  string   `json:"region"`
	Tunnels []string `json:"tunnels"` // 隧道标识，按配置顺序
}

// KeyInfo 是 app 管理的密钥的公开信息。公钥不是秘密，菜单里"复制公钥"用它。
type KeyInfo struct {
	Path        string `json:"path"`
	Fingerprint string `json:"fingerprint"`
	PublicKey   string `json:"publicKey"`
}

// ConfigInfo 是配置文件的路径和错误。
type ConfigInfo struct {
	Path  string `json:"path"`
	Error string `json:"error,omitempty"`
}

// Snapshot 返回当前状态。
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
	// 列表为空时也要输出 []，不能是 null：协议里这几个字段都是数组（配置里还没有隧道是常态）。
	snap := Snapshot{AutoLogin: st.AutoLogin, Plugin: m.env.PluginPath, Config: ConfigInfo{Path: m.cfgPath},
		Accounts: []Account{}, Tunnels: []TunnelStatus{}, Groups: []Group{}}
	if cfgErr != nil {
		snap.Config.Error = cfgErr.Error()
	}
	now := time.Now()
	used := map[string]bool{}
	for _, p := range cfg.Profiles {
		used[p.Name] = true
	}
	for _, p := range m.env.Profiles {
		a := Account{Profile: p.Name, Kind: string(p.Kind), Allowed: p.Allowed, Reason: p.Reason, InConfig: used[p.Name]}
		if id, ok := ids[p.Name]; ok {
			a.LoggedIn, a.AccountID, a.ExpiresIn = true, id.Account, id.ExpiresIn(now)
		}
		snap.Accounts = append(snap.Accounts, a)
	}
	groups := map[string]*Group{}
	var order []string
	for _, t := range cfg.Tunnels() {
		tid := t.ID().String()
		s, ok := status[tid]
		if !ok {
			s = TunnelStatus{ID: tid, Name: t.Name, LocalPort: t.LocalPort, State: "disconnected"}
			if _, denied := st.AccessDenied["start-session/"+tid]; denied {
				s.State = "no_access"
			}
		}
		s.Name, s.LocalPort = t.Name, t.LocalPort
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
	// 只接受配置里已有隧道的标识，不信任界面传来的任何值（5.4）。
	return nil, nil, &UsageError{fmt.Errorf("配置里没有标识为 %q 的隧道", id)}
}

// Connect 在后台建立一条隧道。已经在运行时直接返回。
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
	m.mu.Unlock()

	h := m.hooks
	h.Emit = func(e Event) {
		if e.Status != nil {
			// 合并实例状态和上一次推送公钥的时间：Connect 只知道隧道本身，事件直接转给界面会把它们覆盖掉。
			s := *e.Status
			m.mu.Lock()
			if s.LastKeyPush == "" {
				s.LastKeyPush = m.status[id].LastKeyPush
			}
			if info, ok := m.instances[id]; ok {
				s.Instance = &info
			}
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
		switch {
		case errors.As(err, &nf):
			// PingStatus 是缓存值：提示里要提供"仍然尝试连接"，不能把用户堵死（4.5）。
			m.hooks.emit(Event{Tunnel: t.Name, Level: Warn, Notify: true, Action: "force-connect", Text: nf.Msg})
		}
		if reason == tunnel.ReasonAccessDenied {
			// 第一次因为 AccessDenied 失败就记住，之后菜单里直接显示"无权连接"（4.5）。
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

// Disconnect 断开一条隧道并等它收尾。name 只用于提示。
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
		m.hooks.emit(Event{Tunnel: name, Level: Warn, Text: "断开超时，AWS 侧的会话留给下次启动清理"})
	}
}

// DisconnectAll 断开所有隧道（菜单里的"全部断开"和界面退出）。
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

// Info 返回连接信息（4.10.1）。**不含 RDP 密码。**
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
			rdpUser = s.RDPUser
		}
		m.mu.Unlock()
	}
	return connectinfo.Build(t, rdpUser), nil
}

// Login 登录一个 profile。SSO 无效时调用 aws sso login 在浏览器里授权——只在用户明确点了"登录"时才这样做，
// 绝不在启动或静默续期时自动打开浏览器（4.2）。
// force 为 true（菜单里的"重新登录"）时 SSO profile 跳过身份检查直接打开浏览器：
// 凭证还有效时检查会直接成功，用户点了却什么都没发生；检查本身也要 1～2 秒。
func (m *Manager) Login(ctx context.Context, profile string, force bool) (*auth.Identity, error) {
	p, ok := auth.Find(m.env.Profiles, profile)
	if !ok {
		return nil, &UsageError{fmt.Errorf("没有 profile %q", profile)}
	}
	if !p.Allowed {
		return nil, &UsageError{fmt.Errorf("profile %q 不可用：%s", p.Name, p.Reason)}
	}
	var id *auth.Identity
	var err error
	if force && p.Kind == auth.KindSSO {
		err = errors.New("重新登录")
	} else {
		id, err = auth.CheckIdentity(ctx, p)
	}
	if err != nil && p.Kind == auth.KindSSO && !errors.Is(err, auth.ErrEnvCredentials) {
		if lerr := auth.SSOLogin(ctx, p, m.SSOOutput); lerr != nil {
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

// SilentLogin 静默续期上次登录过的 profile：失败只返回错误，不打开浏览器（4.2）。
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

// Logout 把 profile 从自动登录列表中移除。app 不保存任何凭证，凭证在 AWS CLI / SDK 自己的缓存里。
func (m *Manager) Logout(profile string) {
	m.mu.Lock()
	delete(m.identities, profile)
	m.mu.Unlock()
	rememberLogin(m.env.StateDir, profile, false)
}

// ScanView 是给界面看的扫描结果（扫描确认框，4.3）。
type ScanView struct {
	ScanID     string            `json:"scanId"`
	Profile    string            `json:"profile"`
	Regions    []string          `json:"regions"`
	AllRegions bool              `json:"allRegions"`           // 扫的是账号里所有已启用的 region
	Skipped    []string          `json:"skipped,omitempty"`    // 无权访问、静默跳过的 region
	RegionNote string            `json:"regionNote,omitempty"` // 比如没有 ec2:DescribeRegions 权限时的说明
	NewRegions []string          `json:"newRegions,omitempty"` // 写入时会新记进这个 profile 的 regions
	Failed     map[string]string `json:"failed,omitempty"`
	Candidates []CandidateView   `json:"candidates"`
	Gone       []string          `json:"gone,omitempty"` // 实例已不存在的隧道标识
}

// CandidateView 是扫描确认框里的一行。Name 标签只用于显示，并且总是和实例 ID 一起显示（4.3）。
type CandidateView struct {
	InstanceID string `json:"instanceId"`
	Region     string `json:"region"`
	Label      string `json:"label"`
	Platform   string `json:"platform"`
	PingStatus string `json:"pingStatus,omitempty"`
	Name       string `json:"name,omitempty"`
	RemotePort int    `json:"remotePort,omitempty"`
	OSUser     string `json:"osUser,omitempty"`
	LocalPort  int    `json:"localPort,omitempty"`
	Writable   bool   `json:"writable"`
	Existing   string `json:"existing,omitempty"`
	Note       string `json:"note,omitempty"`
}

// Scan 扫描实例，结果暂存在 core 里，等用户确认后用 ScanID 写入。
func (m *Manager) Scan(ctx context.Context, profile string, opts ScanOptions) (*ScanView, error) {
	cfg := m.config()
	m.mu.Lock()
	id := m.identities[profile]
	m.mu.Unlock()
	// 菜单里显示已登录、离过期还早：不用再验一遍身份。
	opts.Verified = id != nil && (!id.CanExpire || id.Expires.IsZero() || time.Until(id.Expires) > RenewBefore)
	res, err := Scan(ctx, m.env, cfg, profile, opts)
	if err != nil {
		return nil, err
	}
	b := make([]byte, 8)
	rand.Read(b)
	sid := hex.EncodeToString(b)
	m.mu.Lock()
	m.scans = map[string]*ScanResult{sid: res} // 只保留最近一次
	m.mu.Unlock()
	v := &ScanView{ScanID: sid, Profile: profile, Regions: res.Regions, Failed: res.Failed,
		AllRegions: res.AllRegions, Skipped: res.Skipped, RegionNote: res.RegionNote, Candidates: []CandidateView{}}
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
		cv := CandidateView{InstanceID: c.Instance.ID, Region: c.Instance.Region, Label: c.Instance.Name, Platform: strings.TrimSpace(c.Instance.PlatformName + " " + c.Instance.PlatformVer),
			PingStatus: c.Instance.PingStatus, Writable: c.Writable && c.Existing == nil, Note: c.Note}
		if c.Existing != nil {
			cv.Existing = c.Existing.Profile + " / " + c.Existing.Name
		} else if c.Writable {
			cv.Name, cv.RemotePort, cv.OSUser, cv.LocalPort = c.Tunnel.Name, c.Tunnel.RemotePort, c.Tunnel.OSUser, c.Tunnel.LocalPort
		}
		v.Candidates = append(v.Candidates, cv)
	}
	for _, t := range res.Plan.Gone {
		v.Gone = append(v.Gone, t.ID().String())
	}
	return v, nil
}

// Apply 把用户在确认框里勾选的实例写入配置（只追加新实例，4.3）。
func (m *Manager) Apply(scanID string, instanceIDs []string) (int, error) {
	m.mu.Lock()
	res := m.scans[scanID]
	m.mu.Unlock()
	if res == nil {
		return 0, &UsageError{errors.New("扫描结果已过期，请重新扫描")}
	}
	sel := map[string]bool{}
	for _, id := range instanceIDs {
		sel[id] = true
	}
	out, newCfg, n, err := Apply(m.env, m.cfgPath, res, sel, m.configOptions())
	if err != nil || n == 0 {
		return n, err
	}
	// app 自己写入的内容：热加载时不再为它发通知（4.8）。
	m.watcher.NoteWritten(out, newCfg)
	m.mu.Lock()
	m.cfg, m.cfgErr = newCfg, nil
	m.mu.Unlock()
	RegenSSHConfig(newCfg, m.hooks)
	m.emitAll()
	go m.refreshInstances(context.Background(), res.Profile)
	return n, nil
}

// ReloadConfig 手动重新加载（菜单里的"重新加载"，用于 fsnotify 不可靠的网络文件系统）。
func (m *Manager) ReloadConfig() { m.watcher.Reload(true) }

// ConfigPath 返回配置文件路径，由界面用系统编辑器打开。
func (m *Manager) ConfigPath() string { return m.cfgPath }

// Settings 修改状态文件里的偏好。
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
		return &UsageError{fmt.Errorf("未知的设置 %q", key)}
	}
	return st.Save(m.env.StateDir)
}

// CopySecret 让 core 自己把 RDP 密码写进系统剪贴板，60 秒后在没被改过的前提下清除（4.11）。
// 界面只发指令，拿不到明文。
func (m *Manager) CopySecret(id string) error {
	_, pw, ok := m.env.Secrets.Get(id)
	if !ok {
		return &UsageError{errors.New("这条隧道没有可复制的 RDP 密码")}
	}
	return m.clipboard.WriteSecret(pw)
}

// Shutdown 断开所有隧道。界面退出（管道关闭）时调用：core 生命周期跟随界面（第 2 节）。
func (m *Manager) Shutdown() { m.DisconnectAll() }

// SelfCheck 是启动自检的结果（4.9），放在菜单顶部。
type SelfCheck struct {
	Plugin        string `json:"plugin"`
	PluginVersion string `json:"pluginVersion,omitempty"`
	// TestedVersion 是验证过的 plugin 版本（随 app 打包的就是它），界面的"关于"里据此标"已验证"。
	TestedVersion string   `json:"testedVersion"`
	Warnings      []string `json:"warnings,omitempty"`
}

// Check 做启动自检。
func (m *Manager) Check(ctx context.Context) SelfCheck {
	sc := SelfCheck{Plugin: m.env.PluginPath, TestedVersion: plugin.TestedVersion}
	if v, err := plugin.Version(ctx, m.env.PluginPath); err != nil {
		sc.Warnings = append(sc.Warnings, err.Error())
	} else {
		sc.PluginVersion = v
		if v != plugin.TestedVersion {
			sc.Warnings = append(sc.Warnings, fmt.Sprintf("plugin 版本 %s 未经验证（已验证 %s）", v, plugin.TestedVersion))
		}
	}
	if w := awsFilesMismatch(m.env.StateDir); w != "" {
		sc.Warnings = append(sc.Warnings, w)
	}
	return sc
}

// awsFilesMismatch 比对命令行记下的 AWS 配置文件和本进程读的是否一致。
// 界面版从 Finder 或登录项启动，不继承 shell 的 AWS_CONFIG_FILE 等环境变量。
func awsFilesMismatch(stateDir string) string {
	st, _ := state.Load(stateDir)
	cli := st.CLIAWSFiles
	if cli == nil {
		return ""
	}
	mine, err := auth.DefaultFiles()
	if err != nil || (mine.Config == cli.Config && mine.Credentials == cli.Credentials) {
		return ""
	}
	return fmt.Sprintf("命令行用的 AWS 配置是 %s，界面版读的是 %s（界面不继承 shell 的 AWS_CONFIG_FILE 等环境变量），两边看到的 profile 可能不一样",
		cli.Config, mine.Config)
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

// HostKeyEntry 是一条将被删除的主机密钥记录。
type HostKeyEntry struct {
	Line    int    `json:"line"`
	Host    string `json:"host"`
	KeyType string `json:"keyType"`
}

// HostKeyView 是清理主机密钥记录的预览或结果（4.6）。
type HostKeyView struct {
	Path    string            `json:"path"`
	Entries []HostKeyEntry    `json:"entries"`
	Hashed  int               `json:"hashed"`            // 无法判断归属的哈希条目，提示用户手工处理
	Skipped map[string]string `json:"skipped,omitempty"` // stale 时没能扫描的 profile
	Backup  string            `json:"backup,omitempty"`  // 实际删除后才有
}

func (m *Manager) hostKeyTargets(ctx context.Context, scope HostKeyScope, id string) ([]string, map[string]string, error) {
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

func hostKeyView(plan *knownhostsPlan, path string, skipped map[string]string) *HostKeyView {
	v := &HostKeyView{Path: path, Skipped: skipped, Entries: []HostKeyEntry{}}
	if plan != nil {
		v.Hashed = plan.Hashed
		for _, e := range plan.Remove {
			v.Entries = append(v.Entries, HostKeyEntry{Line: e.Line, Host: e.Host, KeyType: e.KeyType})
		}
	}
	return v
}

// HostKeyPreview 列出将要删除的记录。"全部"和"已不存在"必须先预览、让用户确认，再调用 HostKeyForget。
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

// HostKeyForget 删除记录。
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

// RDPList 列出实例上的 ssmt- 账号（删除前先列出来让用户确认，4.11）。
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

// RDPForget 删除实例上指定的 ssmt- 账号。只删 ssmt- 前缀的账号；删除是破坏性操作，界面必须每次确认（4.11）。
func (m *Manager) RDPForget(ctx context.Context, id string, users []string) ([]string, error) {
	if len(users) == 0 {
		return nil, &UsageError{fmt.Errorf("没有要删除的账号")}
	}
	for _, u := range users {
		if !rdp.ValidUser(strings.ToLower(u)) {
			return nil, &UsageError{fmt.Errorf("账号名 %q 不合法：只删 ssmt- 前缀的账号", u)}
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
