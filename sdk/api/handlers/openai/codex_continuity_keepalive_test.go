package openai

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type sseContinuityScheduler struct {
	pickFn       func(context.Context, pluginapi.SchedulerPickRequest) (pluginapi.SchedulerPickResponse, bool, error)
	continuityFn func(context.Context, pluginapi.SchedulerContinuityRequest) (pluginapi.SchedulerContinuityResponse, bool, error)
}

func (s *sseContinuityScheduler) PickAuth(ctx context.Context, req pluginapi.SchedulerPickRequest) (pluginapi.SchedulerPickResponse, bool, error) {
	if s.pickFn != nil {
		return s.pickFn(ctx, req)
	}
	return pluginapi.SchedulerPickResponse{}, false, nil
}
func (s *sseContinuityScheduler) HasSchedulerContinuity() bool { return true }
func (s *sseContinuityScheduler) EvaluateSchedulerContinuity(ctx context.Context, req pluginapi.SchedulerContinuityRequest) (pluginapi.SchedulerContinuityResponse, bool, error) {
	return s.continuityFn(ctx, req)
}

type sseContinuityCodexExecutor struct {
	calls atomic.Int32
}

func (e *sseContinuityCodexExecutor) Identifier() string { return "codex" }
func (e *sseContinuityCodexExecutor) Execute(context.Context, *coreauth.Auth, coreexecutor.Request, coreexecutor.Options) (coreexecutor.Response, error) {
	return coreexecutor.Response{}, nil
}
func (e *sseContinuityCodexExecutor) ExecuteStream(context.Context, *coreauth.Auth, coreexecutor.Request, coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	e.calls.Add(1)
	ch := make(chan coreexecutor.StreamChunk, 1)
	ch <- coreexecutor.StreamChunk{Payload: []byte(`data: {"type":"response.completed","response":{"id":"resp-ok","output":[]}}

`)}
	close(ch)
	return &coreexecutor.StreamResult{Chunks: ch}, nil
}
func (e *sseContinuityCodexExecutor) Refresh(_ context.Context, a *coreauth.Auth) (*coreauth.Auth, error) {
	return a, nil
}
func (e *sseContinuityCodexExecutor) CountTokens(context.Context, *coreauth.Auth, coreexecutor.Request, coreexecutor.Options) (coreexecutor.Response, error) {
	return coreexecutor.Response{}, nil
}
func (e *sseContinuityCodexExecutor) HttpRequest(context.Context, *coreauth.Auth, *http.Request) (*http.Response, error) {
	return nil, nil
}

type continuityLifecycleHost struct {
	mu        sync.Mutex
	completed pluginapi.RequestCompletion
}

func (h *continuityLifecycleHost) InterceptRequestBeforeAuth(context.Context, pluginapi.RequestInterceptRequest) pluginapi.RequestInterceptResponse {
	return pluginapi.RequestInterceptResponse{}
}
func (h *continuityLifecycleHost) InterceptRequestAfterAuth(context.Context, pluginapi.RequestInterceptRequest) pluginapi.RequestInterceptResponse {
	return pluginapi.RequestInterceptResponse{}
}
func (h *continuityLifecycleHost) InterceptResponse(context.Context, pluginapi.ResponseInterceptRequest) pluginapi.ResponseInterceptResponse {
	return pluginapi.ResponseInterceptResponse{}
}
func (h *continuityLifecycleHost) InterceptStreamChunk(context.Context, pluginapi.StreamChunkInterceptRequest) pluginapi.StreamChunkInterceptResponse {
	return pluginapi.StreamChunkInterceptResponse{}
}
func (h *continuityLifecycleHost) CompleteRequest(_ context.Context, completion pluginapi.RequestCompletion) {
	h.mu.Lock()
	h.completed = completion
	h.mu.Unlock()
}

func (h *continuityLifecycleHost) lastCompletion() pluginapi.RequestCompletion {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.completed
}

type bootstrapChunkErrCodexExecutor struct {
	streamCalls atomic.Int32
}

