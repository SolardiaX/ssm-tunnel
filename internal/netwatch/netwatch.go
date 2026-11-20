package netwatch

import (
	"context"
	"net"
	"sort"
	"strings"
	"time"
)

// Kind is the reason a check was triggered.
type Kind int

const (
	// NetworkChanged: the address set changed, then stabilized, and has a routable address.
	NetworkChanged Kind = iota
	// WallClockJump: the wall-clock gap between two ticks is far larger than the interval; the machine
	// just woke up.
	WallClockJump
)

func (k Kind) String() string {
	if k == WallClockJump {
		return "the machine just woke from sleep"
	}
	return "the network changed"
}

// Watcher detects wake from sleep and network changes (4.12). Its fields are injectable seams for
// tick-by-tick tests.
type Watcher struct {
	Interval      time.Duration            // default 2 seconds
	StableTicks   int                      // default 3 ticks
	JumpThreshold time.Duration            // how far the wall-clock gap may exceed the interval before it counts as a wake; default 30 seconds
	Addrs         func() ([]string, error) // defaults to reading the addresses of all UP interfaces
	Now           func() time.Time
	// OnTrigger is called when a liveness check is needed. Both signals merge into this one entry
	// point; Run calls it sequentially, so it is naturally single-flight: the next check does not start
	// until the previous one finishes.
	OnTrigger func(Kind)

	last     string // sorted address set
	pending  bool
	stable   int
	lastTick time.Time
	started  bool
}

func (w *Watcher) defaults() {
	if w.Interval <= 0 {
		w.Interval = 2 * time.Second
	}
	if w.StableTicks <= 0 {
		w.StableTicks = 3
	}
	if w.JumpThreshold <= 0 {
		w.JumpThreshold = 30 * time.Second
	}
	if w.Addrs == nil {
		w.Addrs = InterfaceAddrs
	}
	if w.Now == nil {
		w.Now = time.Now
	}
}

// Tick advances the state machine by one step and returns the triggers to report for it (possibly
// none). Run calls it once per interval.
func (w *Watcher) Tick(now time.Time, addrs []string) []Kind {
	w.defaults()
	var out []Kind
	sorted := append([]string(nil), addrs...)
	sort.Strings(sorted)
	set := strings.Join(sorted, ",")
	if !w.started {
		w.started, w.last, w.lastTick = true, set, now
		return out
	}

	// Wall-clock jump: the Ticker stalls during sleep, so look at the wall-clock difference rather than
	// counting ticks.
	jumped := now.Sub(w.lastTick) > w.Interval+w.JumpThreshold
	w.lastTick = now
	if jumped {
		if w.pending || set != w.last || !hasRoutable(sorted) {
			// The network is not back yet on wake, or the addresses are changing: checking now would only
			// misjudge tunnels as dead while there is no network. Fold it into the pending state and
			// report once when the addresses are stable and routable.
			w.pending = true
		} else {
			// Short sleep, back on the same network with the same address set: only the wall-clock jump can
			// detect it, so check right away.
			return append(out, WallClockJump)
		}
	}
	switch {
	case set != w.last:
		// Changed: record the new set, mark pending, restart the debounce window, do not report.
		w.last, w.pending, w.stable = set, true, 0
	case !w.pending:
		// A steady state is not a change.
	case !hasRoutable(sorted):
		// All interfaces down (e.g. torn down before sleep): stay pending until addresses return, never
		// report.
		w.stable = 0
	default:
		w.stable++
		if w.stable >= w.StableTicks {
			w.pending, w.stable = false, 0
			out = append(out, NetworkChanged)
		}
	}
	return out
}

// Run reads the address set once per interval and advances the state machine until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	w.defaults()
	t := time.NewTicker(w.Interval)
	defer t.Stop()
	w.step()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.step()
		}
	}
}

func (w *Watcher) step() {
	addrs, err := w.Addrs()
	if err != nil {
		addrs = nil
	}
	for _, k := range w.Tick(w.Now(), addrs) {
		if w.OnTrigger != nil {
			w.OnTrigger(k)
			// The check may have taken a long time; do not mistake that time for a wall-clock jump.
			w.lastTick = w.Now()
		}
	}
}

// hasRoutable reports whether the address set contains a routable address. Loopback, link-local
// (169.254.*, fe80::), and unspecified addresses do not count: they are exactly what remains while
// the machine is suspended, and treating them as a network would tear down healthy tunnels while
// there is no network.
func hasRoutable(addrs []string) bool {
	for _, a := range addrs {
		ip := net.ParseIP(a)
		if ip == nil {
			continue
		}
		if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			continue
		}
		return true
	}
	return false
}

// InterfaceAddrs returns the addresses on all UP interfaces (without masks).
func InterfaceAddrs() ([]string, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				out = append(out, n.IP.String())
			}
		}
	}
	return out, nil
}
