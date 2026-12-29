package openai

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/interfaces"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/api/handlers"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
	sdkconfig "github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

func closeTestCloser(t *testing.T, label string, closer io.Closer) {
	t.Helper()
	if errClose := closer.Close(); errClose != nil && !errors.Is(errClose, net.ErrClosed) {
		t.Errorf("close %s: %v", label, errClose)
	}
}

type noopResponsesPluginDeliveryUsage struct{}

func (noopResponsesPluginDeliveryUsage) HandleUsage(context.Context, usage.Record) {}

type captureResponsesPluginDeliveryUsage struct {
	provider string
	records  chan usage.Record
}

func (c *captureResponsesPluginDeliveryUsage) HandleUsage(_ context.Context, record usage.Record) {
	if c.provider != "" && record.Provider != c.provider {
		return
	}
	select {
	case c.records <- record:
	default:
	}
}

func (c *captureResponsesPluginDeliveryUsage) waitRecord(t *testing.T) usage.Record {
	t.Helper()
	select {
	case rec := <-c.records:
		return rec
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for usage record")
		return usage.Record{}
	}
}

type pluginDeliveryRouterExecutorHost struct {
	pluginID   string
	streamFunc func(ctx context.Context, pluginID string, req coreexecutor.Request, opts coreexecutor.Options) (*coreexecutor.StreamResult, error)
}

func (*pluginDeliveryRouterExecutorHost) HasModelRouters() bool { return true }

func (h *pluginDeliveryRouterExecutorHost) RouteModel(_ context.Context, _ pluginapi.ModelRouteRequest) (pluginapi.ModelRouteResponse, bool) {
	return pluginapi.ModelRouteResponse{
		Handled:    true,
		TargetKind: pluginapi.ModelRouteTargetExecutor,
		Target:     h.pluginID,
	}, true
}

func (*pluginDeliveryRouterExecutorHost) ExecutePluginExecutor(context.Context, string, coreexecutor.Request, coreexecutor.Options) (coreexecutor.Response, error) {
	return coreexecutor.Response{}, errors.New("not implemented")
}

func (h *pluginDeliveryRouterExecutorHost) ExecutePluginExecutorStream(ctx context.Context, pluginID string, req coreexecutor.Request, opts coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	return h.streamFunc(ctx, pluginID, req, opts)
}

func (*pluginDeliveryRouterExecutorHost) CountPluginExecutor(context.Context, string, coreexecutor.Request, coreexecutor.Options) (coreexecutor.Response, error) {
	return coreexecutor.Response{}, errors.New("not implemented")
}