func (e *bootstrapChunkErrCodexExecutor) Identifier() string { return "codex" }
func (e *bootstrapChunkErrCodexExecutor) Execute(context.Context, *coreauth.Auth, coreexecutor.Request, coreexecutor.Options) (coreexecutor.Response, error) {
	return coreexecutor.Response{}, nil
}
func (e *bootstrapChunkErrCodexExecutor) ExecuteStream(ctx context.Context, _ *coreauth.Auth, _ coreexecutor.Request, _ coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	coreexecutor.MarkUpstreamAttempt(ctx)
	e.streamCalls.Add(1)
	ch := make(chan coreexecutor.StreamChunk, 1)
	ch <- coreexecutor.StreamChunk{Err: bootstrapChunkQuotaErr{}}
	close(ch)
	return &coreexecutor.StreamResult{Chunks: ch}, nil
}
func (e *bootstrapChunkErrCodexExecutor) Refresh(_ context.Context, a *coreauth.Auth) (*coreauth.Auth, error) {
	return a, nil
}
func (e *bootstrapChunkErrCodexExecutor) CountTokens(context.Context, *coreauth.Auth, coreexecutor.Request, coreexecutor.Options) (coreexecutor.Response, error) {
	return coreexecutor.Response{}, nil
}
func (e *bootstrapChunkErrCodexExecutor) HttpRequest(context.Context, *coreauth.Auth, *http.Request) (*http.Response, error) {
	return nil, nil
}

type bootstrapChunkQuotaErr struct{}

func (bootstrapChunkQuotaErr) Error() string {
	return `{"error":{"code":"usage_limit_reached","message":"usage limit reached"}}`
}
func (bootstrapChunkQuotaErr) StatusCode() int          { return http.StatusTooManyRequests }
func (bootstrapChunkQuotaErr) IsCredentialScoped() bool { return true }

type wsPinnedFailoverContinuityExecutor struct {
	turn       atomic.Int32
	pinnedID   string
	altID      string
	altCalls   atomic.Int32
	totalCalls atomic.Int32
}

func (e *wsPinnedFailoverContinuityExecutor) Identifier() string { return "codex" }
func (e *wsPinnedFailoverContinuityExecutor) Execute(context.Context, *coreauth.Auth, coreexecutor.Request, coreexecutor.Options) (coreexecutor.Response, error) {
	return coreexecutor.Response{}, nil
}
func (e *wsPinnedFailoverContinuityExecutor) ExecuteStream(ctx context.Context, auth *coreauth.Auth, _ coreexecutor.Request, _ coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	coreexecutor.MarkUpstreamAttempt(ctx)
	e.totalCalls.Add(1)
	if auth != nil && auth.ID == e.altID {
		e.altCalls.Add(1)
		ch := make(chan coreexecutor.StreamChunk, 1)
		ch <- coreexecutor.StreamChunk{Payload: []byte(`{"type":"response.completed","response":{"id":"resp-alt","output":[]}}`)}
		close(ch)
		return &coreexecutor.StreamResult{Chunks: ch}, nil
	}
	if e.turn.Add(1) == 1 {
		ch := make(chan coreexecutor.StreamChunk, 1)
		ch <- coreexecutor.StreamChunk{Payload: []byte(`{"type":"response.completed","response":{"id":"resp-turn-1","output":[]}}`)}
		close(ch)
		return &coreexecutor.StreamResult{Chunks: ch}, nil
	}
	ch := make(chan coreexecutor.StreamChunk, 1)
	ch <- coreexecutor.StreamChunk{Err: bootstrapChunkQuotaErr{}}
	close(ch)
	return &coreexecutor.StreamResult{Chunks: ch}, nil
}
func (e *wsPinnedFailoverContinuityExecutor) Refresh(_ context.Context, a *coreauth.Auth) (*coreauth.Auth, error) {
	return a, nil
}
func (e *wsPinnedFailoverContinuityExecutor) CountTokens(context.Context, *coreauth.Auth, coreexecutor.Request, coreexecutor.Options) (coreexecutor.Response, error) {
	return coreexecutor.Response{}, nil
}
func (e *wsPinnedFailoverContinuityExecutor) HttpRequest(context.Context, *coreauth.Auth, *http.Request) (*http.Response, error) {
	return nil, nil
}

type interleavedBeforeAuthHost struct {
	continuityLifecycleHost
	onBeforeAuth func(context.Context)
}

func (h *interleavedBeforeAuthHost) InterceptRequestBeforeAuth(ctx context.Context, req pluginapi.RequestInterceptRequest) pluginapi.RequestInterceptResponse {
	if h.onBeforeAuth != nil {
		h.onBeforeAuth(ctx)
	}
	return pluginapi.RequestInterceptResponse{}
}

type gatedCodexExecutor struct {
	sseContinuityCodexExecutor
	pingGate <-chan struct{}
}

