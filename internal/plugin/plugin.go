package plugin

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Binary 是 plugin 可执行文件的名字。
const Binary = "session-manager-plugin"

// TestedVersion 是已经实测验证过直接启动参数格式的版本（4.5）。
const TestedVersion = "1.2.835.0"

// StopGrace 是 SIGTERM 之后等待退出的时间，超时就 SIGKILL（4.5）。
const StopGrace = 3 * time.Second

// Find 按顺序查找 plugin：随 app 打包的（ssmt 同目录，或 macOS app 包里的 Helpers），然后是 PATH。
func Find() (string, error) {
	name := Binary
	if isWindows {
		name += ".exe"
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for _, p := range []string{filepath.Join(dir, name), filepath.Join(dir, "..", "Helpers", name)} {
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
				return p, nil
			}
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("找不到 %s：随 app 打包的副本不存在，PATH 里也没有", Binary)
}

// Version 运行 `session-manager-plugin --version` 取版本号。
func Version(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return "", fmt.Errorf("取 %s 版本失败：%w", path, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// Spec 是直接启动 plugin 所需的参数（4.5 的 6 个位置参数）。
type Spec struct {
	Path string
	// Response 是 StartSession 响应的 JSON：{"SessionId","TokenValue","StreamUrl"}。
	// 含 token：不能进日志（7 节第 10 条）。
	Response []byte
	Region   string
	Profile  string
	// Request 是原始请求参数的 JSON。Parameters 的每个值都是数组。
	Request  []byte
	Endpoint string
}

func (s Spec) args() []string {
	return []string{string(s.Response), s.Region, "StartSession", s.Profile, string(s.Request), s.Endpoint}
}

// Process 是一个运行中的 plugin。
type Process struct {
	cmd    *exec.Cmd
	out    *outputScanner
	reaped chan struct{}
	err    error // 只在 reaped 关闭后读

	stopOnce sync.Once
	stopping chan struct{}
	group    processGroup
}

// Start 启动 plugin。参数用数组传，不经过 shell、不经过 aws CLI。
// 子进程放进独立的进程组（Unix）或 Job Object（Windows）：app 崩溃时 plugin 一起结束；
// 终端 Ctrl-C 的 SIGINT 也不会先把 plugin 打死，打乱"先取会话 ID、再 TerminateSession"的顺序。
func Start(spec Spec) (*Process, error) {
	cmd := exec.Command(spec.Path, spec.args()...)
	cmd.Env = os.Environ()
	out := newOutputScanner()
	// stdout 和 stderr 指向同一个加锁的 writer：两个拷贝 goroutine 并发写，必须自己加锁。
	cmd.Stdout, cmd.Stderr = out, out
	configureCmd(cmd)

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动 %s：%w", Binary, err)
	}
	p := &Process{cmd: cmd, out: out, reaped: make(chan struct{}), stopping: make(chan struct{})}
	group, err := newProcessGroup(cmd)
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return nil, err
	}
	p.group = group
	// cmd.Wait 只能有一个所有者：唯一的 reaper goroutine 调用它，其他等待方都读 reaped。
	go func() {
		p.err = cmd.Wait()
		out.flush()
		close(p.reaped)
		p.group.close()
	}()
	return p, nil
}

// PID 返回 plugin 进程的 pid。
func (p *Process) PID() int { return p.cmd.Process.Pid }

// Reaped 在进程被回收后关闭。
func (p *Process) Reaped() <-chan struct{} { return p.reaped }

// ExitErr 返回进程的退出结果，只能在 Reaped 关闭后调用。
func (p *Process) ExitErr() error {
	<-p.reaped
	return p.err
}

// SessionID 返回**当前**的会话 ID。plugin 在生命周期内会重建会话并打印新的 banner，
// 所有"这个会话是不是我的"的判断都必须用当前值，不能用 StartSession 返回的初始值（4.5）。
func (p *Process) SessionID() string { return p.out.sessionID() }

// OnSessionChange 注册会话 ID 变化时的回调（用来更新 pids/ 下的记录）。在输出扫描的 goroutine 里调用。
func (p *Process) OnSessionChange(f func(id string)) { p.out.setOnSession(f) }

// Port 返回 plugin 实际监听的本地端口，还没解析到时返回 0。
func (p *Process) Port() int { return p.out.port() }

// Tail 返回最近的输出行，用于判断失败类别（比如 ExpiredToken）。
func (p *Process) Tail() []string { return p.out.tail() }

// WaitReady 等 plugin 打印出端口并且真的能连上。进程先于端口死掉时立刻失败，不傻等超时。
func (p *Process) WaitReady(ctx context.Context, timeout time.Duration) (int, error) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-deadline.C:
			return 0, fmt.Errorf("%s 在 %v 内没有就绪", Binary, timeout)
		case <-p.reaped:
			return 0, &ExitedError{Err: p.err, Tail: p.out.tail()}
		case <-tick.C:
			port := p.out.port()
			if port == 0 {
				continue
			}
			c, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second)
			if err == nil {
				c.Close()
				return port, nil
			}
		}
	}
}

