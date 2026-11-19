package tunnel

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"time"

	"ssm-tunnel/internal/relay"
)

// 时间预算。
const (
	ReadyTimeout   = 30 * time.Second // 等 plugin 就绪
	DialTimeout    = 5 * time.Second  // 连接 plugin 的端口：要短，失败立刻关客户端（4.5）
	TerminateAfter = 15 * time.Second // 后台 TerminateSession 的预算
	maxDialFails   = 3                // 连续拨号失败多少次就把隧道置为出错（4.6）
)

// State 是隧道状态。
type State int

const (
	StateStopped State = iota
	StateConnecting
	StateConnected
	StateDraining
)

// Session 是 StartSession 的结果。
type Session struct {
	ID       string
	Response []byte // 交给 plugin 的响应 JSON，含 token，不能进日志
	Request  []byte
	Endpoint string
}

// Proc 是运行中的 plugin（plugin.Process 实现了它；测试里用假的）。
type Proc interface {
	WaitReady(ctx context.Context, timeout time.Duration) (int, error)
	SessionID() string
	OnSessionChange(func(string))
	Reaped() <-chan struct{}
	Stopped() bool
	Stop()
	Tail() []string
}

// Deps 是隧道用到的外部能力，全部可注入。
type Deps struct {
	StartSession     func(ctx context.Context) (*Session, error)
	StartPlugin      func(s *Session) (Proc, error)
	TerminateSession func(ctx context.Context, sessionID string) error
	// PushKey 为 SSH 隧道在每个连接到达时推送公钥；nil 表示不推送（RDP 等）。
	PushKey func(ctx context.Context) (fingerprint string, err error)
	// OnEvent 接收状态变化和需要通知的事件，不要阻塞。
	OnEvent func(Event)
	// OnSessionID 在会话 ID 变化时调用（写 pids/ 记录）；空串表示会话已结束。
	OnSessionID func(id string)
	Log         *slog.Logger
	Now         func() time.Time
	Listen      listenFunc
}

// Options 是隧道的时间参数（来自配置的生效值）。
type Options struct {
	LocalPort         int
	IdleTimeout       time.Duration // 0 表示 app 不自动断开
	StartupGrace      time.Duration
	IdleSessionWindow time.Duration
}

// EventKind 是事件类型。
type EventKind int

const (
	EventConnected EventKind = iota
	EventStopped
	EventConnOpened
	EventConnClosed
	EventKeyPushed
	EventKeyPushFailed
	EventDialFailed
	EventSessionChanged
)

// Event 是隧道发出的事件。
type Event struct {
	Kind        EventKind
	Reason      Reason
	Err         error
	Active      int
	Fingerprint string
	SessionID   string
	PluginPort  int
}

// Tunnel 是一条运行中的隧道。一个 Tunnel 只用一次：Stop 之后要重新创建。
type Tunnel struct {
	opts Options
	deps Deps

	mu         sync.Mutex
	state      State
	active     int
	lastActive time.Time
	idleTimer  *time.Timer
	reason     Reason
	lastErr    error
	sessionID  string
	pluginPort int
	dialFails  int

	listeners *loopbackListeners
	proc      Proc
	cancel    context.CancelFunc
	done      chan struct{}
	bg        sync.WaitGroup
}

// New 创建一条隧道，不建立连接。
func New(opts Options, deps Deps) *Tunnel {
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.Log == nil {
		deps.Log = slog.New(slog.DiscardHandler)
	}
	if deps.OnEvent == nil {
		deps.OnEvent = func(Event) {}
	}
	return &Tunnel{opts: opts, deps: deps, done: make(chan struct{})}
}

// Done 在隧道结束（任何原因）后关闭。
func (t *Tunnel) Done() <-chan struct{} { return t.done }

// Result 返回结束原因和错误（只有算错误的原因才有错误）。
func (t *Tunnel) Result() (Reason, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.reason, t.lastErr
}

// PluginPort 返回 plugin 当前监听的端口（还没连上时为 0）。
func (t *Tunnel) PluginPort() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.pluginPort
}

// Status 返回当前状态和活跃连接数。
func (t *Tunnel) Status() (State, int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.state, t.active
}

