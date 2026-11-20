package knownhosts

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

const sample = "# my comment\n" +
	"github.com ssh-ed25519 AAAAgithub\n" +
	"i-0a1b2c3d4e5f67890 ssh-ed25519 AAAAone\n" +
	"\n" +
	"i-0a1b2c3d4e5f67890 ecdsa-sha2-nistp256 AAAAone-ecdsa\r\n" +
	"i-0a1b2c3d4e5f67890,10.0.0.1 ssh-ed25519 AAAAmulti\n" +
	"@cert-authority i-0a1b2c3d4e5f67890 ssh-ed25519 AAAAca\n" +
	"|1|c2FsdA==|aGFzaA== ssh-ed25519 AAAAhashed\n" +
	"i-0123a45b67c89d0e1 ssh-ed25519 AAAAother\n" +
	"[127.0.0.1]:23001 ssh-ed25519 AAAAport\n" +
	"i-0a1b2c3d4e5f67890x ssh-ed25519 AAAAprefix-only\n" +
	"i-0a1b2c3d4e5f67890 ssh-ed25519 AAAAno-newline"

func TestPrepare(t *testing.T) {
	p, err := Prepare([]byte(sample), []string{"i-0a1b2c3d4e5f67890"})
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{
		{3, "i-0a1b2c3d4e5f67890", "ssh-ed25519"},
		{5, "i-0a1b2c3d4e5f67890", "ecdsa-sha2-nistp256"},
		{12, "i-0a1b2c3d4e5f67890", "ssh-ed25519"},
	}
	if !reflect.DeepEqual(p.Remove, want) {
		t.Fatalf("wrong entries to remove: %+v", p.Remove)
	}
	if p.Hashed != 1 {
		t.Fatalf("hashed entries: %d", p.Hashed)
	}
	wantOut := "# my comment\n" +
		"github.com ssh-ed25519 AAAAgithub\n" +
		"\n" +
		"i-0a1b2c3d4e5f67890,10.0.0.1 ssh-ed25519 AAAAmulti\n" +
		"@cert-authority i-0a1b2c3d4e5f67890 ssh-ed25519 AAAAca\n" +
		"|1|c2FsdA==|aGFzaA== ssh-ed25519 AAAAhashed\n" +
		"i-0123a45b67c89d0e1 ssh-ed25519 AAAAother\n" +
		"[127.0.0.1]:23001 ssh-ed25519 AAAAport\n" +
		"i-0a1b2c3d4e5f67890x ssh-ed25519 AAAAprefix-only\n"
	if string(p.out) != wantOut {
		t.Fatalf("other content should be kept as is:\n%q", p.out)
	}
}

func TestPrepareRejectsNonInstanceIDs(t *testing.T) {
	for _, bad := range []string{"github.com", "*", "i-", "[127.0.0.1]:23001", "i-0A1B2C3D"} {
		if _, err := Prepare([]byte(sample), []string{bad}); err == nil {
			t.Errorf("should reject %q", bad)
		}
	}
}

func TestForget(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "known_hosts")
	os.WriteFile(path, []byte(sample), 0o644)

	p, err := Forget(path, []string{"i-0123a45b67c89d0e1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Remove) != 1 {
		t.Fatalf("should remove 1 entry: %+v", p.Remove)
	}
	bak, _ := os.ReadFile(path + BackupSuffix)
	if string(bak) != sample {
		t.Fatal("backup should hold the content before cleanup")
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o644 {
			t.Fatalf("should keep the original mode: %v", fi.Mode().Perm())
		}
	}

	// With nothing to remove, no file is written and the existing backup is not overwritten.
	os.WriteFile(path+BackupSuffix, []byte("keep"), 0o600)
	p, err = Forget(path, []string{"i-0123a45b67c89d0e1"})
	if err != nil || len(p.Remove) != 0 {
		t.Fatalf("p=%+v err=%v", p, err)
	}
	if bak, _ := os.ReadFile(path + BackupSuffix); string(bak) != "keep" {
		t.Fatal("backup should not be rewritten when nothing is removed")
	}
}

func TestForgetMissingFile(t *testing.T) {
	p, err := Forget(filepath.Join(t.TempDir(), "known_hosts"), []string{"i-0123a45b67c89d0e1"})
	if err != nil || len(p.Remove) != 0 {
		t.Fatalf("a missing file should mean nothing to do: %+v %v", p, err)
	}
}