// ExitedError 表示 plugin 在就绪前退出了。Tail 是最后的输出，用于判断失败类别。
type ExitedError struct {
	Err  error
	Tail []string
}

func (e *ExitedError) Error() string {
	msg := fmt.Sprintf("%s 提前退出", Binary)
	if e.Err != nil {
		msg += "：" + e.Err.Error()
	}
	if n := len(e.Tail); n > 0 {
		msg += "（" + e.Tail[n-1] + "）"
	}
	return msg
}

func (e *ExitedError) Unwrap() error { return e.Err }

// Stop 结束 plugin 的整个进程组：先温和地请求退出，StopGrace 后强杀，然后等进程真正被回收。
// 可以重复调用。注意：杀进程**不会**结束 AWS 侧的会话，调用方还要 TerminateSession（4.5）。
func (p *Process) Stop() {
	p.stopOnce.Do(func() {
		close(p.stopping)
		select {
		case <-p.reaped:
			return
		default:
		}
		p.group.terminate()
		select {
		case <-p.reaped:
		case <-time.After(StopGrace):
			p.group.kill()
			<-p.reaped
		}
	})
	<-p.reaped
}

// Stopped 判断是不是我们主动结束的（区分"我主动杀的"和"它自己死的"，4.5 的终止原因）。
func (p *Process) Stopped() bool {
	select {
	case <-p.stopping:
		return true
	default:
		return false
	}
}

var (
	rePortLine    = regexp.MustCompile(`Port (\d+) opened for sessionId (\S+?)\.?$`)
	reSessionLine = regexp.MustCompile(`Starting session with SessionId: (\S+)`)
)

const tailLines = 20

// outputScanner 按行扫描 plugin 的输出。必须按行缓冲：banner 可能被管道切成两次 Write，
// 对原始 chunk 做正则会漏抓（4.5）。
type outputScanner struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	lines     []string
	sid       string
	p         int
	onSession func(string)
}

func newOutputScanner() *outputScanner { return &outputScanner{} }

func (o *outputScanner) Write(b []byte) (int, error) {
	o.mu.Lock()
	o.buf.Write(b)
	var changed []string
	for {
		line, err := o.buf.ReadString('\n')
		if err != nil {
			// 没有换行的残余放回去，等下一次 Write。
			o.buf.Reset()
			o.buf.WriteString(line)
			break
		}
		if id := o.handle(strings.TrimRight(line, "\r\n")); id != "" {
			changed = append(changed, id)
		}
	}
	cb := o.onSession
	o.mu.Unlock()
	if cb != nil {
		for _, id := range changed {
			cb(id)
		}
	}
	return len(b), nil
}

// handle 处理一行，返回变化后的会话 ID（没变化返回空串）。调用方持有锁。
func (o *outputScanner) handle(line string) string {
	if strings.TrimSpace(line) == "" {
		return ""
	}
	o.lines = append(o.lines, line)
	if len(o.lines) > tailLines {
		o.lines = o.lines[len(o.lines)-tailLines:]
	}
	var id string
	if m := reSessionLine.FindStringSubmatch(line); m != nil {
		id = m[1]
	}
	if m := rePortLine.FindStringSubmatch(line); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil {
			o.p = n
		}
		if id == "" {
			id = m[2]
		}
	}
	if id != "" && id != o.sid {
		o.sid = id
		return id
	}
	return ""
}

func (o *outputScanner) flush() {
	o.mu.Lock()
	var id string
	if rest := o.buf.String(); rest != "" {
		o.buf.Reset()
		id = o.handle(rest)
	}
	cb := o.onSession
	o.mu.Unlock()
	if id != "" && cb != nil {
		cb(id)
	}
}

func (o *outputScanner) sessionID() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.sid
}

func (o *outputScanner) port() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.p
}

func (o *outputScanner) tail() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.lines...)
}

func (o *outputScanner) setOnSession(f func(string)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.onSession = f
}
