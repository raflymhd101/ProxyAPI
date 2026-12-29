package openai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/cache"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	runtimeexecutor "github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/api/handlers"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	sdkconfig "github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

const issue6332ReviewModel = "gemini-3.7-flash"

func issue6332ToolFrame() string {
	return `data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"id":"native-call","name":"lookup","args":{"key":"value"}},"thoughtSignature":"` + strings.Repeat("s", 128) + `"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":11,"candidatesTokenCount":22,"totalTokenCount":33}}}` + "\n\n"
}

func issue6332ReviewBase(t *testing.T, url string) (*handlers.BaseAPIHandler, *cliproxyauth.Manager) {
	t.Helper()
	cache.ClearAntigravityCredentialSignatures()
	t.Cleanup(cache.ClearAntigravityCredentialSignatures)
	manager := cliproxyauth.NewManager(nil, nil, nil)
	manager.RegisterExecutor(runtimeexecutor.NewAntigravityExecutor(&config.Config{}))
	auth := &cliproxyauth.Auth{ID: t.Name(), Provider: "antigravity", Status: cliproxyauth.StatusActive, Metadata: map[string]any{"access_token": "token", "expired": time.Now().Add(time.Hour).Format(time.RFC3339), "project_id": "project"}, Attributes: map[string]string{"base_url": url}}
	if _, errRegister := manager.Register(context.Background(), auth); errRegister != nil {
		t.Fatal(errRegister)
	}
	registry.GetGlobalRegistry().RegisterClient(auth.ID, auth.Provider, []*registry.ModelInfo{{ID: issue6332ReviewModel}})
	t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(auth.ID) })
	return handlers.NewBaseAPIHandlers(&sdkconfig.SDKConfig{}, manager), manager
}

func issue6332ReviewBody(t *testing.T) []byte {
	return []byte(`{"model":"` + issue6332ReviewModel + `","stream":true,"metadata":{"session_id":"` + t.Name() + `"},"input":[{"role":"user","content":"hello"}]}`)
}

type issue6332GatedBody struct {
	io.Reader
	release <-chan struct{}
	closed  chan struct{}
}

func (b *issue6332GatedBody) Read(p []byte) (int, error) {
	n, errRead := b.Reader.Read(p)
	if errRead == io.EOF {
		<-b.release
	}
	return n, errRead
}
func (b *issue6332GatedBody) Close() error { close(b.closed); return nil }

type issue6332LifecycleTransport struct {
	calls      atomic.Int32
	release    <-chan struct{}
	closed     chan struct{}
	requests   chan []byte
	firstFrame string
}

func (rt *issue6332LifecycleTransport) RoundTripperFor(*cliproxyauth.Auth) http.RoundTripper {
	return rt
}
func (rt *issue6332LifecycleTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	body, errRead := io.ReadAll(r.Body)
	if errRead != nil {
		return nil, errRead
	}
	rt.requests <- body
	var response io.ReadCloser = io.NopCloser(strings.NewReader(issue6332ToolFrame()))
	if rt.calls.Add(1) == 1 {
		response = &issue6332GatedBody{Reader: strings.NewReader(rt.firstFrame), release: rt.release, closed: rt.closed}
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: response, Request: r}, nil
}

func TestIssue6332Review7PartialEOFDoesNotCommitReplay(t *testing.T) {
	t.Cleanup(cache.ClearAntigravityReasoningReplayCache)
	cache.ClearAntigravityReasoningReplayCache()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, strings.Replace(issue6332ToolFrame(), `,"finishReason":"STOP"`, "", 1))
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		if hijacker, ok := w.(http.Hijacker); ok {
			if conn, _, errHijack := hijacker.Hijack(); errHijack == nil {
				_ = conn.Close()
			}
		}
	}))
	defer server.Close()
	base, _ := issue6332ReviewBase(t, server.URL)
	router := gin.New()
	router.POST("/v1/responses", NewOpenAIResponsesAPIHandler(base).Responses)
	writer := httptest.NewRecorder()
	router.ServeHTTP(writer, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(string(issue6332ReviewBody(t)))))
	if strings.Contains(writer.Body.String(), "response.completed") {
		t.Fatalf("truncated upstream stream must not emit synthetic completion: %s", writer.Body.String())
	}
	items, ok := cache.GetAntigravityReasoningReplayItems(issue6332ReviewModel, "responses:"+t.Name())
	if ok || len(items) != 0 {
		t.Fatal("truncated upstream stream without finishReason committed replay items")
	}
}

func TestIssue6332Review7CleanEOFNoFinishReasonCommitsReplay(t *testing.T) {
	t.Cleanup(cache.ClearAntigravityReasoningReplayCache)
	cache.ClearAntigravityReasoningReplayCache()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, strings.Replace(issue6332ToolFrame(), `,"finishReason":"STOP"`, "", 1))
	}))
	defer server.Close()
	base, _ := issue6332ReviewBase(t, server.URL)
	router := gin.New()
	router.POST("/v1/responses", NewOpenAIResponsesAPIHandler(base).Responses)
	writer := httptest.NewRecorder()
	router.ServeHTTP(writer, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(string(issue6332ReviewBody(t)))))
	if !strings.Contains(writer.Body.String(), "response.completed") {
		t.Fatalf("expected synthetic EOF completion: %s", writer.Body.String())
	}
	grantSum := sha256.Sum256([]byte("\x00token"))
	sigScope := "id:" + t.Name() + "\x00grant:" + hex.EncodeToString(grantSum[:8]) + "\x00project"
	scopeSum := sha256.Sum256([]byte(sigScope))
	replayKey := "auth:" + hex.EncodeToString(scopeSum[:]) + ":responses:" + t.Name()
	items, ok := cache.GetAntigravityReasoningReplayItems(issue6332ReviewModel, replayKey)
	if !ok || len(items) == 0 {
		t.Fatalf("clean-EOF tool stream without finishReason did not commit replay items (ok=%v)", ok)
	}
}
