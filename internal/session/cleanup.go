package session

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/aws/smithy-go"

	"ssm-tunnel/internal/plugin"
	"ssm-tunnel/internal/proc"
	"ssm-tunnel/internal/state"
)

// TerminateFunc calls TerminateSession for a given profile and region.
type TerminateFunc func(ctx context.Context, profile, region, sessionID string) error

// CleanupResult is the result of one startup cleanup.
type CleanupResult struct {
	KilledPlugins []int    // orphan plugin processes that were killed
	Terminated    []string // sessions for which TerminateSession succeeded
	Kept          []string // records that cannot be cleaned up yet and are kept for next time (e.g. expired credentials), with the reason
	Skipped       int      // records whose owner is still alive, so not orphans
}

// Cleanup cleans up leftover plugin processes and orphan sessions on the AWS side (4.5).
//
// It relies only on the local pids/ records and never calls ssm:DescribeSessions (the least-privilege
// policy in section 6 does not grant it):
//   - Owner (the ssmt process that started the plugin) still alive: not an orphan, never touched;
//     several ssmt connect processes can coexist.
//   - Owner dead: if the plugin is still alive and its identity is confirmed as
//     session-manager-plugin, kill it; then call TerminateSession with the recorded session ID and
//     delete the record on success.
//
// Only sessions recorded locally are terminated; sessions opened by other machines or tools are never
// touched. "A session the same user opened on another machine" and "a session I leaked" look identical
// on the AWS side; only the local record tells them apart.
func Cleanup(ctx context.Context, stateDir, selfName string, terminate TerminateFunc) (*CleanupResult, error) {
	recs, bad, err := state.ReadPIDs(stateDir)
	if err != nil {
		return nil, err
	}
	for _, path := range bad {
		os.Remove(path)
	}
	res := &CleanupResult{}
	for _, rec := range recs {
		if rec.OwnerPID == os.Getpid() || proc.Is(rec.OwnerPID, selfName) {
			res.Skipped++
			continue
		}
		if proc.Is(rec.PID, plugin.Binary) || orphanWorker(rec.PID, selfName) {
			proc.Terminate(rec.PID, plugin.StopGrace)
			res.KilledPlugins = append(res.KilledPlugins, rec.PID)
		}
		if rec.SessionID == "" {
			state.RemovePID(stateDir, rec.TunnelID)
			continue
		}
		tctx, cancel := context.WithTimeout(ctx, CallTimeout)
		err := terminate(tctx, rec.Profile, rec.Region, rec.SessionID)
		cancel()
		if err != nil && !alreadyGone(err) {
			res.Kept = append(res.Kept, fmt.Sprintf("%s (session %s): %v", rec.TunnelID, rec.SessionID, err))
			continue
		}
		if err == nil {
			res.Terminated = append(res.Terminated, rec.SessionID)
		}
		state.RemovePID(stateDir, rec.TunnelID)
	}
	return res, nil
}

// alreadyGone reports whether the session no longer exists (in which case the record can simply be
// deleted).
func alreadyGone(err error) bool {
	var api smithy.APIError
	if errors.As(err, &api) {
		switch api.ErrorCode() {
		case "DoesNotExistException", "ResourceNotFoundException", "InvalidSessionId":
			return true
		}
	}
	return false
}

// orphanWorker reports whether pid is a leftover `ssmt session-worker` (5.1): the same executable as us, and orphaned
// (its parent is gone, so it was re-parented to pid 1). A worker normally exits on its own when its owner's pipe
// closes; this covers one that did not. A live ssmt that merely reused the pid has a living parent and is left
// alone. Where the parent can't be read (Windows), workers end with their owner's Job Object instead.
func orphanWorker(pid int, selfName string) bool {
	if !proc.Is(pid, selfName) {
		return false
	}
	ppid, err := proc.Parent(pid)
	return err == nil && ppid == 1
}
