package openai

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/api/handlers"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	coreexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdkconfig "github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type prewarmSessionTrackingExecutor struct {
	provider string

	mu                 sync.Mutex
	streamCalls        int
	payloads           [][]byte
	models             []string
	sessionIDs         []string
	requiredUpstreamWS []bool
	closedSessionIDs   []string
	disconnectChans    map[string]chan error
	responseIDPrefix   string
}

func (e *prewarmSessionTrackingExecutor) Identifier() string { return e.provider }

func (e *prewarmSessionTrackingExecutor) Execute(context.Context, *coreauth.Auth, coreexecutor.Request, coreexecutor.Options) (coreexecutor.Response, error) {
	return coreexecutor.Response{}, errors.New("not implemented")
}

func (e *prewarmSessionTrackingExecutor) ExecuteStream(ctx context.Context, _ *coreauth.Auth, req coreexecutor.Request, opts coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	e.mu.Lock()
	e.streamCalls++
	callNum := e.streamCalls
	e.payloads = append(e.payloads, bytes.Clone(req.Payload))
	e.models = append(e.models, req.Model)
	sessionID := ""
	if len(opts.Metadata) > 0 {
		if raw, ok := opts.Metadata[coreexecutor.ExecutionSessionMetadataKey]; ok && raw != nil {
			sessionID = strings.TrimSpace(fmt.Sprint(raw))
		}
	}
	e.sessionIDs = append(e.sessionIDs, sessionID)
	e.requiredUpstreamWS = append(e.requiredUpstreamWS, coreexecutor.RequiredUpstreamWebsocket(ctx))
	prefix := e.responseIDPrefix
	if prefix == "" {
		prefix = "resp-" + e.provider
	}
	e.mu.Unlock()

	chunks := make(chan coreexecutor.StreamChunk, 1)
	chunks <- coreexecutor.StreamChunk{
		Payload: []byte(fmt.Sprintf(`data: {"type":"response.completed","response":{"id":"%s-%d","output":[{"type":"message","id":"out-%s-%d"}]}}`+"\n\n", prefix, callNum, e.provider, callNum)),
	}
	close(chunks)
	return &coreexecutor.StreamResult{Chunks: chunks}, nil
}

func (e *prewarmSessionTrackingExecutor) Refresh(_ context.Context, auth *coreauth.Auth) (*coreauth.Auth, error) {
	return auth, nil
}

func (e *prewarmSessionTrackingExecutor) CountTokens(context.Context, *coreauth.Auth, coreexecutor.Request, coreexecutor.Options) (coreexecutor.Response, error) {
	return coreexecutor.Response{}, errors.New("not implemented")
}

func (e *prewarmSessionTrackingExecutor) HttpRequest(context.Context, *coreauth.Auth, *http.Request) (*http.Response, error) {
	return nil, errors.New("not implemented")
}

func (e *prewarmSessionTrackingExecutor) UpstreamDisconnectChan(sessionID string) <-chan error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.disconnectChans == nil {
		e.disconnectChans = make(map[string]chan error)
	}
	if ch, ok := e.disconnectChans[sessionID]; ok && ch != nil {
		return ch
	}
	ch := make(chan error, 1)
	e.disconnectChans[sessionID] = ch
	return ch
}

func (e *prewarmSessionTrackingExecutor) CloseExecutionSession(sessionID string) {
	sessionID = strings.TrimSpace(sessionID)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closedSessionIDs = append(e.closedSessionIDs, sessionID)
	delete(e.disconnectChans, sessionID)
}

func (e *prewarmSessionTrackingExecutor) triggerDisconnect(sessionID string, err error) bool {
	sessionID = strings.TrimSpace(sessionID)
	e.mu.Lock()
	ch := e.disconnectChans[sessionID]
	e.mu.Unlock()
	if ch == nil {
		return false
	}
	select {
	case ch <- err:
		return true
	default:
		return false
	}
}

