// Package state reads and writes state.json and pids/ (design doc 4.1, 4.9).
//
// It stores runtime state only, never tokens, passwords or private keys; files are mode 0600.
// It is not covered by the shared state lock and is last-write-wins; every write uses a temp file +
// rename. Losing it only degrades behavior and never breaks functionality.
package state
