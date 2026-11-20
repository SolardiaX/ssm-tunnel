package probe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MissesToDead is how many consecutive end-to-end probe failures it takes to declare a tunnel dead
// (4.13).
const MissesToDead = 3

// Result is the verdict of one probe. It carries a human-readable reason even on success, used
// directly by the menu and logs (4.13).
type Result struct {
	Dead   bool
	Reason string
}

// Prober checks whether a tunnel is still alive.
//
// It never probes the core's own listener on 127.0.0.1:<port>: that always connects (to ourselves),
// even when the SSM tunnel behind it is dead. It probes only the plugin's random port, and end to end.
type Prober struct {
	// PluginPort returns the port the plugin is currently listening on.
	PluginPort func() int
	// EndToEnd makes one real round trip through the tunnel; nil means this tunnel gets no end-to-end
	// probe (an RDP server does not speak first; with agents older than 3.0.222 a session carries only
	// one connection, which the probe would use up).
	EndToEnd func(ctx context.Context, pluginPort int) error
	Timeout  time.Duration

	mu     sync.Mutex
	misses int
}

// Check runs one probe.
//
// Slow is not dead: on a high-latency link a slow round trip and a dead session look the same to a
// probe, and every misjudgment costs a full rebuild, in which case the check itself made the tunnel
// unusable. So end-to-end failures must repeat 3 times in a row before declaring death, and a success
// resets the count immediately; only "connection refused" on the plugin port is conclusive at once.
func (p *Prober) Check(ctx context.Context) Result {
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	port := p.PluginPort()
	if port == 0 {
		return Result{Dead: true, Reason: "plugin is not listening"}
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	c, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "tcp4", addr)
	if err != nil {
		if errors.Is(err, errConnRefused) {
			return Result{Dead: true, Reason: "plugin port refused the connection: the plugin is gone"}
		}
		return p.miss(fmt.Sprintf("dial plugin port failed: %v", err))
	}
	c.Close()
	if p.EndToEnd == nil {
		p.reset()
		return Result{Reason: "plugin port OK"}
	}
	ectx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := p.EndToEnd(ectx, port); err != nil {
		return p.miss(fmt.Sprintf("end-to-end probe failed: %v", err))
	}
	p.reset()
	return Result{Reason: "end to end OK"}
}

func (p *Prober) miss(why string) Result {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.misses++
	if p.misses >= MissesToDead {
		return Result{Dead: true, Reason: fmt.Sprintf("%s (%d in a row)", why, p.misses)}
	}
	return Result{Reason: fmt.Sprintf("%s (miss %d; disconnect after %d in a row)", why, p.misses, MissesToDead)}
}

func (p *Prober) reset() {
	p.mu.Lock()
	p.misses = 0
	p.mu.Unlock()
}

// SSHBanner is the end-to-end probe for SSH tunnels: it dials the plugin's port directly and reads
// the version banner the server sends first. It bypasses the core's listener, so it neither triggers
// a public key push nor counts as a connection.
func SSHBanner(ctx context.Context, pluginPort int) error {
	var d net.Dialer
	c, err := d.DialContext(ctx, "tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(pluginPort)))
	if err != nil {
		return err
	}
	defer c.Close()
	if dl, ok := ctx.Deadline(); ok {
		c.SetDeadline(dl)
	}
	buf := make([]byte, 64)
	n, err := c.Read(buf)
	if err != nil {
		return fmt.Errorf("no SSH banner received: %w", err)
	}
	if !strings.HasPrefix(string(buf[:n]), "SSH-") {
		return fmt.Errorf("received data is not an SSH banner: %q", buf[:n])
	}
	return nil
}