func (e *prewarmSessionTrackingExecutor) snapshot() (int, [][]byte, []string, []string, []bool, []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	payloads := make([][]byte, len(e.payloads))
	for i := range e.payloads {
		payloads[i] = bytes.Clone(e.payloads[i])
	}
	return e.streamCalls,
		payloads,
		append([]string(nil), e.models...),
		append([]string(nil), e.sessionIDs...),
		append([]bool(nil), e.requiredUpstreamWS...),
		append([]string(nil), e.closedSessionIDs...)
}

type prewarmPluginRouteHost struct {
	mu          sync.Mutex
	streamCalls int
	payloads    [][]byte
	models      []string
}

func (*prewarmPluginRouteHost) HasModelRouters() bool { return true }

func (*prewarmPluginRouteHost) RouteModel(_ context.Context, req pluginapi.ModelRouteRequest) (pluginapi.ModelRouteResponse, bool) {
	if !ojson.GetBytesNoCopy(req.Body, "route_to_plugin").Bool() {
		return pluginapi.ModelRouteResponse{}, false
	}
	return pluginapi.ModelRouteResponse{
		Handled:    true,
		TargetKind: pluginapi.ModelRouteTargetExecutor,
		Target:     "prewarm-plugin-executor",
	}, true
}

func (*prewarmPluginRouteHost) ExecutePluginExecutor(context.Context, string, coreexecutor.Request, coreexecutor.Options) (coreexecutor.Response, error) {
	return coreexecutor.Response{}, errors.New("not implemented")
}

func (*prewarmPluginRouteHost) CountPluginExecutor(context.Context, string, coreexecutor.Request, coreexecutor.Options) (coreexecutor.Response, error) {
	return coreexecutor.Response{}, errors.New("not implemented")
}

func (h *prewarmPluginRouteHost) ExecutePluginExecutorStream(_ context.Context, _ string, req coreexecutor.Request, _ coreexecutor.Options) (*coreexecutor.StreamResult, error) {
	h.mu.Lock()
	h.streamCalls++
	callNum := h.streamCalls
	h.payloads = append(h.payloads, bytes.Clone(req.Payload))
	h.models = append(h.models, req.Model)
	h.mu.Unlock()

	chunks := make(chan coreexecutor.StreamChunk, 1)
	chunks <- coreexecutor.StreamChunk{
		Payload: []byte(fmt.Sprintf(`data: {"type":"response.completed","response":{"id":"resp-plugin-%d","output":[{"type":"message","id":"out-plugin-%d"}]}}`+"\n\n", callNum, callNum)),
	}
	close(chunks)
	return &coreexecutor.StreamResult{Chunks: chunks}, nil
}

func (h *prewarmPluginRouteHost) snapshot() (int, [][]byte, []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	payloads := make([][]byte, len(h.payloads))
	for i := range h.payloads {
		payloads[i] = bytes.Clone(h.payloads[i])
	}
	return h.streamCalls, payloads, append([]string(nil), h.models...)
}

