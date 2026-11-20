package cli

import (
	"os"
	"os/exec"
	"testing"
	"time"

	"ssm-tunnel/internal/config"
	"ssm-tunnel/internal/state"
)

func TestTunnelRows(t *testing.T) {
	cfg, err := config.Load("../config/testdata/design-4.1.yaml", config.Options{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	tunnels := cfg.Tunnels()

	// The pid of a process that has already exited, simulating a stale record whose owner is dead.
	dead := exec.Command(os.Args[0], "-test.run=^$")
	dead.Run()

	state.WritePID(dir, state.PIDRecord{TunnelID: tunnels[0].ID().String(), OwnerPID: os.Getpid(), SessionID: "s-1", StartedAt: time.Now()})
	state.WritePID(dir, state.PIDRecord{TunnelID: tunnels[1].ID().String(), OwnerPID: dead.Process.Pid, SessionID: "s-2", StartedAt: time.Now()})

	rows := tunnelRows(cfg, dir)
	if len(rows) != 2 {
		t.Fatalf("%+v", rows)
	}
	if rows[0].Status != "connected" || rows[0].OwnerPID != os.Getpid() || rows[0].Kind != "ssh" {
		t.Errorf("a live owner should show connected: %+v", rows[0])
	}
	if rows[1].Status != "stale" || rows[1].Kind != "rdp" {
		t.Errorf("an exited owner should show a stale record: %+v", rows[1])
	}
}
