// Package relay is a pure bidirectional byte relay (design doc 4.5, "implementation notes for the
// relay layer").
//
//   - Wait for both directions to finish, preserving SSH half-close; assert interface{ CloseWrite() error }.
//   - The result channel's capacity equals the number of producers, so goroutines cannot leak.
//   - The accept loop exits only on net.ErrClosed or ctx cancellation; other errors continue with backoff.
//   - The relay layer has no timeouts; the upstream dial timeout is short, and a failure closes the
//     client right away.
//   - Never read any bytes from the client.
package relay
