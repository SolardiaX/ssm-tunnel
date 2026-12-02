package core

import (
	"log/slog"
	"path/filepath"
	"regexp"

	"ssm-tunnel/internal/logfile"
	"ssm-tunnel/internal/msg"
	"ssm-tunnel/internal/paths"
)

var reLogName = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// OpenLog opens the core log file (under paths.LogDir, rotated by size). serve uses "core",
// each ssmt connect uses "connect-<tunnel name>": several ssmt connect can run side by side, each writing its own file, so rotations never collide.
// If the file cannot be opened it returns a Logger that discards output, without affecting operation.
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

// WithLog also writes every event core emits to the log: tunnel start/stop and reasons, the fingerprint of every pushed key (4.6: can be
// matched against SendSSHPublicKey records in CloudTrail), and errors. The log is redacted by logfile, so no tokens are kept.
func WithLog(h Hooks, log *slog.Logger) Hooks {
	next := h.Emit
	h.Emit = func(e Event) {
		switch {
		case e.Status != nil:
			s := e.Status
			log.Info("tunnel status", "tunnel", s.Name, "state", s.State, "active", s.Active, "reason", s.Reason, "error", logMsg(s.LastError))
		case e.AccountsChanged:
		default:
			lv := slog.LevelInfo
			switch e.Level {
			case Warn:
				lv = slog.LevelWarn
			case Error:
				lv = slog.LevelError
			}
			if e.Text != "" {
				log.Log(nil, lv, e.Text, "tunnel", e.Tunnel)
			} else if !e.Msg.IsZero() {
				log.Log(nil, lv, "message", "tunnel", e.Tunnel, "msg", e.Msg) // with the full error, see msg.M.LogValue
			}
		}
		if next != nil {
			next(e)
		}
	}
	return h
}

// logMsg avoids calling LogValue on a nil *msg.M.
func logMsg(m *msg.M) any {
	if m == nil {
		return ""
	}
	return *m
}