func assertLocalPrewarmResponsePair(t *testing.T, conn *websocket.Conn, wantModel string) string {
	t.Helper()

	_, createdPayload, errReadCreated := conn.ReadMessage()
	if errReadCreated != nil {
		t.Fatalf("read prewarm created message: %v", errReadCreated)
	}
	if got := ojson.GetBytesNoCopy(createdPayload, "type").String(); got != "response.created" {
		t.Fatalf("prewarm created event type = %q, want response.created (payload: %s)", got, createdPayload)
	}
	prewarmID := ojson.GetBytesNoCopy(createdPayload, "response.id").String()
	if !strings.HasPrefix(prewarmID, "resp_prewarm_") {
		t.Fatalf("prewarm response.id = %q, want resp_prewarm_* prefix", prewarmID)
	}
	if wantModel != "" {
		if got := ojson.GetBytesNoCopy(createdPayload, "response.model").String(); got != wantModel {
			t.Fatalf("prewarm created response.model = %q, want %q", got, wantModel)
		}
	}

	_, completedPayload, errReadCompleted := conn.ReadMessage()
	if errReadCompleted != nil {
		t.Fatalf("read prewarm completed message: %v", errReadCompleted)
	}
	if got := ojson.GetBytesNoCopy(completedPayload, "type").String(); got != wsEventTypeCompleted {
		t.Fatalf("prewarm completed event type = %q, want %q (payload: %s)", got, wsEventTypeCompleted, completedPayload)
	}
	if got := ojson.GetBytesNoCopy(completedPayload, "response.id").String(); got != prewarmID {
		t.Fatalf("prewarm completed response.id = %q, want %q", got, prewarmID)
	}
	outputField := ojson.GetBytesNoCopy(completedPayload, "response.output")
	if !outputField.Exists() || !outputField.IsArray() || len(outputField.Array()) != 0 {
		t.Fatalf("prewarm completed output = %q (exists=%v isArray=%v), want empty array", outputField.Raw, outputField.Exists(), outputField.IsArray())
	}
	usageField := ojson.GetBytesNoCopy(completedPayload, "response.usage")
	if !usageField.Exists() || !usageField.IsObject() {
		t.Fatalf("prewarm completed usage = %q (exists=%v), want object", usageField.Raw, usageField.Exists())
	}
	for _, tokenField := range []string{
		"response.usage.input_tokens",
		"response.usage.output_tokens",
		"response.usage.total_tokens",
	} {
		field := ojson.GetBytesNoCopy(completedPayload, tokenField)
		if !field.Exists() || field.Type != ojson.Number || field.Int() != 0 {
			t.Fatalf("prewarm completed %s = %q (exists=%v type=%v), want numeric 0", tokenField, field.Raw, field.Exists(), field.Type)
		}
	}
	if wantModel != "" {
		if got := ojson.GetBytesNoCopy(completedPayload, "response.model").String(); got != wantModel {
			t.Fatalf("prewarm completed response.model = %q, want %q", got, wantModel)
		}
	}
	return prewarmID
}

