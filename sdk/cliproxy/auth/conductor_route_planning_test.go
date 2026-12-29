package auth

import (
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/auth/copilot"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
)

func TestAuthSelectionModelProtocols(t *testing.T) {
	const native = "gpt-6-luna-decisions"
	const chat = "gpt-6-luna"
	const alias = "shared-decisions-alias"
	entries := []copilot.Model{
		{ID: native, Endpoints: []string{copilot.Decisions}},
		{ID: chat, Endpoints: []string{copilot.Decisions}},
	}
	now := time.Now()
	active := copilot.NewCatalog(entries, now)
	expired := copilot.NewCatalog(entries, now.Add(-copilot.CatalogMaxAge))
	for _, tc := range []struct {
		name, provider, source string
		catalog                *copilot.Catalog
		declared               bool
		wantOrdinary           bool
		wantDecisions          bool
	}{
		{name: "chat only", provider: "other", source: native, wantOrdinary: true},
		{name: "both protocols", provider: "other", source: native, declared: true, wantOrdinary: true, wantDecisions: true},
		{name: "dedicated catalog route", provider: copilot.Provider, source: native, catalog: active, declared: true, wantDecisions: true},
		{name: "discovered endpoint on a chat model", provider: copilot.Provider, source: chat, catalog: active, declared: true, wantDecisions: true},
		{name: "legacy source only", provider: copilot.Provider, source: native, catalog: active, wantDecisions: true},
		{name: "expired grant with stale registration", provider: copilot.Provider, source: native, catalog: expired, declared: true},
		{name: "revoked grant with stale registration", provider: copilot.Provider, source: native, catalog: copilot.UnavailableCatalog, declared: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			auth := &Auth{ID: t.Name(), Provider: tc.provider, CopilotCatalog: tc.catalog}
			reg := registry.GetGlobalRegistry()
			reg.RegisterClient(auth.ID, auth.Provider, []*registry.ModelInfo{{
				ID: alias, SourceModelID: tc.provider + "/" + tc.source, SupportsDecisions: tc.declared,
			}})
			t.Cleanup(func() { reg.UnregisterClient(auth.ID) })
			if got := (authSelectionEligibility{}).allows(auth, alias); got != tc.wantOrdinary {
				t.Errorf("ordinary request allowed = %t, want %t", got, tc.wantOrdinary)
			}
			if got := (authSelectionEligibility{decisions: true}).allows(auth, alias); got != tc.wantDecisions {
				t.Errorf("Decisions request allowed = %t, want %t", got, tc.wantDecisions)
			}
		})
	}
}
