// Package auth classifies profiles in ~/.aws/config and handles sign-in (design doc 4.2).
//
// Allowed: SSO, credential_process, and AssumeRole sourced from either of them (or with mfa_serial).
// Static-key profiles are shown disabled with a reason, not hidden. No credentials are stored.
// A failed silent refresh only sends a notification; it never opens a browser on its own.
// There are no scheduled expiry reminders.
package auth
