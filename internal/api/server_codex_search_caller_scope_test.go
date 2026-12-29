package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	proxyconfig "github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	sdkconfig "github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type capturePluginScheduler struct {
	mu       sync.Mutex
	requests []pluginapi.SchedulerPickRequest
}

func (s *capturePluginScheduler) PickAuth(_ context.Context, req pluginapi.SchedulerPickRequest) (pluginapi.SchedulerPickResponse, bool, error) {
	s.mu.Lock()
	s.requests = append(s.requests, req)
	s.mu.Unlock()
	if len(req.Candidates) == 0 {
		return pluginapi.SchedulerPickResponse{}, false, nil
	}
	return pluginapi.SchedulerPickResponse{
		Handled: true,
		AuthID:  req.Candidates[0].ID,
	}, true, nil
}

func (s *capturePluginScheduler) snapshot() []pluginapi.SchedulerPickRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]pluginapi.SchedulerPickRequest, len(s.requests))
	copy(out, s.requests)
	return out
}

func TestCodexAlphaSearchIsolatesSessionAffinityByCallerScope(t *testing.T) {
	cfg := &proxyconfig.Config{
		SDKConfig: sdkconfig.SDKConfig{
			APIKeys: []string{"caller-key-a", "caller-key-b"},
		},
	}
	server := newTestServerWithConfig(t, cfg)
	affinitySelector := auth.NewSessionAffinitySelector(&auth.RoundRobinSelector{})
	t.Cleanup(affinitySelector.Stop)
	server.handlers.AuthManager.SetSelector(affinitySelector)
	executor := &codexSearchCaptureExecutor{}
	server.handlers.AuthManager.RegisterExecutor(executor)
	for _, id := range []string{"codex-auth-a", "codex-auth-b"} {
		registry.GetGlobalRegistry().RegisterClient(id, "codex", []*registry.ModelInfo{{ID: "gpt-5.6-luna"}})
		t.Cleanup(func() {
			registry.GetGlobalRegistry().UnregisterClient(id)
		})
		credential := &auth.Auth{
			ID:       id,
			Provider: "codex",
			Status:   auth.StatusActive,
			Metadata: map[string]any{"access_token": id},
		}
		if _, errRegister := server.handlers.AuthManager.Register(context.Background(), credential); errRegister != nil {
			t.Fatalf("register Codex auth %s: %v", id, errRegister)
		}
	}

	const sharedPayload = `{"id":"shared-session-id","model":"gpt-5.6-luna"}`
	// Use A, B, B, A ordering so plain round-robin without affinity cannot pass by coincidence.
	for _, apiKey := range []string{"caller-key-a", "caller-key-b", "caller-key-b", "caller-key-a"} {
		req := httptest.NewRequest(http.MethodPost, "/v1/alpha/search", strings.NewReader(sharedPayload))
		req.Header.Set("Authorization", "Bearer "+apiKey)
		rr := httptest.NewRecorder()
		server.engine.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("key %s status = %d, want 200; body=%s", apiKey, rr.Code, rr.Body.String())
		}
	}

	if got, want := len(executor.authIDs), 4; got != want {
		t.Fatalf("selected auth count = %d, want %d", got, want)
	}
	if executor.authIDs[0] == executor.authIDs[1] {
		t.Fatalf("distinct callers with same session id collided on auth %q: %v", executor.authIDs[0], executor.authIDs)
	}
	if executor.authIDs[2] != executor.authIDs[1] {
		t.Fatalf("caller B second request got %q, want affinity %q", executor.authIDs[2], executor.authIDs[1])
	}
	if executor.authIDs[3] != executor.authIDs[0] {
		t.Fatalf("caller A second request got %q, want affinity %q", executor.authIDs[3], executor.authIDs[0])
	}
}