// Connect 建立隧道（4.5 的第 3–5、7 步）。任何一步失败都完整回滚：
// 不能留下一个在监听但无法转发的端口，否则客户端会连上来然后挂住。
func (t *Tunnel) Connect(ctx context.Context) error {
	t.mu.Lock()
	if t.state != StateStopped || t.reason != ReasonNone {
		t.mu.Unlock()
		return errors.New("隧道已经建立过；断开后要重新创建")
	}
	t.state = StateConnecting
	t.mu.Unlock()

	// fail 回滚并记录结束原因。r 为 ReasonNone 时按 SDK 错误类型分类。
	fail := func(err error, r Reason, cleanup func()) error {
		if cleanup != nil {
			cleanup()
		}
		if r == ReasonNone {
			r = Classify(err)
		}
		t.mu.Lock()
		t.state, t.reason = StateStopped, r
		if r.IsError() {
			t.lastErr = err // 只有算错误的原因才写入 lastError（4.5）
		}
		t.mu.Unlock()
		close(t.done)
		t.deps.OnEvent(Event{Kind: EventStopped, Reason: r, Err: t.lastErr})
		return err
	}

	// 第 3 步：直接 bind 两个栈，不要先查空闲再 bind（TOCTOU）。
	ls, err := listenLoopback(t.opts.LocalPort, t.deps.Listen)
	if err != nil {
		return fail(err, ReasonNone, nil)
	}
	// 第 4 步：StartSession。
	sess, err := t.deps.StartSession(ctx)
	if err != nil {
		return fail(err, ReasonNone, func() { ls.Close() })
	}
	terminate := func(id string) {
		if id == "" || t.deps.TerminateSession == nil {
			return
		}
		tctx, cancel := context.WithTimeout(context.Background(), TerminateAfter)
		defer cancel()
		if err := t.deps.TerminateSession(tctx, id); err != nil {
			t.deps.Log.Warn("TerminateSession 失败，留给下次启动清理", "session", id, "err", err)
		}
	}
	t.setSessionID(sess.ID)

	// 第 5 步：启动 plugin 并等它真的能连上。
	proc, err := t.deps.StartPlugin(sess)
	if err != nil {
		return fail(err, ReasonNone, func() { ls.Close(); terminate(sess.ID); t.setSessionID("") })
	}
	proc.OnSessionChange(func(id string) {
		if id == t.currentSessionID() {
			return // plugin 打印的第一个 banner 就是 StartSession 返回的那个 ID，不算变化
		}
		t.setSessionID(id)
		t.deps.OnEvent(Event{Kind: EventSessionChanged, SessionID: id})
	})
	port, err := proc.WaitReady(ctx, ReadyTimeout)
	if err != nil {
		r := classifyPluginOutput(proc.Tail())
		if r != ReasonPluginDied {
			err = fmt.Errorf("%s：%w", r, err)
		}
		if ctx.Err() != nil {
			r = ReasonUserStop // 等待就绪期间用户按了 Ctrl-C
		}
		return fail(err, r, func() {
			ls.Close()
			proc.Stop()
			terminate(t.takeSessionID())
		})
	}

	sctx, cancel := context.WithCancel(context.Background())
	t.mu.Lock()
	t.listeners, t.proc, t.pluginPort, t.cancel = ls, proc, port, cancel
	t.state = StateConnected
	t.lastActive = t.deps.Now()
	// 启动宽限期：建立后 startup_grace 内一直没有连接，就自动断开。
	if t.opts.StartupGrace > 0 {
		t.idleTimer = time.AfterFunc(t.opts.StartupGrace, t.idleFire)
	}
	t.mu.Unlock()

	for _, l := range []net.Listener{ls.V4, ls.V6} {
		if l == nil {
			continue
		}
		t.bg.Add(1)
		go func() {
			defer t.bg.Done()
			relay.Serve(sctx, l, t.handle, t.deps.Log)
		}()
	}
	go t.watchPlugin(proc)
	t.deps.OnEvent(Event{Kind: EventConnected, PluginPort: port, SessionID: t.currentSessionID()})
	return nil
}

func (t *Tunnel) setSessionID(id string) {
	t.mu.Lock()
	t.sessionID = id
	t.mu.Unlock()
	if t.deps.OnSessionID != nil {
		t.deps.OnSessionID(id)
	}
}

func (t *Tunnel) currentSessionID() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.sessionID
}

// takeSessionID 在锁内取出并清空记录的会话 ID：否则后台清理会看到一个还"活着"的 ID 指向已死会话（4.5）。
func (t *Tunnel) takeSessionID() string {
	t.mu.Lock()
	id := t.sessionID
	t.sessionID = ""
	t.mu.Unlock()
	if t.deps.OnSessionID != nil {
		t.deps.OnSessionID("")
	}
	return id
}

// watchPlugin 在 plugin 自己退出时结束隧道，并区分服务端空闲超时和真正的故障。
func (t *Tunnel) watchPlugin(p Proc) {
	<-p.Reaped()
	if p.Stopped() {
		return // 我们主动结束的，Stop 会处理
	}
	t.mu.Lock()
	idleFor := t.deps.Now().Sub(t.lastActive) // 墙钟差值，不数计时器（4.12）
	noConns := t.active == 0
	t.mu.Unlock()
	r := classifyPluginOutput(p.Tail())
	if r == ReasonPluginDied && noConns && t.opts.IdleSessionWindow > 0 && idleFor >= t.opts.IdleSessionWindow {
		r = ReasonServerIdle
	}
	t.stop(r, false)
}

// Stop 断开隧道。可以重复调用：空闲计时器、plugin 退出、用户操作、界面断开都可能触发它，
// 第一次调用决定结束原因，后续调用直接返回。
func (t *Tunnel) Stop(r Reason) { t.stop(r, false) }

