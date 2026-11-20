// Package session handles AWS-side session cleanup and ownership decisions (design doc 4.5,
// "ownership criteria for orphan sessions").
//
// Active: equals the ID currently recorded by a tunnel -> leave it. Orphan: recorded in local state
// but no live process -> may be terminated. Foreign: no local record -> report only, never terminate
// (manual purge does not touch it either). The grace window must not be 0; when in doubt, let it be.
package session
