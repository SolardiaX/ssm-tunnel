//go:build unix

package session

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/aws/smithy-go"

	"ssm-tunnel/internal/proc"
	"ssm-tunnel/internal/state"
)

func TestMain(m *testing.M) {
	if os.Getenv("CLEANUP_SLEEP_HELPER") != "" {
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// spawnAs starts a sleeping process named name from a copy of the test binary (in its own process
// group, like the plugin).
func spawnAs(t *testing.T, name string) *exec.Cmd {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	data, _ := os.ReadFile(os.Args[0])
	os.WriteFile(path, data, 0o755)
	cmd := exec.Command(path)
	cmd.Env = append(os.Environ(), "CLEANUP_SLEEP_HELPER=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go cmd.Wait() // reap it so it does not become a zombie
	t.Cleanup(func() { cmd.Process.Kill() })
	deadline := time.Now().Add(3 * time.Second)
	for !proc.Is(cmd.Process.Pid, name) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	return cmd
}

func deadPID(t *testing.T) int {
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

func TestCleanup(t *testing.T) {
	dir := t.TempDir()
	liveOwner := spawnAs(t, "ssmt")
	orphanPlugin := spawnAs(t, "session-manager-plugin")
	unrelated := spawnAs(t, "vim") // unrelated process that reused the plugin's pid
	dead := deadPID(t)

	recs := []state.PIDRecord{
		{TunnelID: "self", OwnerPID: os.Getpid(), SessionID: "s-self"},
		{TunnelID: "other-ssmt", OwnerPID: liveOwner.Process.Pid, PID: orphanPlugin.Process.Pid, SessionID: "s-live"},
		{TunnelID: "orphan", OwnerPID: dead, PID: orphanPlugin.Process.Pid, Profile: "p", Region: "r", SessionID: "s-orphan"},
		{TunnelID: "reused-pid", OwnerPID: dead, PID: unrelated.Process.Pid, SessionID: "s-reused"},
		{TunnelID: "gone", OwnerPID: dead, SessionID: "s-gone"},
		{TunnelID: "creds", OwnerPID: dead, SessionID: "s-creds"},
		{TunnelID: "no-session", OwnerPID: dead},
	}
	for _, r := range recs {
		state.WritePID(dir, r)
	}

	var mu sync.Mutex
	var calls []string
	term := func(_ context.Context, profile, region, id string) error {
		mu.Lock()
		calls = append(calls, id)
		mu.Unlock()
		switch id {
		case "s-gone":
			return &smithy.GenericAPIError{Code: "DoesNotExistException"}
		case "s-creds":
			return errors.New("ExpiredToken")
		}
		return nil
	}
	res, err := Cleanup(context.Background(), dir, "ssmt", term)
	if err != nil {
		t.Fatal(err)
	}

	if res.Skipped != 2 {
		t.Errorf("both records whose owner is alive must be left alone: skipped=%d", res.Skipped)
	}
	if len(res.KilledPlugins) != 1 || res.KilledPlugins[0] != orphanPlugin.Process.Pid {
		t.Errorf("only orphan plugins with confirmed identity should be killed: %v", res.KilledPlugins)
	}
	time.Sleep(100 * time.Millisecond)
	if proc.Alive(orphanPlugin.Process.Pid) {
		t.Error("orphan plugin should have been killed")
	}
	if !proc.Alive(unrelated.Process.Pid) {
		t.Error("must never kill when the pid was reused by an unrelated process")
	}
	sort.Strings(calls)
	if want := []string{"s-creds", "s-gone", "s-orphan", "s-reused"}; !equal(calls, want) {
		t.Errorf("TerminateSession should be called only for records whose owner is dead: %v", calls)
	}
	if len(res.Kept) != 1 {
		t.Errorf("with expired credentials the record is kept for next time: %v", res.Kept)
	}

	left, _, _ := state.ReadPIDs(dir)
	var ids []string
	for _, r := range left {
		ids = append(ids, r.TunnelID)
	}
	sort.Strings(ids)
	if want := []string{"creds", "other-ssmt", "self"}; !equal(ids, want) {
		t.Errorf("wrong remaining records: %v", ids)
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