func TestForwardResponsesWebsocketPostCompletedDisconnectCancelsWithNil(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name          string
		sendCompleted bool
		wantCancelNil bool
	}{
		{name: "after_completed", sendCompleted: true, wantCancelNil: true},
		{name: "before_completed", sendCompleted: false, wantCancelNil: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
			serverConnCh := make(chan *websocket.Conn, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				serverConnCh <- conn
			}))
			defer srv.Close()

			clientConn, _, errDial := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
			if errDial != nil {
				t.Fatalf("dial failed: %v", errDial)
			}
			defer closeTestCloser(t, "client websocket conn", clientConn)
			serverConn := <-serverConnCh
			defer closeTestCloser(t, "server websocket conn", serverConn)

			ctx, cancelCtx := context.WithCancelCause(context.Background())
			defer cancelCtx(nil)
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil).WithContext(ctx)

			dataCh := make(chan []byte, 2)
			dataCh <- []byte("data: {\"type\":\"response.created\",\"sequence_number\":1,\"response\":{\"id\":\"resp_1\"}}\n\n")
			if tc.sendCompleted {
				dataCh <- []byte("data: {\"type\":\"response.completed\",\"sequence_number\":2,\"response\":{\"id\":\"resp_1\",\"status\":\"completed\",\"output\":[]}}\n\n")
			}

			var (
				cancelMu     sync.Mutex
				cancelCalled bool
				cancelArg    any
			)
			cancelFn := func(params ...interface{}) {
				cancelMu.Lock()
				defer cancelMu.Unlock()
				if cancelCalled {
					return
				}
				cancelCalled = true
				if len(params) > 0 {
					cancelArg = params[0]
				}
			}

			done := make(chan error, 1)
			go func() {
				_, _, _, _, errFwd := (*OpenAIResponsesAPIHandler)(nil).forwardResponsesWebsocket(
					c,
					newResponsesWebsocketWriter(serverConn),
					cancelFn,
					dataCh,
					nil,
					nil,
					"sess-post-completed",
					responsesWebsocketForwardOptions{},
				)
				done <- errFwd
			}()

			wantReads := 1
			if tc.sendCompleted {
				wantReads = 2
			}
			if errDeadline := clientConn.SetReadDeadline(time.Now().Add(3 * time.Second)); errDeadline != nil {
				t.Fatalf("set client read deadline failed: %v", errDeadline)
			}
			for range wantReads {
				if _, _, errRead := clientConn.ReadMessage(); errRead != nil {
					t.Fatalf("client read failed: %v", errRead)
				}
			}

			closeErr := &websocket.CloseError{Code: websocket.CloseNormalClosure, Text: "done"}
			cancelCtx(closeErr)

			select {
			case errFwd := <-done:
				if !errors.Is(errFwd, closeErr) {
					t.Fatalf("errFwd = %v, want %v", errFwd, closeErr)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("forwardResponsesWebsocket did not exit on context cancel")
			}

			cancelMu.Lock()
			gotArg := cancelArg
			cancelMu.Unlock()
			if tc.wantCancelNil && gotArg != nil {
				t.Fatalf("cancel arg = %v, want nil after response.completed", gotArg)
			}
			if !tc.wantCancelNil && !errors.Is(gotArg.(error), closeErr) {
				t.Fatalf("cancel arg = %v, want %v before response.completed", gotArg, closeErr)
			}
		})
	}
}

type authResultCaptureHook struct {
	coreauth.NoopHook
	results chan coreauth.Result
}

func (h *authResultCaptureHook) OnResult(_ context.Context, result coreauth.Result) {
	select {
	case h.results <- result:
	default:
	}
}

type authDeliverySupportStreamExecutor struct {
	provider   string
	streamDone chan struct{}
}

func (e *authDeliverySupportStreamExecutor) Identifier() string { return e.provider }

func (*authDeliverySupportStreamExecutor) Execute(context.Context, *coreauth.Auth, coreexecutor.Request, coreexecutor.Options) (coreexecutor.Response, error) {
	return coreexecutor.Response{}, errors.New("not implemented")
}

func (e *authDeliverySupportStreamExecutor) ExecuteStream(ctx context.Context, _ *coreauth.Auth, _ coreexecutor.Request, _ coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	chunks := make(chan coreexecutor.StreamChunk, 4)
	stopSupport := usage.SupportStreamDelivery(ctx)
	go func() {
		defer close(e.streamDone)
		defer func() {
			defer stopSupport()
			close(chunks)
			_, _ = usage.WaitStreamDelivery(ctx)
		}()
		chunks <- coreexecutor.StreamChunk{
			Payload: []byte("event: response.created\ndata: {\"type\":\"response.created\",\"sequence_number\":1,\"response\":{\"id\":\"resp_auth_ws_1\",\"status\":\"in_progress\",\"model\":\"auth-ws-delivery-model\"}}\n\n"),
		}
		chunks <- coreexecutor.StreamChunk{
			Payload: []byte("event: response.completed\ndata: {\"type\":\"response.completed\",\"sequence_number\":2,\"response\":{\"id\":\"resp_auth_ws_1\",\"status\":\"completed\",\"model\":\"auth-ws-delivery-model\",\"output\":[],\"usage\":{\"input_tokens\":80,\"output_tokens\":20,\"total_tokens\":100}}}\n\n"),
		}
		// Keep upstream open after response.completed until early delivery cancel fires.
		<-ctx.Done()
	}()
	return &coreexecutor.StreamResult{Chunks: chunks}, nil
}

func (*authDeliverySupportStreamExecutor) Refresh(_ context.Context, auth *coreauth.Auth) (*coreauth.Auth, error) {
	return auth, nil
}

