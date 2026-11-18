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

// TerminateFunc 为某个 profile 和 region 调用 TerminateSession。
type TerminateFunc func(ctx context.Context, profile, region, sessionID string) error

// CleanupResult 是一次启动清理的结果。
type CleanupResult struct {
	KilledPlugins []int    // 结束掉的孤儿 plugin 进程
	Terminated    []string // 调用 TerminateSession 成功的会话
	Kept          []string // 暂时清理不了、留到下次的记录（比如凭证过期），附原因
	Skipped       int      // 主人还活着的记录，不属于孤儿
}

// Cleanup 清理残留的 plugin 进程和 AWS 侧的孤儿会话（4.5）。
//
// 只依赖本地的 pids/ 记录，不调用 ssm:DescribeSessions（第 6 节的最小权限策略不授权它）：
//   - 主人（拉起 plugin 的 ssmt 进程）还活着：不是孤儿，绝不动——多个 ssmt up 可以并存；
//   - 主人已死：plugin 若还活着且身份确认是 session-manager-plugin，就结束它；
//     然后用记录的会话 ID 调 TerminateSession，成功就删掉记录。
//
// 只终止本地有记录的会话，别的机器、别的工具开的会话永远不会碰到——
// "同一个人在另一台机器上开的会话"和"我泄漏的会话"在 AWS 侧长得一样，只有本地记录能区分。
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
		if proc.Is(rec.PID, plugin.Binary) {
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
			res.Kept = append(res.Kept, fmt.Sprintf("%s（会话 %s）：%v", rec.TunnelID, rec.SessionID, err))
			continue
		}
		if err == nil {
			res.Terminated = append(res.Terminated, rec.SessionID)
		}
		state.RemovePID(stateDir, rec.TunnelID)
	}
	return res, nil
}

// alreadyGone 判断会话是否已经不存在了（这时记录可以直接删）。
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
