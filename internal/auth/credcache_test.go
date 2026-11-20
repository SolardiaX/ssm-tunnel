package auth

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Configs for the same profile share one credentials cache (no second credential fetch), across regions; Forget
// drops it.
func TestLoadConfigSharesCredentials(t *testing.T) {
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "config")
	os.WriteFile(cfgFile, []byte("[profile cachetest]\ncredential_process = /usr/bin/false\nregion = us-east-1\n"), 0o600)
	t.Setenv("AWS_CONFIG_FILE", cfgFile)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))
	t.Setenv("AWS_ACCESS_KEY_ID", "")
	ctx := context.Background()
	a, err := LoadConfig(ctx, "cachetest", "us-east-1")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := LoadConfig(ctx, "cachetest", "eu-west-1")
	if a.Credentials != b.Credentials {
		t.Fatal("configs of one profile must share the credentials cache")
	}
	Forget("cachetest")
	c, _ := LoadConfig(ctx, "cachetest", "us-east-1")
	if c.Credentials == a.Credentials {
		t.Fatal("Forget must drop the cached credentials")
	}
	Forget("cachetest")
}