func TestResponsesWebsocketLocalPrewarmClosesStaleUpstreamWebsocketSession(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const wsModel = "issue9348-codex-ws-model"
	const httpModel = "issue9348-http-only-model"

	codexExec := &prewarmSessionTrackingExecutor{provider: "codex"}
	httpExec := &prewarmSessionTrackingExecutor{provider: "claude"}
	manager := coreauth.NewManager(nil, nil, nil)
	manager.RegisterExecutor(codexExec)
	manager.RegisterExecutor(httpExec)

	wsAuth := &coreauth.Auth{
		ID:         "issue9348-auth-codex-ws",
		Provider:   "codex",
		Status:     coreauth.StatusActive,
		Attributes: map[string]string{"websockets": "true"},
	}
	httpAuth := &coreauth.Auth{
		ID:       "issue9348-auth-claude-http",
		Provider: "claude",
		Status:   coreauth.StatusActive,
	}
	for _, auth := range []*coreauth.Auth{wsAuth, httpAuth} {
		if _, errRegister := manager.Register(context.Background(), auth); errRegister != nil {
			t.Fatalf("register auth %s: %v", auth.ID, errRegister)
		}
	}
	registry.GetGlobalRegistry().RegisterClient(wsAuth.ID, wsAuth.Provider, []*registry.ModelInfo{{ID: wsModel}})
	registry.GetGlobalRegistry().RegisterClient(httpAuth.ID, httpAuth.Provider, []*registry.ModelInfo{{ID: httpModel}})
	t.Cleanup(func() {
		registry.GetGlobalRegistry().UnregisterClient(wsAuth.ID)
		registry.GetGlobalRegistry().UnregisterClient(httpAuth.ID)
	})

	base := handlers.NewBaseAPIHandlers(&sdkconfig.SDKConfig{}, manager)
	h := NewOpenAIResponsesAPIHandler(base)
	router := gin.New()
	router.GET("/v1/responses/ws", h.ResponsesWebsocket)
	server := httptest.NewServer(router)
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/v1/responses/ws"
	conn, _, errDial := websocket.DefaultDialer.Dial(wsURL, nil)
	if errDial != nil {
		t.Fatalf("dial websocket: %v", errDial)
	}
	defer func() {
		if errClose := conn.Close(); errClose != nil && !errors.Is(errClose, net.ErrClosed) {
			t.Errorf("close websocket: %v", errClose)
		}
	}()
	if errDeadline := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); errDeadline != nil {
		t.Fatalf("set read deadline: %v", errDeadline)
	}

	// Turn 1: establish an upstream Codex WebSocket session.
	turn1 := fmt.Sprintf(`{"type":"response.create","model":%q,"input":[{"type":"message","id":"msg-ws-1"}]}`, wsModel)
	if errWrite := conn.WriteMessage(websocket.TextMessage, []byte(turn1)); errWrite != nil {
		t.Fatalf("write turn 1: %v", errWrite)
	}
	_, turn1Resp, errRead1 := conn.ReadMessage()
	if errRead1 != nil {
		t.Fatalf("read turn 1: %v", errRead1)
	}
	if got := ojson.GetBytesNoCopy(turn1Resp, "type").String(); got != wsEventTypeCompleted {
		t.Fatalf("turn 1 type = %q, want %q", got, wsEventTypeCompleted)
	}
	wsCalls, _, _, wsSessionIDs, _, wsClosedBefore := codexExec.snapshot()
	if wsCalls != 1 || len(wsSessionIDs) != 1 || wsSessionIDs[0] == "" {
		t.Fatalf("turn 1 codex calls=%d sessionIDs=%v, want 1 non-empty session ID", wsCalls, wsSessionIDs)
	}
	if len(wsClosedBefore) != 0 {
		t.Fatalf("closed sessions before prewarm = %v, want empty", wsClosedBefore)
	}
	upstreamSessionID := wsSessionIDs[0]

	// Turn 2: switch to an HTTP-only model with a local generate:false warm-up.
	turn2 := fmt.Sprintf(`{"type":"response.create","model":%q,"generate":false,"input":[{"type":"message","id":"msg-prewarm"}]}`, httpModel)
	if errWrite := conn.WriteMessage(websocket.TextMessage, []byte(turn2)); errWrite != nil {
		t.Fatalf("write turn 2 prewarm: %v", errWrite)
	}
	prewarmID := assertLocalPrewarmResponsePair(t, conn, httpModel)

	httpCallsAfterPrewarm, _, _, _, _, _ := httpExec.snapshot()
	if httpCallsAfterPrewarm != 0 {
		t.Fatalf("http executor calls after local prewarm = %d, want 0", httpCallsAfterPrewarm)
	}
	_, _, _, _, _, wsClosedAfterPrewarm := codexExec.snapshot()
	if len(wsClosedAfterPrewarm) != 1 || wsClosedAfterPrewarm[0] != upstreamSessionID {
		t.Fatalf("closed upstream WS sessions after local prewarm = %v, want [%s]", wsClosedAfterPrewarm, upstreamSessionID)
	}

	// Turn 3: follow-up referencing the synthesized resp_prewarm_* ID (omitting model).
	turn3 := fmt.Sprintf(`{"type":"response.create","previous_response_id":%q,"input":[{"type":"message","id":"msg-followup"}]}`, prewarmID)
	if errWrite := conn.WriteMessage(websocket.TextMessage, []byte(turn3)); errWrite != nil {
		t.Fatalf("write turn 3 followup: %v", errWrite)
	}
	_, turn3Resp, errRead3 := conn.ReadMessage()
	if errRead3 != nil {
		t.Fatalf("read turn 3 followup (must not close with 1012 replay required): %v", errRead3)
	}
	if got := ojson.GetBytesNoCopy(turn3Resp, "type").String(); got != wsEventTypeCompleted {
		t.Fatalf("turn 3 type = %q, want %q (payload: %s)", got, wsEventTypeCompleted, turn3Resp)
	}

	httpCalls, httpPayloads, httpModels, _, _, _ := httpExec.snapshot()
	if httpCalls != 1 || len(httpPayloads) != 1 {
		t.Fatalf("http executor calls = %d, want 1", httpCalls)
	}
	if len(httpModels) != 1 || httpModels[0] != httpModel {
		t.Fatalf("http executor models = %v, want [%s]", httpModels, httpModel)
	}
	forwarded := httpPayloads[0]
	if ojson.GetBytesNoCopy(forwarded, "previous_response_id").Exists() {
		t.Fatalf("previous_response_id leaked to HTTP upstream: %s", forwarded)
	}
	if ojson.GetBytesNoCopy(forwarded, "generate").Exists() {
		t.Fatalf("generate leaked to HTTP upstream: %s", forwarded)
	}
	inputItems := ojson.GetBytesNoCopy(forwarded, "input").Array()
	if len(inputItems) != 2 || inputItems[0].Get("id").String() != "msg-prewarm" || inputItems[1].Get("id").String() != "msg-followup" {
		t.Fatalf("forwarded input = %s, want [msg-prewarm, msg-followup]", ojson.GetBytesNoCopy(forwarded, "input").Raw)
	}
}

