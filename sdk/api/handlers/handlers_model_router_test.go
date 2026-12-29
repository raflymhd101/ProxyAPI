package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

type handlerModelRouterTestHost struct {
	hasRouters bool
	route      func(context.Context, pluginapi.ModelRouteRequest, string) (pluginapi.ModelRouteResponse, bool)
	routeSkip  string
	lastReq    *pluginapi.ModelRouteRequest
}

func (h *handlerModelRouterTestHost) RouteModel(ctx context.Context, req pluginapi.ModelRouteRequest) (pluginapi.ModelRouteResponse, bool) {
	return h.RouteModelExcept(ctx, req, "")
}

func (h *handlerModelRouterTestHost) RouteModelExcept(ctx context.Context, req pluginapi.ModelRouteRequest, skipPluginID string) (pluginapi.ModelRouteResponse, bool) {
	h.routeSkip = skipPluginID
	reqCopy := req
	h.lastReq = &reqCopy
	if h != nil && h.route != nil {
		return h.route(ctx, req, skipPluginID)
	}
	return pluginapi.ModelRouteResponse{}, false
}

func (h *handlerModelRouterTestHost) HasModelRouters() bool { return h != nil && h.hasRouters }

func (h *handlerModelRouterTestHost) HasModelRoutersExcept(skipPluginID string) bool {
	return h != nil && h.hasRouters
}

func (h *handlerModelRouterTestHost) HasRequestInterceptors() bool { return false }

func (h *handlerModelRouterTestHost) HasStreamInterceptors() bool { return false }

func (h *handlerModelRouterTestHost) InterceptRequestBeforeAuth(ctx context.Context, req pluginapi.RequestInterceptRequest) pluginapi.RequestInterceptResponse {
	return pluginapi.RequestInterceptResponse{Headers: cloneHeader(req.Headers), Body: cloneBytes(req.Body)}
}

func (h *handlerModelRouterTestHost) InterceptRequestAfterAuth(ctx context.Context, req pluginapi.RequestInterceptRequest) pluginapi.RequestInterceptResponse {
	return pluginapi.RequestInterceptResponse{Headers: cloneHeader(req.Headers), Body: cloneBytes(req.Body)}
}

func (h *handlerModelRouterTestHost) InterceptResponse(ctx context.Context, req pluginapi.ResponseInterceptRequest) pluginapi.ResponseInterceptResponse {
	return pluginapi.ResponseInterceptResponse{Headers: cloneHeader(req.ResponseHeaders), Body: cloneBytes(req.Body)}
}

func (h *handlerModelRouterTestHost) InterceptStreamChunk(ctx context.Context, req pluginapi.StreamChunkInterceptRequest) pluginapi.StreamChunkInterceptResponse {
	return pluginapi.StreamChunkInterceptResponse{Headers: cloneHeader(req.ResponseHeaders), Body: cloneBytes(req.Body)}
}

type handlerRouterOnlyTestHost struct {
	route      func(context.Context, pluginapi.ModelRouteRequest) (pluginapi.ModelRouteResponse, bool)
	hasRouters bool
	called     bool
}

func (h *handlerRouterOnlyTestHost) RouteModel(ctx context.Context, req pluginapi.ModelRouteRequest) (pluginapi.ModelRouteResponse, bool) {
	if h != nil {
		h.called = true
	}
	if h != nil && h.route != nil {
		return h.route(ctx, req)
	}
	return pluginapi.ModelRouteResponse{}, false
}

func (h *handlerRouterOnlyTestHost) HasModelRouters() bool {
	return h != nil && h.hasRouters
}

type handlerDirectExecutorRouteHost struct {
	handlerRouterOnlyTestHost
	lastPluginID string
	lastRequest  coreexecutor.Request
	lastOptions  coreexecutor.Options
	stream       func(context.Context, string, coreexecutor.Request, coreexecutor.Options) (*coreexecutor.StreamResult, error)
}

type handlerSkipAwareDirectExecutorRouteHost struct {
	handlerDirectExecutorRouteHost
	routeSkip string
}

func (h *handlerSkipAwareDirectExecutorRouteHost) RouteModelExcept(ctx context.Context, req pluginapi.ModelRouteRequest, skipPluginID string) (pluginapi.ModelRouteResponse, bool) {
	h.routeSkip = skipPluginID
	return pluginapi.ModelRouteResponse{}, false
}

func (h *handlerSkipAwareDirectExecutorRouteHost) HasModelRoutersExcept(string) bool {
	return h != nil && h.hasRouters
}

