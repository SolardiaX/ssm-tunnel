// Package rpc is the JSON-RPC 2.0 link between the UI and the core (stdin/stdout, one message per
// line) (design doc 5.4).
//
// It listens on no socket. A hello handshake exchanges the protocol version first. The core
// revalidates every parameter. Messages never contain tokens, credentials, private keys, or RDP
// passwords (copying a password uses tunnel.copySecret). When the pipe closes, all tunnels are
// disconnected and the core exits (the core's lifetime follows the UI).
package rpc
