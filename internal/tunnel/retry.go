package tunnel

import (
	"context"
	"math/rand/v2"
	"time"
)

// Retry policy (the termination reason table in 4.5).
const (
	MaxRetries = 5
	// StableAfter: once the tunnel has run normally this long, the retry count resets.
	StableAfter = time.Minute
)

// Retry controls the retry pacing; every field can be replaced in tests.
type Retry struct {
	// Base is the delay before the first retry; it doubles each time after that.
	Base time.Duration
	// ThrottleBase is the starting delay when throttled: we are the load, so start higher.
	ThrottleBase time.Duration
	Max          time.Duration
	Sleep        func(ctx context.Context, d time.Duration) bool
	Jitter       func(d time.Duration) time.Duration
	Now          func() time.Time
}

// DefaultRetry is the default retry pacing.
func DefaultRetry() Retry {
	return Retry{Base: time.Second, ThrottleBase: 5 * time.Second, Max: time.Minute}
}

// retryable reports whether a termination reason is worth retrying. Retries for credentials, an
// offline instance, or access denied are byte-identical requests that can never succeed; idle
// disconnects and server-side idle timeouts do not reconnect, since "a session that ended is over"
// (section 2).
func retryable(r Reason) bool {
	return r == ReasonPluginDied || r == ReasonThrottled
}

// RetryEvent is reported each time a retry is decided.
type RetryEvent struct {
	Attempt int
	Delay   time.Duration
	Reason  Reason
}

// Run establishes the tunnel and re-establishes it on retryable failures, until the tunnel ends
// with a non-retryable reason or ctx is canceled. newTunnel returns a new Tunnel each time (a Tunnel
// can be used only once). onConnected is called after every successful connect.
func (rt Retry) Run(ctx context.Context, newTunnel func() *Tunnel, onConnected func(*Tunnel), onRetry func(RetryEvent)) (Reason, error) {
	rt = rt.withDefaults()

	attempt := 0
	for {
		tn := newTunnel()
		var started time.Time
		if err := tn.Connect(ctx); err == nil {
			started = rt.Now()
			if onConnected != nil {
				onConnected(tn)
			}
			select {
			case <-tn.Done():
			case <-ctx.Done():
				tn.Stop(ReasonUserStop)
			}
		}
		tn.Wait(10 * time.Second)
		r, err := tn.Result()
		if ctx.Err() != nil {
			return ReasonUserStop, nil
		}
		if !retryable(r) {
			return r, err
		}
		if !started.IsZero() && rt.Now().Sub(started) >= StableAfter {
			attempt = 0 // ran stably for a while, so restart the count
		}
		attempt++
		if attempt > MaxRetries {
			return r, err
		}
		base := rt.Base
		if r == ReasonThrottled {
			base = rt.ThrottleBase
		}
		d := base << (attempt - 1)
		if rt.Max > 0 && d > rt.Max {
			d = rt.Max
		}
		d = rt.Jitter(d)
		if onRetry != nil {
			onRetry(RetryEvent{Attempt: attempt, Delay: d, Reason: r})
		}
		if !rt.Sleep(ctx, d) {
			return ReasonUserStop, nil
		}
	}
}

func (rt Retry) withDefaults() Retry {
	if rt.Sleep == nil {
		rt.Sleep = func(ctx context.Context, d time.Duration) bool {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-t.C:
				return true
			case <-ctx.Done():
				return false
			}
		}
	}
	if rt.Jitter == nil {
		// Pick a random value in [d, 1.5d) so multiple tunnels do not retry in lockstep.
		rt.Jitter = func(d time.Duration) time.Duration { return d + time.Duration(rand.Int64N(max(int64(d)/2, 1))) }
	}
	if rt.Now == nil {
		rt.Now = time.Now
	}
	return rt
}
