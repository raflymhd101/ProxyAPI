package openai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/api/middleware"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/cache"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/logging"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	runtimeexecutor "github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor"
	_ "github.com/router-for-me/CLIProxyAPI/v8/internal/translator"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/api/handlers"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
	sdkconfig "github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

type issue6332Capture struct {
	records chan usage.Record
	authID  string
}

func (p *issue6332Capture) HandleUsage(_ context.Context, r usage.Record) {
	if r.AuthID == p.authID {
		p.records <- r
	}
}

type issue6332Writer struct {
	*httptest.ResponseRecorder
	cancel     context.CancelFunc
	event      string
	failWrite  bool
	shortWrite bool
	failFlush  bool
}

func (w *issue6332Writer) Write(p []byte) (int, error) {
	if w.failWrite && strings.Contains(string(p), w.event) {
		if w.shortWrite {
			return len(p) - 1, nil
		}
		return 0, io.ErrClosedPipe
	}
	return w.ResponseRecorder.Write(p)
}
func (w *issue6332Writer) Flush() {
	w.ResponseRecorder.Flush()
	if strings.Contains(w.Body.String(), w.event) {
		w.cancel()
	}
}

func (w *issue6332Writer) FlushError() error {
	w.Flush()
	if w.failFlush && strings.Contains(w.Body.String(), w.event) {
		return io.ErrClosedPipe
	}
	return nil
}

func TestIssue6332PendingCompletionWriteFailure(t *testing.T) {
	h := NewOpenAIResponsesAPIHandler(handlers.NewBaseAPIHandlers(&sdkconfig.SDKConfig{}, nil))
	writer := &issue6332Writer{ResponseRecorder: httptest.NewRecorder(), cancel: func() {}, event: "response.completed", failWrite: true}
	c, _ := gin.CreateTestContext(writer)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	data := make(chan []byte, 1)
	data <- []byte(`data: {"type":"response.completed"}`)
	close(data)
	var outcome error
	h.forwardResponsesStream(c, c.Writer, func(err error) { outcome = err }, data, nil, nil)
	if outcome == nil {
		t.Fatal("buffered completion write failure was reported as success")
	}
}

