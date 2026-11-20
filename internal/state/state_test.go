package state

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestLoadMissing(t *testing.T) {
	st, err := Load(t.TempDir())
	if err != nil || st == nil {
		t.Fatalf("missing file should return empty state: %v", err)
	}
}

func TestLoadCorruptStillUsable(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, FileName), []byte("{not json"), 0o600)
	st, err := Load(dir)
	if err == nil {
		t.Fatal("corrupt file should return an error")
	}
	if st == nil {
		t.Fatal("corrupt file should still return a usable empty state")
	}
	st.MarkShown("x", time.Now()) // must not panic
}

func TestSaveRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested")
	now := time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC)
	st := &State{LoggedInProfiles: []string{"global"}, AutoLogin: true, NameSeq: 3,
		SSHKey: &SSHKey{Fingerprint: "SHA256:abc", CreatedAt: now}}
	st.ConfirmRDP("p/r/i-1:3389", "ssmt-a", []string{"Remote Desktop Users"})
	if err := st.Save(dir); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(filepath.Join(dir, FileName)); fi.Mode().Perm() != 0o600 {
			t.Fatalf("state file mode should be 0600, got %v", fi.Mode().Perm())
		}
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.NameSeq != 3 || !got.AutoLogin || got.SSHKey.Fingerprint != "SHA256:abc" || !got.SSHKey.CreatedAt.Equal(now) {
		t.Fatalf("unexpected content read back: %+v", got)
	}
}

func TestMarkShown(t *testing.T) {
	st := &State{}
	if !st.MarkShown("old-agent/i-1", time.Now()) {
		t.Fatal("first call should return true")
	}
	if st.MarkShown("old-agent/i-1", time.Now()) {
		t.Fatal("second call should return false")
	}
}

func TestRDPNeedsConfirm(t *testing.T) {
	st := &State{}
	id := "p/r/i-1:3389"
	if !st.RDPNeedsConfirm(id, "ssmt-a", []string{"A"}) {
		t.Fatal("never confirmed should need confirmation")
	}
	st.ConfirmRDP(id, "ssmt-a", []string{"A", "B"})
	if st.RDPNeedsConfirm(id, "ssmt-a", []string{"B", "A"}) {
		t.Fatal("different group order is not a change")
	}
	if !st.RDPNeedsConfirm(id, "ssmt-b", []string{"A", "B"}) {
		t.Fatal("changed account name needs reconfirmation")
	}
	if !st.RDPNeedsConfirm(id, "ssmt-a", []string{"A"}) {
		t.Fatal("changed groups need reconfirmation")
	}
}

func TestPIDRecords(t *testing.T) {
	dir := t.TempDir()
	a := PIDRecord{TunnelID: "global/ap-northeast-1/i-0a1b2c3d4e5f67890:22", PID: 100, PluginPort: 62195, SessionID: "s-1", StartedAt: time.Now().UTC()}
	b := PIDRecord{TunnelID: "global/us-west-2/i-0b7f6e5d4c3b2a190:22", PID: 200}
	WritePID(dir, a)
	WritePID(dir, b)
	a.SessionID = "s-2" // session ID changed, overwrite
	WritePID(dir, a)
	os.WriteFile(filepath.Join(dir, PIDDir, "junk.json"), []byte("x"), 0o600)

	recs, bad, err := ReadPIDs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 || len(bad) != 1 || !strings.HasSuffix(bad[0], "junk.json") {
		t.Fatalf("recs=%+v bad=%v", recs, bad)
	}
	for _, r := range recs {
		if r.TunnelID == a.TunnelID && r.SessionID != "s-2" {
			t.Fatalf("should have the latest session ID: %+v", r)
		}
	}
	if err := RemovePID(dir, a.TunnelID); err != nil {
		t.Fatal(err)
	}
	if err := RemovePID(dir, a.TunnelID); err != nil {
		t.Fatal("repeated delete is not an error")
	}
	recs, _, _ = ReadPIDs(dir)
	if len(recs) != 1 || recs[0].TunnelID != b.TunnelID {
		t.Fatalf("only b should remain after delete: %+v", recs)
	}
}

func TestReadPIDsNoDir(t *testing.T) {
	recs, bad, err := ReadPIDs(t.TempDir())
	if err != nil || recs != nil || bad != nil {
		t.Fatalf("missing directory should return empty: %v %v %v", recs, bad, err)
	}
}
