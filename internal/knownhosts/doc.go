// Package knownhosts removes app-related entries from ~/.ssh/known_hosts (design doc 4.6).
//
// It only touches entries whose first field fully matches ^i-[0-9a-f]{8,17}$ and that are in the app's
// own config; everything else is kept as is. Before deleting it backs up to known_hosts.ssm-tunnel-bak,
// and writes via temp file + rename, preserving mode and owner. It never calls ssh-keygen -R; it does not
// guess about hashed entries but tells the user to handle them manually.
//
// This package does not decide which instances to remove. The caller passes the instance IDs, and they
// must come from the app's own config:
//   - forget <name>: the instance of that tunnel (after the instance was reinstalled in place);
//   - forget --stale: instances in the config that instance discovery found no longer exist in AWS;
//   - forget --all: the instances of all tunnels in the config.
//
// There is no "remove all i-* entries": that would delete records written outside the app and send every
// instance back to the first-trust prompt.
package knownhosts
