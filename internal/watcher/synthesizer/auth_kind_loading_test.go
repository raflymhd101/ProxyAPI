package synthesizer

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	sdkauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/auth"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func TestFileTokenStoreSetsDefaultOAuthAttrForNativeFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "meta-dca.json")
	if errWrite := os.WriteFile(path, []byte(`{"type":"meta","dca_token":"dca:legacy-token"}`), 0o600); errWrite != nil {
		t.Fatalf("WriteFile() error = %v", errWrite)
	}
	store := sdkauth.NewFileTokenStore()
	store.SetBaseDir(dir)
	loaded, errList := store.List(context.Background())
	if errList != nil || len(loaded) != 1 {
		t.Fatalf("store.List() count=%d err=%v", len(loaded), errList)
	}
	if got := loaded[0].Attributes[coreauth.AttributeAuthKind]; got != coreauth.AuthKindOAuth {
		t.Fatalf("FileTokenStore native meta DCA Attributes[auth_kind] = %q, want %q", got, coreauth.AuthKindOAuth)
	}
	loaded[0].Attributes[coreauth.AttributeAPIKey] = "sk-minted-from-dca"
	if got := loaded[0].AuthKind(); got != coreauth.AuthKindOAuth {
		t.Fatalf("AuthKind() after minting derived api_key = %q, want %q", got, coreauth.AuthKindOAuth)
	}
}

type rawMetadataOnlyPluginParser struct{}

type rawCodexMetadataOnlyPluginParser struct{}

func TestFileAPIKeyClassificationAcrossLoaders(t *testing.T) {
	cases := []struct {
		name     string
		provider string
		metadata map[string]any
		wantKind string
	}{
		{
			name:     "kimi explicit apikey",
			provider: "kimi",
			metadata: map[string]any{
				"type":         "kimi",
				"auth_kind":    "apikey",
				"access_token": "placeholder-static-credential",
			},
			wantKind: coreauth.AuthKindAPIKey,
		},
		{
			name:     "copilot explicit apikey",
			provider: "copilot",
			metadata: map[string]any{
				"type":         "copilot",
				"auth_kind":    "apikey",
				"access_token": "placeholder-static-credential",
			},
			wantKind: coreauth.AuthKindAPIKey,
		},
		{
			name:     "codex explicit api_key alias",
			provider: "codex",
			metadata: map[string]any{
				"type":         "codex",
				"auth_kind":    "api_key",
				"access_token": "placeholder-static-credential",
			},
			wantKind: coreauth.AuthKindAPIKey,
		},
		{
			name:     "kimi explicit api-key alias",
			provider: "kimi",
			metadata: map[string]any{
				"type":         "kimi",
				"auth_kind":    "api-key",
				"access_token": "placeholder-static-credential",
			},
			wantKind: coreauth.AuthKindAPIKey,
		},
		{
			name:     "codex use_siwc overrides apikey",
			provider: "codex",
			metadata: map[string]any{
				"type":         "codex",
				"auth_kind":    "apikey",
				"use_siwc":     true,
				"access_token": "placeholder-static-credential",
			},
			wantKind: coreauth.AuthKindOAuth,
		},
		{
			name:     "kimi without explicit auth_kind defaults to oauth",
			provider: "kimi",
			metadata: map[string]any{
				"type":         "kimi",
				"access_token": "placeholder-oauth-token",
			},
			wantKind: coreauth.AuthKindOAuth,
		},
		{
			name:     "explicit oauth2 normalizes to oauth",
			provider: "kimi",
			metadata: map[string]any{
				"type":      "kimi",
				"auth_kind": "oauth2",
			},
			wantKind: coreauth.AuthKindOAuth,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "cred.json")
			raw, errMarshal := json.Marshal(tc.metadata)
			if errMarshal != nil {
				t.Fatal(errMarshal)
			}
			if errWrite := os.WriteFile(path, raw, 0o600); errWrite != nil {
				t.Fatal(errWrite)
			}

			store := sdkauth.NewFileTokenStore()
			store.SetBaseDir(dir)
			stored, errList := store.List(t.Context())
			if errList != nil || len(stored) != 1 {
				t.Fatalf("store.List: count=%d err=%v", len(stored), errList)
			}

			sctx := &SynthesisContext{
				Config:            &config.Config{},
				AuthDir:           dir,
				Now:               time.Now(),
				StrictFileParsing: true,
			}
			synthesized, errSynthesize := SynthesizeAuthFile(sctx, path, raw)
			if errSynthesize != nil || len(synthesized) != 1 {
				t.Fatalf("SynthesizeAuthFile: count=%d err=%v", len(synthesized), errSynthesize)
			}
			scanned, errScan := NewFileSynthesizer().Synthesize(sctx)
			if errScan != nil || len(scanned) != 1 {
				t.Fatalf("FileSynthesizer.Synthesize: count=%d err=%v", len(scanned), errScan)
			}

			if got := stored[0].AuthKind(); got != tc.wantKind {
				t.Errorf("stored AuthKind()=%q, want %q", got, tc.wantKind)
			}
			if got := synthesized[0].AuthKind(); got != tc.wantKind {
				t.Errorf("synthesized AuthKind()=%q, want %q", got, tc.wantKind)
			}
			if got := synthesized[0].Attributes[coreauth.AttributeAuthKind]; got != tc.wantKind {
				t.Errorf("synthesized Attributes[auth_kind]=%q, want %q", got, tc.wantKind)
			}
			if got := scanned[0].AuthKind(); got != tc.wantKind {
				t.Errorf("scanned AuthKind()=%q, want %q", got, tc.wantKind)
			}
			if tc.wantKind == coreauth.AuthKindAPIKey {
				check := (coreauth.RefreshPolicy{}).CredentialCheck(synthesized[0], time.Now(), time.Minute, true, coreauth.RefreshCapabilities{})
				if !check.Next.IsZero() {
					t.Errorf("CredentialCheck().Next = %v, want zero for apikey", check.Next)
				}
			}
		})
	}
}

type singleMetaPluginParser struct{}