func (*authDeliverySupportStreamExecutor) CountTokens(context.Context, *coreauth.Auth, coreexecutor.Request, coreexecutor.Options) (coreexecutor.Response, error) {
	return coreexecutor.Response{}, errors.New("not implemented")
}

func (*authDeliverySupportStreamExecutor) HttpRequest(context.Context, *coreauth.Auth, *http.Request) (*http.Response, error) {
	return nil, errors.New("not implemented")
}

func TestResponsesWebsocketAuthManagerEarlyCompletionRecordsCredentialSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const (
		provider = "auth-ws-delivery-provider"
		model    = "auth-ws-delivery-model"
		authID   = "auth-ws-delivery-1"
	)

	hook := &authResultCaptureHook{results: make(chan coreauth.Result, 4)}
	exec := &authDeliverySupportStreamExecutor{
		provider:   provider,
		streamDone: make(chan struct{}),
	}
	manager := coreauth.NewManager(nil, nil, hook)
	manager.RegisterExecutor(exec)
	if _, errReg := manager.Register(context.Background(), &coreauth.Auth{
		ID:       authID,
		Provider: provider,
		Status:   coreauth.StatusActive,
	}); errReg != nil {
		t.Fatalf("Register() error = %v", errReg)
	}
	registry.GetGlobalRegistry().RegisterClient(authID, provider, []*registry.ModelInfo{{ID: model}})
	t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(authID) })

	base := handlers.NewBaseAPIHandlers(&sdkconfig.SDKConfig{}, manager)
	h := NewOpenAIResponsesAPIHandler(base)

	router := gin.New()
	router.GET("/v1/responses", h.ResponsesWebsocket)
	server := httptest.NewServer(router)
	defer server.Close()

	conn, _, errDial := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/v1/responses", nil)
	if errDial != nil {
		t.Fatalf("dial websocket failed: %v", errDial)
	}
	defer closeTestCloser(t, "websocket conn", conn)
	if errDeadline := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); errDeadline != nil {
		t.Fatalf("set read deadline failed: %v", errDeadline)
	}

	if errWrite := conn.WriteMessage(websocket.TextMessage, []byte("{\"type\":\"response.create\",\"model\":\""+model+"\",\"input\":[{\"role\":\"user\",\"content\":\"hi\"}]}")); errWrite != nil {
		t.Fatalf("write response.create failed: %v", errWrite)
	}
	for {
		_, data, errRead := conn.ReadMessage()
		if errRead != nil {
			t.Fatalf("read websocket event failed: %v", errRead)
		}
		if ojson.GetBytesNoCopy(data, "type").String() == "response.completed" {
			break
		}
	}
	if errCtrl := conn.WriteControl(
		websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.CloseNormalClosure, "done"),
		time.Now().Add(time.Second),
	); errCtrl != nil {
		t.Fatalf("write close control failed: %v", errCtrl)
	}
	closeTestCloser(t, "websocket conn", conn)

	select {
	case <-exec.streamDone:
	case <-time.After(3 * time.Second):
		t.Fatal("executor stream did not finish after early completion")
	}

	select {
	case res := <-hook.results:
		if !res.Success || !res.CompletedResponse || res.AuthID != authID {
			t.Fatalf("recorded auth result = %+v, want Success=true CompletedResponse=true AuthID=%q", res, authID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for AuthManager recordExecutionResult on early WS completion")
	}
}

func TestForwardResponsesWebsocketClosedDataWithCanceledContextPreservesClientCancel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	closeErr := &websocket.CloseError{Code: websocket.CloseNormalClosure, Text: "done"}
	for range 100 {
		ctx, cancelCtx := context.WithCancelCause(context.Background())
		cancelCtx(closeErr)

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil).WithContext(ctx)

		// Both data (closed) and ctx.Done() are simultaneously ready on entry.
		dataCh := make(chan []byte)
		close(dataCh)
		errCh := make(chan *interfaces.ErrorMessage)
		close(errCh)

		var gotCancelArg any
		cancelFn := func(params ...interface{}) {
			if len(params) > 0 {
				gotCancelArg = params[0]
			}
		}

		_, _, _, errMsg, errFwd := (*OpenAIResponsesAPIHandler)(nil).forwardResponsesWebsocket(
			c,
			nil,
			cancelFn,
			dataCh,
			errCh,
			nil,
			"sess-closed-data-race",
			responsesWebsocketForwardOptions{
				clientDisconnected: func() bool { return true },
			},
		)
		if errMsg != nil {
			t.Fatalf("errMsg = %+v, want nil (must not turn client disconnect into 408 stream-closed error)", errMsg)
		}
		if !errors.Is(errFwd, closeErr) {
			t.Fatalf("errFwd = %v, want %v", errFwd, closeErr)
		}
		cancelErr, _ := gotCancelArg.(error)
		if !errors.Is(cancelErr, context.Canceled) {
			t.Fatalf("cancel arg = %v, want context.Canceled", gotCancelArg)
		}
	}
}

