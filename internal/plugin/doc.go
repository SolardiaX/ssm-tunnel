// Package plugin starts and manages the session-manager-plugin child process (design doc 4.5).
//
// argv: response JSON, region, "StartSession", profile, request JSON, endpoint (verified against
// 1.2.835.0). No shell and no aws CLI in between. macOS/Linux use Setpgid; Windows uses a Job Object
// with KILL_ON_JOB_CLOSE. cmd.Wait() is called only by a single reaper goroutine, and the result is
// broadcast via close(reaped). The stdout/stderr tee writer must be locked and scanned line by line
// for the port line and the "Starting session with SessionId:" banner (the session ID changes and
// must be tracked continuously). Killing: SIGTERM -> 3 seconds -> SIGKILL, verifying process identity
// first. Startup cleanup finds PIDs by port, never by grepping command lines.
package plugin