func TestIssue6332MiddlewareFlushError(t *testing.T) {
	for _, requestLogging := range []bool{false, true} {
		name := "trace"
		if requestLogging {
			name = "trace_and_request_log"
		}
		t.Run(name, func(t *testing.T) {
			router := gin.New()
			router.Use(func(c *gin.Context) { logging.SetGinRequestID(c, "6332"); c.Next() })
			router.Use(logging.CPATraceIDMiddleware())
			logsDir := t.TempDir()
			if requestLogging {
				router.Use(middleware.RequestLoggingMiddleware(logging.NewFileRequestLogger(true, logsDir, "", 0)))
			}
			router.POST("/v1/responses", func(c *gin.Context) {
				logging.SetGinCPATraceID(c, "test-auth")
				c.Header("Content-Type", "text/event-stream")
				// Flush before the first write must still commit Gin status and trace headers.
				if errFlush := flushResponsesSSE(c.Writer); !errors.Is(errFlush, io.ErrClosedPipe) {
					t.Errorf("middleware flush error = %v, want closed pipe", errFlush)
				}
				if !c.Writer.Written() {
					t.Error("flush did not commit Gin headers")
				}
				_, _ = c.Writer.Write([]byte("data: logged-response\n\n"))
			})
			writer := &issue6332Writer{ResponseRecorder: httptest.NewRecorder(), cancel: func() {}, failFlush: true}
			router.ServeHTTP(writer, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"stream":true}`)))
			if writer.Result().Header.Get(logging.CPATraceIDHeader) == "" {
				t.Error("flush skipped trace header behavior")
			}
			if requestLogging {
				files, errReadDir := os.ReadDir(logsDir)
				if errReadDir != nil {
					t.Fatal(errReadDir)
				}
				found := false
				for _, file := range files {
					data, errReadFile := os.ReadFile(filepath.Join(logsDir, file.Name()))
					if errReadFile != nil {
						t.Fatal(errReadFile)
					}
					found = found || strings.Contains(string(data), "logged-response")
				}
				if !found {
					t.Error("middleware did not capture response body")
				}
			}
		})
	}
}

func TestIssue6332ReasoningReplayTwoTurns(t *testing.T) {
	for _, mode := range []string{"held_open", "client_cancel", "clean_eof", "flush_failure"} {
		t.Run(mode, func(t *testing.T) {
			const model = "gemini-3.7-flash"
			signature := strings.Repeat("s", 128)
			session := t.Name()
			cache.ClearAntigravityReasoningReplayCache()
			t.Cleanup(cache.ClearAntigravityReasoningReplayCache)
			cache.ClearAntigravityCredentialSignatures()
			t.Cleanup(cache.ClearAntigravityCredentialSignatures)
			capture := &issue6332Capture{records: make(chan usage.Record, 8), authID: t.Name()}
			usage.RegisterNamedPlugin(t.Name(), capture)
			t.Cleanup(func() { usage.RegisterNamedPlugin(t.Name(), responsesUsageNop{}) })
			requests := make(chan []byte, 2)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, errRead := io.ReadAll(r.Body)
				if errRead != nil {
					t.Error(errRead)
					return
				}
				requests <- body
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, `data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"id":"native-call","name":"lookup","args":{"key":"value"}},"thoughtSignature":"`+signature+`"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":11,"candidatesTokenCount":22,"totalTokenCount":33},"responseId":"resp-replay"}}`+"\n\n")
				w.(http.Flusher).Flush()
				if mode != "clean_eof" {
					<-r.Context().Done()
				}
			}))
			defer server.Close()
			manager := cliproxyauth.NewManager(nil, nil, nil)
			manager.RegisterExecutor(runtimeexecutor.NewAntigravityExecutor(&config.Config{}))
			auth := &cliproxyauth.Auth{ID: t.Name(), Provider: "antigravity", Status: cliproxyauth.StatusActive, ProxyURL: "direct", Metadata: map[string]any{"access_token": "token", "expired": time.Now().Add(time.Hour).Format(time.RFC3339), "project_id": "project"}, Attributes: map[string]string{"base_url": server.URL}}
			if _, errRegister := manager.Register(context.Background(), auth); errRegister != nil {
				t.Fatal(errRegister)
			}
			registry.GetGlobalRegistry().RegisterClient(auth.ID, auth.Provider, []*registry.ModelInfo{{ID: model}})
			t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(auth.ID) })
			h := NewOpenAIResponsesAPIHandler(handlers.NewBaseAPIHandlers(&sdkconfig.SDKConfig{}, manager))
			router := gin.New()
			router.Use(logging.CPATraceIDMiddleware(), middleware.RequestLoggingMiddleware(logging.NewFileRequestLogger(true, t.TempDir(), "", 0)))
			router.POST("/v1/responses", h.Responses)
			call := func(payload string) string {
				t.Helper()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				clientCancel := func() {}
				if mode == "client_cancel" {
					clientCancel = cancel
				}
				writer := &issue6332Writer{ResponseRecorder: httptest.NewRecorder(), cancel: clientCancel, event: "response.completed", failFlush: mode == "flush_failure"}
				request := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(payload)).WithContext(ctx)
				request.Header.Set("Session-Id", session)
				router.ServeHTTP(writer, request)
				select {
				case record := <-capture.records:
					if record.Failed != (mode == "flush_failure") {
						t.Errorf("unexpected delivery outcome: %+v", record)
					}
					if mode == "flush_failure" && !strings.Contains(record.Fail.Body, io.ErrClosedPipe.Error()) {
						t.Errorf("flush error not preserved: %+v", record.Fail)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("usage not published")
				}
				return writer.Body.String()
			}
			first := `{"model":"gemini-3.7-flash","input":[{"role":"user","content":"hello"}],"stream":true,"tools":[{"type":"function","name":"lookup","parameters":{"type":"object","properties":{"key":{"type":"string"}}}}]}`
			downstream := call(first)
			<-requests
			grantSum := sha256.Sum256([]byte("\x00token"))
			sigScope := "id:" + auth.ID + "\x00grant:" + hex.EncodeToString(grantSum[:8]) + "\x00project"
			scopeSum := sha256.Sum256([]byte(sigScope))
			replayKey := "auth:" + hex.EncodeToString(scopeSum[:]) + ":responses:" + session
			items, ok := cache.GetAntigravityReasoningReplayItems(model, replayKey)

			if !ok || len(items) == 0 {
				t.Error("complete upstream output did not commit reasoning replay")
			}
			var functionCall ojson.Result
			for _, line := range strings.Split(downstream, "\n") {
				if !strings.HasPrefix(line, "data:") {
					continue
				}
				event := ojson.Parse(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
				if event.Get("type").String() == "response.completed" {
					for _, item := range event.Get("response.output").Array() {
						if item.Get("type").String() == "function_call" {
							functionCall = item
						}
					}
				}
			}
			if !functionCall.Exists() {
				t.Fatalf("no completed tool call: %s", downstream)
			}
			// Deliberately omit encrypted reasoning: restoration must come from the session ledger.
			secondDoc := ojson.NewDocString(first)
			_ = secondDoc.Set("input.-1", map[string]any{"type": "function_call", "call_id": functionCall.Get("call_id").String(), "name": "lookup", "arguments": `{"key":"value"}`})
			_ = secondDoc.Set("input.-1", map[string]any{"type": "function_call_output", "call_id": functionCall.Get("call_id").String(), "output": "found"})
			second := secondDoc.String()
			downstreamSecond := call(second)
			var upstream []byte
			select {
			case upstream = <-requests:
			case <-time.After(5 * time.Second):
				t.Fatalf("second turn did not reach upstream: %s", downstreamSecond)
			}
			restored := false
			for _, content := range ojson.GetBytesNoCopy(upstream, "request.contents").Array() {
				for _, part := range content.Get("parts").Array() {
					if part.Get("functionCall.name").String() == "lookup" && part.Get("thoughtSignature").String() == signature {
						restored = true
					}
				}
			}
			if !restored {
				t.Errorf("second turn lost tool-call signature: %s", upstream)
			}
		})
	}
}