func TestResponsesWebsocketPrewarmStillPassthroughForNativeWebsocketRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const wsModel = "issue9348-codex-native-prewarm-model"

	codexExec := &prewarmSessionTrackingExecutor{provider: "codex"}
	manager := coreauth.NewManager(nil, nil, nil)
	manager.RegisterExecutor(codexExec)

	wsAuth := &coreauth.Auth{
		ID:         "issue9348-auth-codex-native-prewarm",
		Provider:   "codex",
		Status:     coreauth.StatusActive,
		Attributes: map[string]string{"websockets": "true"},
	}
	if _, errRegister := manager.Register(context.Background(), wsAuth); errRegister != nil {
		t.Fatalf("register auth: %v", errRegister)
	}
	registry.GetGlobalRegistry().RegisterClient(wsAuth.ID, wsAuth.Provider, []*registry.ModelInfo{{ID: wsModel}})
	t.Cleanup(func() {
		registry.GetGlobalRegistry().UnregisterClient(wsAuth.ID)
	})

	base := handlers.NewBaseAPIHandlers(&sdkconfig.SDKConfig{}, manager)
	h := NewOpenAIResponsesAPIHandler(base)
	router := gin.New()
	router.GET("/v1/responses/ws", h.ResponsesWebsocket)
	server := httptest.NewServer(router)
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/v1/responses/ws"
	conn, _, errDial := websocket.DefaultDialer.Dial(wsURL, nil)
	if errDial != nil {
		t.Fatalf("dial websocket: %v", errDial)
	}
	defer func() {
		if errClose := conn.Close(); errClose != nil && !errors.Is(errClose, net.ErrClosed) {
			t.Errorf("close websocket: %v", errClose)
		}
	}()
	if errDeadline := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); errDeadline != nil {
		t.Fatalf("set read deadline: %v", errDeadline)
	}

	req := fmt.Sprintf(`{"type":"response.create","model":%q,"generate":false,"input":[{"type":"message","id":"msg-native-warm"}]}`, wsModel)
	if errWrite := conn.WriteMessage(websocket.TextMessage, []byte(req)); errWrite != nil {
		t.Fatalf("write native prewarm: %v", errWrite)
	}
	_, resp, errRead := conn.ReadMessage()
	if errRead != nil {
		t.Fatalf("read native prewarm response: %v", errRead)
	}
	if got := ojson.GetBytesNoCopy(resp, "type").String(); got != wsEventTypeCompleted {
		t.Fatalf("native prewarm response type = %q, want %q", got, wsEventTypeCompleted)
	}
	wsCalls, wsPayloads, _, _, _, _ := codexExec.snapshot()
	if wsCalls != 1 || len(wsPayloads) != 1 {
		t.Fatalf("codex executor calls = %d, want 1", wsCalls)
	}
	gen := ojson.GetBytesNoCopy(wsPayloads[0], "generate")
	if !gen.Exists() || gen.Bool() {
		t.Fatalf("native WS prewarm generate field = %q (exists=%v), want false", gen.Raw, gen.Exists())
	}
}
