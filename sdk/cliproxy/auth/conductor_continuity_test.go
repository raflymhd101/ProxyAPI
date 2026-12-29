package auth

import (
	"context"
	"net/http"
	"sync"
	"time"

	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type testContinuityScheduler struct {
	pickFunc       func(context.Context, pluginapi.SchedulerPickRequest) (pluginapi.SchedulerPickResponse, bool, error)
	continuityFunc func(context.Context, pluginapi.SchedulerContinuityRequest) (pluginapi.SchedulerContinuityResponse, bool, error)
	hasContinuity  bool
}

func (s *testContinuityScheduler) PickAuth(ctx context.Context, req pluginapi.SchedulerPickRequest) (pluginapi.SchedulerPickResponse, bool, error) {
	if s.pickFunc != nil {
		return s.pickFunc(ctx, req)
	}
	return pluginapi.SchedulerPickResponse{}, false, nil
}

func (s *testContinuityScheduler) HasSchedulerContinuity() bool {
	return s.hasContinuity
}

func (s *testContinuityScheduler) EvaluateSchedulerContinuity(ctx context.Context, req pluginapi.SchedulerContinuityRequest) (pluginapi.SchedulerContinuityResponse, bool, error) {
	if !s.hasContinuity || s.continuityFunc == nil {
		return pluginapi.SchedulerContinuityResponse{}, false, nil
	}
	return s.continuityFunc(ctx, req)
}

type fakeContinuityClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeContinuityClock(start time.Time) *fakeContinuityClock {
	return &fakeContinuityClock{now: start}
}

func (c *fakeContinuityClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeContinuityClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func (c *fakeContinuityClock) Wait(ctx context.Context, d time.Duration) error {
	if errCtx := ctx.Err(); errCtx != nil {
		return errCtx
	}
	c.Advance(d)
	return nil
}

type continuityTestExecutor struct {
	provider string
	execFn   func(context.Context, *Auth, cliproxyexecutor.Request, cliproxyexecutor.Options) (cliproxyexecutor.Response, error)
	streamFn func(context.Context, *Auth, cliproxyexecutor.Request, cliproxyexecutor.Options) (*cliproxyexecutor.StreamResult, error)
}

func (e *continuityTestExecutor) Identifier() string { return e.provider }
func (e *continuityTestExecutor) Execute(ctx context.Context, a *Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) (cliproxyexecutor.Response, error) {
	cliproxyexecutor.MarkUpstreamAttempt(ctx)
	if e.execFn != nil {
		return e.execFn(ctx, a, req, opts)
	}
	return cliproxyexecutor.Response{Payload: []byte(`{"ok":true}`)}, nil
}
func (e *continuityTestExecutor) ExecuteStream(ctx context.Context, a *Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options) (*cliproxyexecutor.StreamResult, error) {
	cliproxyexecutor.MarkUpstreamAttempt(ctx)
	if e.streamFn != nil {
		return e.streamFn(ctx, a, req, opts)
	}
	ch := make(chan cliproxyexecutor.StreamChunk, 1)
	ch <- cliproxyexecutor.StreamChunk{Payload: []byte(`{"type":"response.completed"}`)}
	close(ch)
	return &cliproxyexecutor.StreamResult{Chunks: ch}, nil
}
func (e *continuityTestExecutor) Refresh(_ context.Context, a *Auth) (*Auth, error) { return a, nil }
func (e *continuityTestExecutor) CountTokens(context.Context, *Auth, cliproxyexecutor.Request, cliproxyexecutor.Options) (cliproxyexecutor.Response, error) {
	return cliproxyexecutor.Response{}, nil
}
func (e *continuityTestExecutor) HttpRequest(context.Context, *Auth, *http.Request) (*http.Response, error) {
	return nil, nil
}

type codexQuotaRejectionErr struct {
	status           int
	msg              string
	credentialScoped bool
	transient        bool
}

func (e codexQuotaRejectionErr) Error() string              { return e.msg }
func (e codexQuotaRejectionErr) StatusCode() int            { return e.status }
func (e codexQuotaRejectionErr) IsCredentialScoped() bool   { return e.credentialScoped }
func (e codexQuotaRejectionErr) IsTransientRateLimit() bool { return e.transient }

type testTokenStorage struct{ token string }

func (s *testTokenStorage) SaveTokenToFile(string) error { return nil }

type codexResponseBodyQuotaErr struct {
	status int
	body   []byte
}

func (e codexResponseBodyQuotaErr) Error() string        { return "upstream 429" }
func (e codexResponseBodyQuotaErr) StatusCode() int      { return e.status }
func (e codexResponseBodyQuotaErr) ResponseBody() []byte { return e.body }

type codexCredScoped503Err struct{}

func (codexCredScoped503Err) Error() string            { return "upstream 503" }
func (codexCredScoped503Err) StatusCode() int          { return http.StatusServiceUnavailable }
func (codexCredScoped503Err) IsCredentialScoped() bool { return true }
