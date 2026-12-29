package auth

import (
	"net/http"
	"sync"
	"testing"
	"time"

	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type persistedRestoreRecord struct {
	authID           string
	sessionKey       string
	aliasSessionKeys []string
	provider         string
	model            string
	crossAccount     bool
	lastActiveAt     time.Time
	expiresAt        time.Time
}

type fakePersistedBindingStore struct {
	mu      sync.Mutex
	records map[string]persistedRestoreRecord
}

func newFakePersistedBindingStore() *fakePersistedBindingStore {
	return &fakePersistedBindingStore{records: make(map[string]persistedRestoreRecord)}
}

func (s *fakePersistedBindingStore) upsert(event pluginapi.SessionBindingRestoreEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records[event.BindingKey] = persistedRestoreRecord{
		authID:           event.AuthID,
		sessionKey:       event.SessionKey,
		aliasSessionKeys: append([]string(nil), event.AliasSessionKeys...),
		provider:         event.Provider,
		model:            event.Model,
		crossAccount:     event.CrossAccount,
		lastActiveAt:     event.ObservedAt,
		expiresAt:        event.ExpiresAt,
	}
}

func (s *fakePersistedBindingStore) lookup(key string) (persistedRestoreRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.records[key]
	return rec, ok
}

func (s *fakePersistedBindingStore) release(event pluginapi.SessionBindingRestoreReleaseEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	bindingSet := make(map[string]struct{}, len(event.BindingKeys))
	for _, bk := range event.BindingKeys {
		bindingSet[bk] = struct{}{}
	}
	sessionSet := make(map[string]struct{}, len(event.SessionKeys))
	for _, sk := range event.SessionKeys {
		sessionSet[sk] = struct{}{}
	}
	excludeModelSet := make(map[string]struct{}, len(event.ExcludeModels))
	for _, m := range event.ExcludeModels {
		excludeModelSet[m] = struct{}{}
	}
	for k, rec := range s.records {
		if event.AuthID != "" && rec.authID == event.AuthID {
			if _, protected := excludeModelSet[rec.model]; !protected {
				delete(s.records, k)
			}
			continue
		}
		if _, match := bindingSet[k]; match {
			delete(s.records, k)
			continue
		}
		if _, match := sessionSet[rec.sessionKey]; match {
			delete(s.records, k)
			continue
		}
		for _, aliasKey := range rec.aliasSessionKeys {
			if _, match := sessionSet[aliasKey]; match {
				delete(s.records, k)
				break
			}
		}
	}
}

func (s *fakePersistedBindingStore) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.records)
}

func newRestoreTestAuth(id string) *Auth {
	return &Auth{
		ID:       id,
		Provider: "claude",
		Status:   StatusActive,
	}
}

func newExplicitSessionOpts(sessionID string) cliproxyexecutor.Options {
	return cliproxyexecutor.Options{
		Headers:  http.Header{"X-Session-Id": []string{sessionID}},
		Metadata: map[string]any{},
	}
}

type restoreTestClock struct {
	mu  sync.Mutex
	cur time.Time
}

func newRestoreTestClock(start time.Time) *restoreTestClock {
	return &restoreTestClock{cur: start}
}

func (c *restoreTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cur
}

func (c *restoreTestClock) Advance(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cur = c.cur.Add(d)
	return c.cur
}

func TestSessionBindingRestore_Issue9130_DynamicRebindOnNeverDoesNotUndoPriorRelease(t *testing.T) {
	sel := NewSessionAffinitySelectorWithConfig(SessionAffinityConfig{
		TTL:            time.Hour,
		Fallback:       &FillFirstSelector{},
		RebindOn:       SessionAffinityRebindOnAny,
		RebindOnModels: []string{"claude-opus-4-1"},
	})
	t.Cleanup(sel.Stop)

	beforeEpoch := sel.cache.InvalidationEpoch()
	// Release disabled auth-1 while only claude-opus-4-1 is protected (claude-sonnet-4-5 is unprotected).
	sel.InvalidateDisabledAuth("auth-1")

	// Dynamically add claude-sonnet-4-5 to rebind-on: never AFTER the release occurred.
	sel.SetRebindOnModels([]string{"claude-opus-4-1", "claude-sonnet-4-5"})

	if !sel.cache.isReleasedAfterForModel("auth-1", []string{"header:s1"}, beforeEpoch, "claude-sonnet-4-5", "claude", "") {
		t.Fatal("adding claude-sonnet-4-5 to rebind-on: never retroactively undid its prior release")
	}
	if sel.cache.isReleasedAfterForModel("auth-1", []string{"header:s2"}, beforeEpoch, "claude-opus-4-1", "claude", "") {
		t.Fatal("protected claude-opus-4-1 was incorrectly marked released")
	}

	// Removing claude-opus-4-1 from rebind-on: never later must not retroactively mark the
	// untouched prior binding released either.
	sel.SetRebindOnModels(nil)
	if sel.cache.isReleasedAfterForModel("auth-1", []string{"header:s2"}, beforeEpoch, "claude-opus-4-1", "claude", "") {
		t.Fatal("clearing rebind-on: never retroactively marked previously protected model as released")
	}

	// Single atomic snapshot check: invalidateDisabledAuthWithProtectedModels returns
	// the exact protected model set used for cache invalidation.
	sel.SetRebindOnModels([]string{"claude-opus-4-1"})
	released, excluded := sel.invalidateDisabledAuthWithProtectedModels("auth-2")
	if !released || len(excluded) != 1 || excluded[0] != "claude-opus-4-1" {
		t.Fatalf("invalidateDisabledAuthWithProtectedModels = (released=%v, excluded=%v), want (true, [claude-opus-4-1])", released, excluded)
	}
}
