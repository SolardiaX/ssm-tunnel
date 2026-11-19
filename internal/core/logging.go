package core

import (
	"log/slog"
	"path/filepath"
	"regexp"

	"ssm-tunnel/internal/logfile"
	"ssm-tunnel/internal/paths"
)

var reLogName = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// OpenLog 打开 core 的日志文件（在 paths.LogDir 下，按大小轮转）。serve 用 "core"，
// 每个 ssmt up 用 "up-<隧道名>"：多个 ssmt up 可以并存，各写各的文件，轮转时不会互相冲突。
// 打不开时返回丢弃日志的 Logger，不影响运行。
func OpenLog(name string) (*slog.Logger, func()) {
	dir, err := paths.LogDir()
	if err != nil {
		return logfile.Logger(nil), func() {}
	}
	w, err := logfile.Open(filepath.Join(dir, reLogName.ReplaceAllString(name, "_")+".log"), 0, 0)
	if err != nil {
		return logfile.Logger(nil), func() {}
	}
	return logfile.Logger(w), func() { w.Close() }
}

// WithLog 让 core 发出的所有事件同时写进日志：隧道启停和原因、每次推送的公钥指纹（4.6：可以和 CloudTrail 里的
// SendSSHPublicKey 记录对照）、各种错误。日志经过 logfile 的脱敏，不会留下 token。
func WithLog(h Hooks, log *slog.Logger) Hooks {
	next := h.Emit
	h.Emit = func(e Event) {
		switch {
		case e.Status != nil:
			s := e.Status
			log.Info("隧道状态", "tunnel", s.Name, "state", s.State, "active", s.Active, "reason", s.Reason, "error", s.LastError)
		case e.AccountsChanged:
		default:
			lv := slog.LevelInfo
			switch e.Level {
			case Warn:
				lv = slog.LevelWarn
			case Error:
				lv = slog.LevelError
			}
			log.Log(nil, lv, e.Text, "tunnel", e.Tunnel)
		}
		if next != nil {
			next(e)
		}
	}
	return h
}