func TestReadResponsesWebsocketInputServerCloseDoesNotMarkClientDisconnected(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	serverConnCh := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		serverConnCh <- conn
	}))
	defer srv.Close()

	clientConn, _, errDial := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if errDial != nil {
		t.Fatalf("dial failed: %v", errDial)
	}
	defer closeTestCloser(t, "client websocket conn", clientConn)
	serverConn := <-serverConnCh
	defer closeTestCloser(t, "server websocket conn", serverConn)

	socketCtx, cancelSocket := context.WithCancelCause(context.Background())
	defer cancelSocket(nil)
	writer := newResponsesWebsocketWriter(serverConn)
	var epoch atomic.Uint64
	var clientDisconnected atomic.Bool

	_, inputDone := readResponsesWebsocketInput(
		socketCtx,
		cancelSocket,
		serverConn,
		func([]byte) error { return nil },
		newResponsesLocalInterrupt(),
		writer,
		nil,
		&epoch,
		&clientDisconnected,
	)

	// Simulate keepalive ping failure: server cancels socketCtx and closes conn locally.
	errPing := errors.New("ping write failed")
	cancelSocket(errPing)
	_, errClose := writer.closeWithoutError()
	if errClose != nil && !errors.Is(errClose, net.ErrClosed) {
		t.Fatalf("closeWithoutError: %v", errClose)
	}

	select {
	case <-inputDone:
	case <-time.After(3 * time.Second):
		t.Fatal("readResponsesWebsocketInput did not exit after server close")
	}

	if clientDisconnected.Load() {
		t.Fatal("clientDisconnected = true after server-initiated close, want false")
	}
	if !errors.Is(context.Cause(socketCtx), errPing) {
		t.Fatalf("socketCtx cause = %v, want %v", context.Cause(socketCtx), errPing)
	}
}

type authFragmentedTerminalStreamExecutor struct {
	provider   string
	streamDone chan struct{}
}

func (e *authFragmentedTerminalStreamExecutor) Identifier() string { return e.provider }

func (*authFragmentedTerminalStreamExecutor) Execute(context.Context, *coreauth.Auth, coreexecutor.Request, coreexecutor.Options) (coreexecutor.Response, error) {
	return coreexecutor.Response{}, errors.New("not implemented")
}

func (e *authFragmentedTerminalStreamExecutor) ExecuteStream(ctx context.Context, _ *coreauth.Auth, _ coreexecutor.Request, _ coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	chunks := make(chan coreexecutor.StreamChunk, 4)
	stopSupport := usage.SupportStreamDelivery(ctx)
	go func() {
		defer close(e.streamDone)
		defer func() {
			defer stopSupport()
			close(chunks)
			_, _ = usage.WaitStreamDelivery(ctx)
		}()
		chunks <- coreexecutor.StreamChunk{
			Payload: []byte("event: response.created\ndata: {\"type\":\"response.created\",\"sequence_number\":1,\"response\":{\"id\":\"resp_auth_frag_1\",\"status\":\"in_progress\",\"model\":\"auth-ws-frag-model\"}}\n\n"),
		}
		// Split the response.completed SSE JSON object across two stream chunks.
		chunks <- coreexecutor.StreamChunk{
			Payload: []byte("event: response.completed\ndata: {\"type\":\"response."),
		}
		chunks <- coreexecutor.StreamChunk{
			Payload: []byte("completed\",\"sequence_number\":2,\"response\":{\"id\":\"resp_auth_frag_1\",\"status\":\"completed\",\"model\":\"auth-ws-frag-model\",\"output\":[],\"usage\":{\"input_tokens\":40,\"output_tokens\":10,\"total_tokens\":50}}}\n\n"),
		}
		<-ctx.Done()
	}()
	return &coreexecutor.StreamResult{Chunks: chunks}, nil
}