func (h *handlerDirectExecutorRouteHost) ExecutePluginExecutor(ctx context.Context, pluginID string, req coreexecutor.Request, opts coreexecutor.Options) (coreexecutor.Response, error) {
	h.lastPluginID = pluginID
	h.lastRequest = req
	h.lastOptions = opts
	return coreexecutor.Response{Payload: []byte("direct-ok")}, nil
}

func (h *handlerDirectExecutorRouteHost) ExecutePluginExecutorStream(ctx context.Context, pluginID string, req coreexecutor.Request, opts coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	h.lastPluginID = pluginID
	h.lastRequest = req
	h.lastOptions = opts
	if h.stream != nil {
		return h.stream(ctx, pluginID, req, opts)
	}
	chunks := make(chan coreexecutor.StreamChunk, 1)
	chunks <- coreexecutor.StreamChunk{Payload: []byte("direct-stream")}
	close(chunks)
	return &coreexecutor.StreamResult{Chunks: chunks}, nil
}

func (h *handlerDirectExecutorRouteHost) CountPluginExecutor(ctx context.Context, pluginID string, req coreexecutor.Request, opts coreexecutor.Options) (coreexecutor.Response, error) {
	h.lastPluginID = pluginID
	h.lastRequest = req
	h.lastOptions = opts
	return coreexecutor.Response{Payload: []byte("7")}, nil
}

type handlerDirectExecutorInterceptorHost struct {
	handlerDirectExecutorRouteHost
	afterAuthCalled bool
	afterAuthReq    pluginapi.RequestInterceptRequest
	responseCalled  bool
	responseReq     pluginapi.ResponseInterceptRequest
}

func (h *handlerDirectExecutorInterceptorHost) HasRequestInterceptors() bool { return true }

func (h *handlerDirectExecutorInterceptorHost) HasStreamInterceptors() bool { return false }

func (h *handlerDirectExecutorInterceptorHost) InterceptRequestBeforeAuth(ctx context.Context, req pluginapi.RequestInterceptRequest) pluginapi.RequestInterceptResponse {
	return pluginapi.RequestInterceptResponse{Headers: cloneHeader(req.Headers), Body: cloneBytes(req.Body)}
}

func (h *handlerDirectExecutorInterceptorHost) InterceptRequestAfterAuth(ctx context.Context, req pluginapi.RequestInterceptRequest) pluginapi.RequestInterceptResponse {
	h.afterAuthCalled = true
	h.afterAuthReq = req
	headers := cloneHeader(req.Headers)
	if headers == nil {
		headers = make(http.Header)
	}
	headers.Set("X-After-Auth", "yes")
	return pluginapi.RequestInterceptResponse{Headers: headers, Body: []byte(`{"after":true}`)}
}

func (h *handlerDirectExecutorInterceptorHost) InterceptResponse(ctx context.Context, req pluginapi.ResponseInterceptRequest) pluginapi.ResponseInterceptResponse {
	h.responseCalled = true
	h.responseReq = req
	return pluginapi.ResponseInterceptResponse{Headers: cloneHeader(req.ResponseHeaders), Body: cloneBytes(req.Body)}
}

func (h *handlerDirectExecutorInterceptorHost) InterceptStreamChunk(ctx context.Context, req pluginapi.StreamChunkInterceptRequest) pluginapi.StreamChunkInterceptResponse {
	return pluginapi.StreamChunkInterceptResponse{Headers: cloneHeader(req.ResponseHeaders), Body: cloneBytes(req.Body)}
}

func (h *handlerDirectExecutorInterceptorHost) PluginExecutorRequestToFormat(pluginID string, req coreexecutor.Request, opts coreexecutor.Options) sdktranslator.Format {
	return sdktranslator.FormatCodex
}

// routeModelOnlyHost implements PluginModelRouterHost without HasModelRouters (conservative default).
type routeModelOnlyHost struct {
	called bool
}

func (h *routeModelOnlyHost) RouteModel(context.Context, pluginapi.ModelRouteRequest) (pluginapi.ModelRouteResponse, bool) {
	if h != nil {
		h.called = true
	}
	return pluginapi.ModelRouteResponse{}, false
}

type handlerStuckPluginStreamHost struct {
	handlerDirectExecutorRouteHost
}

func (h *handlerStuckPluginStreamHost) ExecutePluginExecutorStream(ctx context.Context, pluginID string, req coreexecutor.Request, opts coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	chunks := make(chan coreexecutor.StreamChunk)
	return &coreexecutor.StreamResult{Chunks: chunks}, nil
}

func TestQueryFromContextNilURLDoesNotPanic(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = &http.Request{Header: make(http.Header)}
	ctx := context.WithValue(context.Background(), "gin", c)
	if got := queryFromContext(ctx); got != nil {
		t.Fatalf("queryFromContext() = %#v, want nil when URL is nil", got)
	}
}
