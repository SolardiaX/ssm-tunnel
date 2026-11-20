// Package discovery scans instances in each region of a profile and generates tunnel config (design doc 4.3).
//
// Data sources: ssm:DescribeInstanceInformation + ec2:DescribeInstances (running / stopped only).
// Naming rules, port allocation (skipping ports in use and 3389), and flagging agents < 3.0.222 live here.
// Every SDK call passes the region explicitly and never relies on a default region (see section 6).
// The Name tag is for display only and never used to build commands or match instances.
//
// Write rules: only new instances are appended. "New" is decided by instance ID across the whole config,
// not per profile: when several profiles of the same account are scanned, an instance is written once,
// and the confirmation dialog marks it "already in <profile>/<name>".
// This step also yields the list of instances that are in the config but no longer exist,
// for hostkey forget --stale (4.6).
package discovery
