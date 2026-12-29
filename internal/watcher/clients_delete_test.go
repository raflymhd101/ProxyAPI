package watcher

import (
	"os"
	"path/filepath"
	"testing"

	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func TestAuthDeleteFullScanIsNotFileRemoval(t *testing.T) {
	for _, filePresent := range []bool{true, false} {
		name := "file_absent"
		if filePresent {
			name = "file_present"
		}
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "accounts.json")
			if filePresent {
				if errWriteFile := os.WriteFile(path, []byte(`{"type":"plugin"}`), 0o600); errWriteFile != nil {
					t.Fatal(errWriteFile)
				}
			}
			auth := &coreauth.Auth{ID: "virtual", Attributes: map[string]string{coreauth.AttributePath: path}}
			coreauth.MarkPluginVirtualAuth(auth, path, 0)
			w := &Watcher{currentAuths: map[string]*coreauth.Auth{auth.ID: auth}, authQueue: make(chan AuthUpdate, 1)}
			updates := w.prepareAuthUpdatesLocked(nil, false)
			if len(updates) != 1 || updates[0].Action != AuthUpdateActionDelete || updates[0].IsFileRemoval() || updates[0].Auth != nil {
				t.Fatalf("expected unmarked full-scan delete, got %+v", updates)
			}
		})
	}
}
