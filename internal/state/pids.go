package state

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ssm-tunnel/internal/atomicfile"
)

// PIDDir 是状态目录下存放 plugin 进程记录的子目录。每条隧道一个文件，天然不冲突（4.9）。
const PIDDir = "pids"

// PIDRecord 是一条隧道的 plugin 进程记录，供下次启动清理残留进程和 AWS 侧的孤儿会话（4.5）。
type PIDRecord struct {
	TunnelID string `json:"tunnel_id"`
	// OwnerPID 是拉起这个 plugin 的 ssmt 进程。主人还活着，这条记录就不是孤儿，
	// 别的 ssmt 进程绝不能动它（多个 ssmt up 可以并存，4.9）。
	OwnerPID int `json:"owner_pid"`
	// Profile 和 Region 用来在下次启动时创建 SDK 客户端，调用 TerminateSession。
	Profile   string    `json:"profile"`
	Region    string    `json:"region"`
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"started_at"`
	// PluginPort 是 plugin 实际监听的本地端口。
	PluginPort int `json:"plugin_port,omitempty"`
	// SessionID 是**最新**的会话 ID。plugin 重建会话时会变，必须持续更新（4.5）。
	SessionID string `json:"session_id,omitempty"`
}

func pidFile(dir, tunnelID string) string {
	sum := sha256.Sum256([]byte(tunnelID))
	return filepath.Join(dir, PIDDir, hex.EncodeToString(sum[:8])+".json")
}

// WritePID 原子写入一条隧道的进程记录。
func WritePID(dir string, rec PIDRecord) error {
	if err := os.MkdirAll(filepath.Join(dir, PIDDir), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(pidFile(dir, rec.TunnelID), append(data, '\n'), 0o600)
}

// RemovePID 删除一条隧道的进程记录。记录不存在不算错误。
func RemovePID(dir, tunnelID string) error {
	err := os.Remove(pidFile(dir, tunnelID))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// ReadPIDs 读出所有进程记录。损坏的记录跳过并在 bad 里返回文件名，由调用方记日志后删除。
func ReadPIDs(dir string) (recs []PIDRecord, bad []string, err error) {
	entries, err := os.ReadDir(filepath.Join(dir, PIDDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, PIDDir, e.Name())
		data, err := os.ReadFile(path)
		var rec PIDRecord
		if err != nil || json.Unmarshal(data, &rec) != nil || rec.TunnelID == "" {
			bad = append(bad, path)
			continue
		}
		recs = append(recs, rec)
	}
	return recs, bad, nil
}
