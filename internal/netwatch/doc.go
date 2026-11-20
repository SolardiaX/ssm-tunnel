// Package netwatch detects wake from sleep and network changes (design doc 4.12).
//
// Raw network changes are not used as triggers: after the address set changes, it must be stable
// for 3 consecutive ticks and contain a routable address before it is reported. A separate
// wall-clock jump check covers "woke up with the same addresses". Both signals merge into one
// single-flight entry point. The poll interval, stability threshold, and address-reading function are
// injectable fields so each tick can be unit tested.
package netwatch
