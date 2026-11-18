package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/paths"
	"ssm-tunnel/internal/proc"
	"ssm-tunnel/internal/state"
)

type lsRow struct {
	Name      string `json:"name"`
	Profile   string `json:"profile"`
	Region    string `json:"region"`
	Target    string `json:"target"`
	Kind      string `json:"kind"`
	Address   string `json:"address"`
	Status    string `json:"status"` // connected / stale / disconnected / no_access
	OwnerPID  int    `json:"owner_pid,omitempty"`
	SessionID string `json:"session_id,omitempty"`
}

var statusText = map[string]string{
	"connected":    "● 已连接",
	"stale":        "◌ 有残留记录（下次启动时清理）",
	"disconnected": "○ 未连接",
	"no_access":    "⊗ 无权连接",
}

// selfName 是当前 ssmt 可执行文件的名字，用来确认记录的主人确实是 ssmt（防 pid 复用）。
func selfName() string {
	exe, err := os.Executable()
	if err != nil {
		return "ssmt"
	}
	return strings.TrimSuffix(filepath.Base(exe), ".exe")
}

func tunnelRows(cfg *config.Config, stateDir string) []lsRow {
	recs, _, _ := state.ReadPIDs(stateDir)
	byID := map[string]state.PIDRecord{}
	for _, r := range recs {
		byID[r.TunnelID] = r
	}
	st, _ := state.Load(stateDir)
	me := selfName()
	var rows []lsRow
	for _, t := range cfg.Tunnels() {
		kind := "tcp"
		switch {
		case t.SSH != nil:
			kind = "ssh"
		case t.RemotePort == 3389 || t.RDP != nil:
			kind = "rdp"
		}
		row := lsRow{Name: t.Name, Profile: t.Profile, Region: t.Region, Target: t.Target, Kind: kind,
			Address: fmt.Sprintf("127.0.0.1:%d", t.LocalPort), Status: "disconnected"}
		if rec, ok := byID[t.ID().String()]; ok {
			if proc.Is(rec.OwnerPID, me) {
				row.Status, row.OwnerPID, row.SessionID = "connected", rec.OwnerPID, rec.SessionID
			} else {
				row.Status = "stale"
			}
		} else if _, denied := st.AccessDenied["start-session/"+t.ID().String()]; denied {
			row.Status = "no_access"
		}
		rows = append(rows, row)
	}
	return rows
}

func cmdLs(args []string) (int, error) {
	asJSON := false
	for _, a := range args {
		if a != "--json" {
			return ExitUsage, errors.New("用法：ssmt ls [--json]")
		}
		asJSON = true
	}
	cfg, err := loadConfig()
	if err != nil {
		return ExitUsage, err
	}
	stateDir, err := paths.StateDir()
	if err != nil {
		return ExitUsage, err
	}
	rows := tunnelRows(cfg, stateDir)
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if rows == nil {
			rows = []lsRow{}
		}
		return ExitOK, enc.Encode(rows)
	}
	group := ""
	for _, r := range rows {
		if g := r.Profile + " · " + r.Region; g != group {
			group = g
			fmt.Println(g)
		}
		line := fmt.Sprintf("  %-16s %s  %-16s %s", r.Name, r.Target, r.Address, statusText[r.Status])
		if r.OwnerPID != 0 {
			line += fmt.Sprintf("（ssmt pid %d）", r.OwnerPID)
		}
		fmt.Println(line)
	}
	if len(rows) == 0 {
		fmt.Println("配置里还没有隧道；可以用 ssmt scan <profile> --apply 扫描实例")
	}
	return ExitOK, nil
}
