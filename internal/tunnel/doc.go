// Package tunnel manages the lifecycle of a single tunnel (design doc 4.5, 4.7).
//
// Connect flow: check credentials -> check PingStatus -> dual-stack bind with explicit address
// families (tcp4 127.0.0.1 + tcp6 [::1]) -> StartSession (with a custom Reason) -> start the plugin
// directly -> read the plugin's port -> accept connections and relay. A failure at any step must
// roll back completely; never leave a port that listens but cannot forward.
//
// A failed [::1] bind is classified by errno: EAFNOSUPPORT / EADDRNOTAVAIL fall back to IPv4 only;
// EADDRINUSE must fail and roll back the IPv4 listener, never fall back.
//
// The termination reason is an enum (ReasonIdle, ReasonUserStop, ReasonServerIdle, ...); only the
// error categories are written to lastError. Every termination path goes through one function: take
// and clear the session ID under the lock -> kill the process group -> wait for it to be reaped ->
// TerminateSession in the background. The idle check and the state transition must happen in the
// same critical section. All time decisions use wall-clock differences.
package tunnel
