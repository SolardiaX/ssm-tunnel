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

// PIDDir is the subdirectory of the state directory that holds plugin process records. One file per
// tunnel, so writers never conflict (4.9).
const PIDDir = "pids"

// PIDRecord is a tunnel's plugin process record, used on the next start to clean up leftover
// processes and orphaned sessions on the AWS side (4.5).
type PIDRecord struct {
	TunnelID string `json:"tunnel_id"`
	// OwnerPID is the ssmt process that started this plugin. While the owner is alive the record is not
	// an orphan, and other ssmt processes must never touch it (multiple ssmt connect may coexist, 4.9).
	OwnerPID int `json:"owner_pid"`
	// Profile and Region are used on the next start to create an SDK client and call TerminateSession.
	Profile   string    `json:"profile"`
	Region    string    `json:"region"`
	PID       int       `json:"pid"`
	StartedAt time.Time `json:"started_at"`
	// PluginPort is the local port the plugin actually listens on.
	PluginPort int `json:"plugin_port,omitempty"`
	// SessionID is the **latest** session ID. It changes when the plugin re-creates the session and must
	// be kept up to date (4.5).
	SessionID string `json:"session_id,omitempty"`
}

func pidFile(dir, tunnelID string) string {
	sum := sha256.Sum256([]byte(tunnelID))
	return filepath.Join(dir, PIDDir, hex.EncodeToString(sum[:8])+".json")
}

// WritePID atomically writes a tunnel's process record.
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

// RemovePID deletes a tunnel's process record. A missing record is not an error.
func RemovePID(dir, tunnelID string) error {
	err := os.Remove(pidFile(dir, tunnelID))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// ReadPIDs reads all process records. Corrupt records are skipped and their file names returned in
// bad, for the caller to log and delete.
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
