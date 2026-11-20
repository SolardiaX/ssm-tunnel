// Package rdp implements Windows RDP account provisioning (design doc 4.11; off by default, enabled
// explicitly per tunnel).
//
// It only manages app-specific accounts with the ssmt- prefix; a derived name that is too long becomes
// ssmt-<prefix>-<4-hex hash>. A one-time RSA key is generated in memory and the password is fetched via an
// encrypted round trip over an AWS-StartNonInteractiveCommand session; the password never touches disk, logs
// or RPC. The core writes the clipboard via the native API and clears it after 60 seconds if unchanged.
package rdp