func (e *gatedCodexExecutor) ExecuteStream(_ context.Context, _ *coreauth.Auth, _ coreexecutor.Request, _ coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	ch := make(chan coreexecutor.StreamChunk, 2)
	ch <- coreexecutor.StreamChunk{Payload: []byte(`{"type":"response.created","response":{"id":"resp_outer"}}`)}
	go func() {
		defer close(ch)
		<-e.pingGate
		ch <- coreexecutor.StreamChunk{Payload: []byte(`{"type":"response.completed","response":{"id":"resp_outer"}}`)}
	}()
	return &coreexecutor.StreamResult{Chunks: ch}, nil
}

type gatedSSEResponsesExecutor struct {
	sseContinuityCodexExecutor
	keepAliveGate <-chan struct{}
}

func (e *gatedSSEResponsesExecutor) ExecuteStream(_ context.Context, _ *coreauth.Auth, _ coreexecutor.Request, _ coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	ch := make(chan coreexecutor.StreamChunk, 2)
	ch <- coreexecutor.StreamChunk{Payload: []byte(`data: {"type":"response.created","response":{"id":"resp_sse_outer"}}

`)}
	go func() {
		defer close(ch)
		<-e.keepAliveGate
		ch <- coreexecutor.StreamChunk{Payload: []byte(`data: {"type":"response.completed","response":{"id":"resp_sse_outer","output":[]}}

`)}
	}()
	return &coreexecutor.StreamResult{Chunks: ch}, nil
}

type deferredFirstFrameSSEExecutor struct {
	sseContinuityCodexExecutor
	firstFrameGate <-chan struct{}
}

func (e *deferredFirstFrameSSEExecutor) ExecuteStream(_ context.Context, _ *coreauth.Auth, _ coreexecutor.Request, _ coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	ch := make(chan coreexecutor.StreamChunk, 2)
	go func() {
		defer close(ch)
		<-e.firstFrameGate
		ch <- coreexecutor.StreamChunk{Payload: []byte(`data: {"type":"response.created","response":{"id":"resp_sse_deferred"}}

`)}
		ch <- coreexecutor.StreamChunk{Payload: []byte(`data: {"type":"response.completed","response":{"id":"resp_sse_deferred","output":[]}}

`)}
	}()
	return &coreexecutor.StreamResult{Chunks: ch}, nil
}

type ordinary429CodexExecutor struct {
	sseContinuityCodexExecutor
	calls atomic.Int32
}

func (e *ordinary429CodexExecutor) ExecuteStream(_ context.Context, _ *coreauth.Auth, _ coreexecutor.Request, _ coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	e.calls.Add(1)
	ch := make(chan coreexecutor.StreamChunk, 1)
	ch <- coreexecutor.StreamChunk{Err: &coreauth.Error{
		Code:       "rate_limit_exceeded",
		HTTPStatus: http.StatusTooManyRequests,
		Message:    `{"error":{"code":"rate_limit_exceeded","message":"slow down"}}`,
	}}
	close(ch)
	return &coreexecutor.StreamResult{Chunks: ch}, nil
}

type partialFrameThenOrdinary429CodexExecutor struct {
	sseContinuityCodexExecutor
	calls atomic.Int32
}

func (e *partialFrameThenOrdinary429CodexExecutor) ExecuteStream(_ context.Context, _ *coreauth.Auth, _ coreexecutor.Request, _ coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	e.calls.Add(1)
	ch := make(chan coreexecutor.StreamChunk, 2)
	// First chunk is an incomplete SSE frame (does not trigger first-frame commit),
	// followed by an ordinary non-quota 429 stream error.
	ch <- coreexecutor.StreamChunk{Payload: []byte(`data: {"type":"response.`)}
	ch <- coreexecutor.StreamChunk{Err: &coreauth.Error{
		Code:       "rate_limit_exceeded",
		HTTPStatus: http.StatusTooManyRequests,
		Message:    `{"error":{"code":"rate_limit_exceeded","message":"slow down"}}`,
	}}
	close(ch)
	return &coreexecutor.StreamResult{Chunks: ch}, nil
}

type partialFrameThenQuota429CodexExecutor struct {
	sseContinuityCodexExecutor
	calls atomic.Int32
}