func (*authFragmentedTerminalStreamExecutor) Refresh(_ context.Context, auth *coreauth.Auth) (*coreauth.Auth, error) {
	return auth, nil
}

func (*authFragmentedTerminalStreamExecutor) CountTokens(context.Context, *coreauth.Auth, coreexecutor.Request, coreexecutor.Options) (coreexecutor.Response, error) {
	return coreexecutor.Response{}, errors.New("not implemented")
}

func (*authFragmentedTerminalStreamExecutor) HttpRequest(context.Context, *coreauth.Auth, *http.Request) (*http.Response, error) {
	return nil, errors.New("not implemented")
}

func TestResponsesWebsocketAuthManagerFragmentedTerminalEarlyCompletionRecordsSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const (
		provider = "auth-ws-frag-provider"
		model    = "auth-ws-frag-model"
		authID   = "auth-ws-frag-1"
	)

	hook := &authResultCaptureHook{results: make(chan coreauth.Result, 4)}
	exec := &authFragmentedTerminalStreamExecutor{
		provider:   provider,
		streamDone: make(chan struct{}),
	}
	manager := coreauth.NewManager(nil, nil, hook)
	manager.RegisterExecutor(exec)
	if _, errReg := manager.Register(context.Background(), &coreauth.Auth{
		ID:       authID,
		Provider: provider,
		Status:   coreauth.StatusActive,
	}); errReg != nil {
		t.Fatalf("Register() error = %v", errReg)
	}
	registry.GetGlobalRegistry().RegisterClient(authID, provider, []*registry.ModelInfo{{ID: model}})
	t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(authID) })

	base := handlers.NewBaseAPIHandlers(&sdkconfig.SDKConfig{}, manager)
	h := NewOpenAIResponsesAPIHandler(base)

	router := gin.New()
	router.GET("/v1/responses", h.ResponsesWebsocket)
	server := httptest.NewServer(router)
	defer server.Close()

	conn, _, errDial := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/v1/responses", nil)
	if errDial != nil {
		t.Fatalf("dial websocket failed: %v", errDial)
	}
	defer closeTestCloser(t, "websocket conn", conn)
	if errDeadline := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); errDeadline != nil {
		t.Fatalf("set read deadline failed: %v", errDeadline)
	}

	if errWrite := conn.WriteMessage(websocket.TextMessage, []byte("{\"type\":\"response.create\",\"model\":\""+model+"\",\"input\":[{\"role\":\"user\",\"content\":\"hi\"}]}")); errWrite != nil {
		t.Fatalf("write response.create failed: %v", errWrite)
	}
	for {
		_, data, errRead := conn.ReadMessage()
		if errRead != nil {
			t.Fatalf("read websocket event failed: %v", errRead)
		}
		if ojson.GetBytesNoCopy(data, "type").String() == "response.completed" {
			break
		}
	}
	if errCtrl := conn.WriteControl(
		websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.CloseNormalClosure, "done"),
		time.Now().Add(time.Second),
	); errCtrl != nil {
		t.Fatalf("write close control failed: %v", errCtrl)
	}
	closeTestCloser(t, "websocket conn", conn)

	select {
	case <-exec.streamDone:
	case <-time.After(3 * time.Second):
		t.Fatal("executor stream did not finish after fragmented response.completed")
	}

	select {
	case res := <-hook.results:
		if !res.Success || !res.CompletedResponse || res.AuthID != authID {
			t.Fatalf("recorded auth result = %+v, want Success=true CompletedResponse=true AuthID=%q", res, authID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for AuthManager recordExecutionResult on fragmented WS completion")
	}
}
