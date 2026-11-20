// Package connectinfo builds connection info (design doc 4.10.1) for `ssmt info` and tunnel.info.
//
// Copied commands must include -o HashKnownHosts=no. The address shown is always 127.0.0.1.
// The result never contains the RDP password.
package connectinfo
