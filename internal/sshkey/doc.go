// Package sshkey manages the app-specific ed25519 key and EC2 Instance Connect pushes (design doc 4.6).
//
// The key lives in ~/.ssh/ssm-tunnel/ (directory 0700, private key 0600). The private key is never read
// after generation; pushes use only the public key. A push happens when each client connection arrives and
// is reused for 45 seconds; pushes have their own timeout (5-10 seconds) and a failure closes the connection
// immediately. Rotation uses temp file + rename while holding the push lock (plus the shared state lock
// across processes).
package sshkey