func (e *partialFrameThenQuota429CodexExecutor) ExecuteStream(_ context.Context, _ *coreauth.Auth, _ coreexecutor.Request, _ coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	e.calls.Add(1)
	ch := make(chan coreexecutor.StreamChunk, 2)
	ch <- coreexecutor.StreamChunk{Payload: []byte("data: {\"type\":\"response.")}
	ch <- coreexecutor.StreamChunk{Err: &coreauth.Error{
		Code:       "usage_limit_reached",
		HTTPStatus: http.StatusTooManyRequests,
		Message:    "{\"error\":{\"type\":\"usage_limit_reached\",\"code\":\"usage_limit_reached\",\"message\":\"quota exhausted\"}}",
	}}
	close(ch)
	return &coreexecutor.StreamResult{Chunks: ch}, nil
}

func TestResponsesWebsocketKeepAliveSuppressesQueuedTickAfterWaitEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	intervals := make(chan time.Duration, 2)
	tickCh := make(chan time.Time, 1)
	tickerCreated := make(chan struct{})
	tickerStopped := make(chan struct{})
	var tickerOnce sync.Once
	var stopOnce sync.Once
	var pingCount atomic.Int32
	var active atomic.Bool
	active.Store(true)

	done := make(chan error, 1)
	go func() {
		done <- runResponsesWebsocketKeepAliveWithTicker(
			ctx,
			intervals,
			active.Load,
			func() error {
				pingCount.Add(1)
				return nil
			},
			func(time.Duration) (<-chan time.Time, func()) {
				tickerOnce.Do(func() { close(tickerCreated) })
				return tickCh, func() {
					stopOnce.Do(func() { close(tickerStopped) })
				}
			},
		)
	}()

	intervals <- 15 * time.Millisecond
	<-tickerCreated

	// Transition wait to inactive, then queue a tick and stop interval together.
	// Whichever case select chooses first (<-ticks or <-intervals), stopCurrent()
	// stops the ticker and shouldPing suppresses any queued tick.
	active.Store(false)
	tickCh <- time.Now()
	intervals <- 0
	<-tickerStopped
	cancel()
	if errRun := <-done; errRun != nil {
		t.Fatalf("runResponsesWebsocketKeepAliveWithTicker error = %v", errRun)
	}
	if pingCount.Load() != 0 {
		t.Fatalf("pingCount = %d, want 0 after wait ended", pingCount.Load())
	}
}

type wsPinnedFailoverQuotaExecutor struct {
	sseContinuityCodexExecutor
	calls   atomic.Int32
	authIDs []string
	mu      sync.Mutex
}

func (e *wsPinnedFailoverQuotaExecutor) ExecuteStream(_ context.Context, auth *coreauth.Auth, _ coreexecutor.Request, _ coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	callNum := e.calls.Add(1)
	e.mu.Lock()
	if auth != nil {
		e.authIDs = append(e.authIDs, auth.ID)
	}
	e.mu.Unlock()
	ch := make(chan coreexecutor.StreamChunk, 2)
	if callNum == 1 {
		// Turn 1 succeeds and establishes pinned auth on the websocket session.
		ch <- coreexecutor.StreamChunk{Payload: []byte("data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_ws_turn1\"}}\n\n")}
		ch <- coreexecutor.StreamChunk{Payload: []byte("data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_ws_turn1\",\"output\":[]}}\n\n")}
		close(ch)
		return &coreexecutor.StreamResult{Chunks: ch}, nil
	}
	// Turn 2 emits a partial SSE frame (not committed downstream) followed by quota 429.
	if callNum == 2 {
		ch <- coreexecutor.StreamChunk{Payload: []byte("data: {\"type\":\"response.")}
		ch <- coreexecutor.StreamChunk{Err: &coreauth.Error{
			Code:       "usage_limit_reached",
			HTTPStatus: http.StatusTooManyRequests,
			Message:    "{\"error\":{\"type\":\"usage_limit_reached\",\"code\":\"usage_limit_reached\",\"message\":\"quota exhausted\"}}",
		}}
		close(ch)
		return &coreexecutor.StreamResult{Chunks: ch}, nil
	}
	// Call 3 (failoverInPlace replay after ready) succeeds on the alternative auth.
	ch <- coreexecutor.StreamChunk{Payload: []byte("data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_ws_turn2_failover\"}}\n\n")}
	ch <- coreexecutor.StreamChunk{Payload: []byte("data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_ws_turn2_failover\",\"output\":[]}}\n\n")}
	close(ch)
	return &coreexecutor.StreamResult{Chunks: ch}, nil
}