func TestIssue6332NativeGeminiCompletedWithoutEOF(t *testing.T) {
	capture := &issue6332Capture{records: make(chan usage.Record, 8), authID: t.Name()}
	usage.RegisterNamedPlugin(t.Name(), capture)
	t.Cleanup(func() { usage.RegisterNamedPlugin(t.Name(), responsesUsageNop{}) })
	release := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"hello"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":11,"candidatesTokenCount":22,"totalTokenCount":33},"responseId":"native"}`+"\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	defer close(release)
	manager := cliproxyauth.NewManager(nil, nil, nil)
	manager.RegisterExecutor(runtimeexecutor.NewGeminiExecutor(&config.Config{}))
	auth := &cliproxyauth.Auth{ID: t.Name(), Provider: "gemini", Status: cliproxyauth.StatusActive, ProxyURL: "direct", Attributes: map[string]string{"api_key": "token", "base_url": server.URL}}
	if _, errRegister := manager.Register(context.Background(), auth); errRegister != nil {
		t.Fatal(errRegister)
	}
	registry.GetGlobalRegistry().RegisterClient(auth.ID, auth.Provider, []*registry.ModelInfo{{ID: "gemini-3.7-flash"}})
	t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(auth.ID) })
	router := gin.New()
	router.POST("/v1/responses", NewOpenAIResponsesAPIHandler(handlers.NewBaseAPIHandlers(&sdkconfig.SDKConfig{}, manager)).Responses)
	completed := make(chan struct{}, 1)
	writer := &issue6332Writer{ResponseRecorder: httptest.NewRecorder(), event: "response.completed", cancel: func() {
		select {
		case completed <- struct{}{}:
		default:
		}
	}}
	done := make(chan struct{})
	go func() {
		router.ServeHTTP(writer, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gemini-3.7-flash","input":"hello","stream":true}`)))
		close(done)
	}()
	select {
	case <-completed:
	case <-time.After(5 * time.Second):
		t.Fatal("completion not delivered")
	}
	// The unsupported executor must retain its EOF lifecycle, not be cancelled by completion.
	select {
	case <-done:
		t.Error("native Gemini cancelled before EOF without client cancellation")
	case <-time.After(100 * time.Millisecond):
	}
	release <- struct{}{}
	<-done
	select {
	case record := <-capture.records:
		if record.Failed || record.Detail.InputTokens != 11 || record.Detail.OutputTokens != 22 || record.Detail.TotalTokens != 33 {
			t.Errorf("native Gemini outcome = %+v", record)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("usage not published")
	}
}
