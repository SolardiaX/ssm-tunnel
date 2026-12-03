package logfile

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRotate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs", "core.log")
	w, err := Open(path, 100, 3)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		fmt.Fprintf(w, "line %02d %s\n", i, strings.Repeat("x", 20))
	}
	w.Close()
	for _, name := range []string{"core.log", "core.log.1", "core.log.2"} {
		fi, err := os.Stat(filepath.Join(filepath.Dir(path), name))
		if err != nil {
			t.Fatalf("%s should exist: %v", name, err)
		}
		if fi.Size() > 100 {
			t.Fatalf("%s exceeds the size limit: %d", name, fi.Size())
		}
		if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode %v", name, fi.Mode().Perm())
		}
	}
	if _, err := os.Stat(path + ".3"); err == nil {
		t.Fatal("only 3 files should be kept")
	}
	last, _ := os.ReadFile(path)
	if !strings.Contains(string(last), "line 19") {
		t.Fatalf("latest content should be in core.log: %q", last)
	}
}

func TestRedact(t *testing.T) {
	token := strings.Repeat("AQoDYXdzEJr", 30)
	// A made-up access key ID, assembled at run time so secret scanners don't flag the source as a leak.
	keyID := "ASIA" + strings.Repeat("EXAMPLE0", 2)
	in := `plugin argv {"SessionId":"alice-0aaa","TokenValue":"` + token + `","StreamUrl":"wss://x"} key ` + keyID + ` public key SHA256:3q2+7wAbCdEf`
	got := string(Redact([]byte(in)))
	if strings.Contains(got, token[:40]) || strings.Contains(got, keyID) {
		t.Fatalf("token not removed: %s", got)
	}
	if !strings.Contains(got, `"TokenValue":"<REDACTED>"`) || !strings.Contains(got, "alice-0aaa") || !strings.Contains(got, "SHA256:3q2+7wAbCdEf") {
		t.Fatalf("normal content must not be removed: %s", got)
	}
}

func TestLoggerWritesThroughRedaction(t *testing.T) {
	path := filepath.Join(t.TempDir(), "core.log")
	w, _ := Open(path, 0, 0)
	Logger(w).Info("event", "text", `"TokenValue":"secret-token"`)
	w.Close()
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "secret-token") {
		t.Fatalf("%s", data)
	}
}