// idleFire 是空闲计时器的回调。检查和状态切换在同一个临界区里完成：
// 否则"判定 0 连接 → 解锁 → 新连接被 accept → 继续拆隧道"会打断用户刚建立的连接（4.7）。
func (t *Tunnel) idleFire() { t.stop(ReasonIdle, true) }

func (t *Tunnel) stop(r Reason, onlyIfIdle bool) {
	t.mu.Lock()
	if t.state != StateConnected {
		t.mu.Unlock()
		return
	}
	if onlyIfIdle && t.active > 0 {
		t.mu.Unlock()
		return
	}
	t.state = StateDraining // accept 路径看到这个状态就拒绝新连接
	t.reason = r
	if r.IsError() {
		t.lastErr = errors.New(r.String())
	}
	if t.idleTimer != nil {
		t.idleTimer.Stop()
	}
	ls, proc, cancel := t.listeners, t.proc, t.cancel
	t.mu.Unlock()

	// 终止顺序固定（4.5）：取出并清空会话 ID → 杀进程组 → 等回收 → 后台 TerminateSession。
	id := t.takeSessionID()
	cancel()
	ls.Close() // 立即关闭本地监听：客户端再连会立刻得到 Connection refused，而不是挂住
	proc.Stop()
	t.bg.Add(1)
	go func() {
		defer t.bg.Done()
		if id == "" || t.deps.TerminateSession == nil {
			return
		}
		tctx, c := context.WithTimeout(context.Background(), TerminateAfter)
		defer c()
		if err := t.deps.TerminateSession(tctx, id); err != nil {
			t.deps.Log.Warn("TerminateSession 失败，留给下次启动清理", "session", id, "err", err)
		}
	}()

	t.mu.Lock()
	t.state = StateStopped
	err := t.lastErr
	t.mu.Unlock()
	close(t.done)
	t.deps.OnEvent(Event{Kind: EventStopped, Reason: r, Err: err})
}

// Wait 等后台工作（accept 循环、TerminateSession）全部结束。优雅退出时调用，带超时。
func (t *Tunnel) Wait(timeout time.Duration) bool {
	ch := make(chan struct{})
	go func() { t.bg.Wait(); close(ch) }()
	select {
	case <-ch:
		return true
	case <-time.After(timeout):
		return false
	}
}

// connOpened 返回 false 表示隧道已经在断开，调用方要直接关掉这个客户端连接（4.7）。
func (t *Tunnel) connOpened() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.state != StateConnected {
		return false
	}
	t.active++
	if t.idleTimer != nil {
		t.idleTimer.Stop() // 即使计时已触发也没关系：回调要拿同一把锁，并且会检查 active
	}
	return true
}

func (t *Tunnel) connClosed() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.active--
	t.lastActive = t.deps.Now()
	if t.state != StateConnected {
		return // 隧道已经在断开，不要再激活计时器
	}
	if t.active == 0 && t.opts.IdleTimeout > 0 {
		if t.idleTimer == nil {
			t.idleTimer = time.AfterFunc(t.opts.IdleTimeout, t.idleFire)
		} else {
			t.idleTimer.Reset(t.opts.IdleTimeout)
		}
	}
}

func (t *Tunnel) handle(client net.Conn) {
	defer client.Close()
	if !t.connOpened() {
		return
	}
	t.mu.Lock()
	active := t.active
	port := t.pluginPort
	t.mu.Unlock()
	t.deps.OnEvent(Event{Kind: EventConnOpened, Active: active})
	defer func() {
		t.connClosed()
		_, n := t.Status()
		t.deps.OnEvent(Event{Kind: EventConnClosed, Active: n})
	}()

	// 不读客户端的任何字节：推送由"连接到达"触发，不依赖内容（4.6）。
	if t.deps.PushKey != nil {
		fp, err := t.deps.PushKey(context.Background())
		if err != nil {
			// SSH 协议里没法给客户端回错误文本：快速关闭 + 写清原因（4.6）。
			t.deps.OnEvent(Event{Kind: EventKeyPushFailed, Err: err})
			return
		}
		t.deps.OnEvent(Event{Kind: EventKeyPushed, Fingerprint: fp})
	}

	upstream, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), DialTimeout)
	if err != nil {
		t.dialFailed(err)
		return
	}
	t.mu.Lock()
	t.dialFails = 0
	t.mu.Unlock()
	relay.Pipe(client, upstream, 0)
}

// dialFailed：plugin 卡住或变成僵尸时进程还在、监听也还在，正是"监听着但转发不了"。
// 连续失败 maxDialFails 次就把隧道置为出错并断开，而不是一个个静默关掉客户端连接（4.6）。
func (t *Tunnel) dialFailed(err error) {
	t.mu.Lock()
	t.dialFails++
	n := t.dialFails
	t.mu.Unlock()
	t.deps.OnEvent(Event{Kind: EventDialFailed, Err: err})
	if n >= maxDialFails {
		go t.stop(ReasonPluginDied, false)
	}
}
