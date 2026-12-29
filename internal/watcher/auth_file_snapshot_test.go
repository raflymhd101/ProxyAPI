package watcher

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func TestSnapshotAuthFileRelativeAuthDir(t *testing.T) {
	// Keep the fixture on the working directory's volume without changing cwd.
	authDir, errMkdirTemp := os.MkdirTemp(".", "snapshot-relative-authdir-")
	if errMkdirTemp != nil {
		t.Fatal(errMkdirTemp)
	}
	t.Cleanup(func() {
		if errRemoveAll := os.RemoveAll(authDir); errRemoveAll != nil {
			t.Errorf("remove auth directory: %v", errRemoveAll)
		}
	})
	absoluteAuthDir, errAbs := filepath.Abs(authDir)
	if errAbs != nil {
		t.Fatal(errAbs)
	}
	absolutePath := filepath.Join(absoluteAuthDir, "account.json")
	if errWriteFile := os.WriteFile(absolutePath, []byte(`{"type":"codex"}`), 0o600); errWriteFile != nil {
		t.Fatal(errWriteFile)
	}
	w := &Watcher{authDir: authDir, config: &config.Config{AuthDir: authDir}}
	for _, path := range []string{absolutePath, filepath.Join(authDir, "account.json")} {
		auths, errSnapshotAuthFile := w.SnapshotAuthFile(path)
		if errSnapshotAuthFile != nil {
			t.Fatal(errSnapshotAuthFile)
		}
		if len(auths) != 1 {
			t.Fatalf("snapshot path=%q: got %d auths, want 1", path, len(auths))
		}
		if auths[0].ID != "account.json" || auths[0].Attributes[coreauth.AttributePath] != absolutePath {
			t.Fatalf("snapshot path=%q: ID=%q, source=%q; want account.json from %q", path, auths[0].ID, auths[0].Attributes[coreauth.AttributePath], absolutePath)
		}
	}
}
