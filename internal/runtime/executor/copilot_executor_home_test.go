package executor

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/clienterror"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executionregistry"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
	tr "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

type copilotHomeDispatcher struct{ qualified bool }

func (copilotHomeDispatcher) HeartbeatOK() bool       { return true }
func (copilotHomeDispatcher) AbortAmbiguousDispatch() {}

func (d copilotHomeDispatcher) RPopAuth(context.Context, string, string, http.Header, int) ([]byte, error) {
	doc := ojson.NewDocString(`{
		"provider":"copilot","model":"gpt-5.3-codex","auth_index":"copilot-home-mock",
		"request_retry":0,"selection_id":"copilot-home-test-selection",
		"auth":{"id":"copilot-home-mock","provider":"copilot","metadata":{
			"base_url":"https://api.enterprise.githubcopilot.com","access_token":"mock-short-token"
		}},
		"model_info":{"id":"gpt-5.3-codex","type":"copilot","context_length":32768,"thinking":{"levels":["low","medium"]}}
	}`)
	if d.qualified {
		for _, path := range []string{"model", "model_info.id"} {
			if errSet := doc.Set(path, "copilot/gpt-5.3-codex"); errSet != nil {
				return nil, errSet
			}
		}
	}
	return doc.Bytes(), nil
}

type copilotDecisionsDispatcher struct {
	copilotHomeDispatcher
	supported bool
	reply     string
	calls     int
}

func (d *copilotDecisionsDispatcher) SupportsDecisions() bool { return d.supported }
func (d *copilotDecisionsDispatcher) RPopAuth(_ context.Context, model, _ string, _ http.Header, _ int) ([]byte, error) {
	d.calls++
	if model != "ticket-router" {
		return nil, fmt.Errorf("unexpected Home route %q", model)
	}
	return []byte(d.reply), nil
}

func TestHomeDecisionsRejectsOpenAICompatibleExecutor(t *testing.T) {
	const model = "partner-upstream"
	cfg := &config.Config{Home: config.HomeConfig{Enabled: true}}
	for _, tc := range []struct {
		name, field string
		wantStatus  int
	}{
		{"stale declaration", `,"supports_decisions":true`, http.StatusNotFound},
		{"disabled", `,"supports_decisions":false`, http.StatusBadGateway},
		{"old reply", "", http.StatusBadGateway},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := cliproxyauth.NewManager(nil, nil, nil)
			m.SetConfig(cfg)
			m.RegisterExecutor(NewOpenAICompatExecutor("openai-compatibility", cfg))
			d := &copilotDecisionsDispatcher{supported: true, reply: fmt.Sprintf(`{
				"model":%q,"provider":"openai-compatible-partner",
				"auth":{"id":"partner-key","provider":"openai-compatible-partner","attributes":{"base_url":"https://partner.test/v1","api_key":"fixture"}},
				"model_info":{"id":%q%s}}`, model, model, tc.field)}
			m.PublishHomeDispatch(d, executionregistry.New(), 1)
			ctx := context.WithValue(t.Context(), "cliproxy.roundtripper", roundTripFunc(func(req *http.Request) (*http.Response, error) {
				t.Errorf("unexpected upstream request %s", req.URL.Path)
				return nil, fmt.Errorf("unexpected upstream request")
			}))
			req := cliproxyexecutor.Request{Model: "ticket-router", Payload: []byte(`{"model":"ticket-router","input":"urgent?","questions":[{"type":"predicate"}]}`)}
			_, err := m.Execute(ctx, []string{"home"}, req, cliproxyexecutor.Options{SourceFormat: tr.FormatOpenAIDecisions})
			if status := clienterror.HTTPStatusFromError(err); status != tc.wantStatus {
				t.Fatalf("HTTP %d, want %d: %v", status, tc.wantStatus, err)
			}
		})
	}
}

func TestCopilotHomeDecisionsConfirmation(t *testing.T) {
	const source = "copilot/gpt-6-luna-decisions"
	const response = `{"model":"gpt-6-luna","answers":[{"name":"urgent","type":"predicate","probability":0.7}],"usage":{"input_tokens":8,"output_tokens":0}}`
	cfg := &config.Config{Home: config.HomeConfig{Enabled: true}}
	records := make(chan usage.Record, 8)
	authID := t.Name()
	usage.RegisterNamedPlugin(t.Name(), &captureAnyProviderUsagePlugin{provider: "copilot", authID: authID, records: records})
	t.Cleanup(func() { usage.RegisterNamedPlugin(t.Name(), noopClaudeUsagePlugin{}) })
	for _, tc := range []struct {
		name, infoModel, snapshot, wantError string
		supported                            bool
		wantDispatch, wantUpstream           int
	}{
		{name: "old Home", wantError: "CLIProxyAPIHome"},
		{name: "missing model info", supported: true, wantDispatch: 1, wantError: "CLIProxyAPIHome"},
		{name: "wrong model", infoModel: "copilot/gpt-6-luna", supported: true, wantDispatch: 1, wantError: "CLIProxyAPIHome"},
		{name: "compatibility profile", infoModel: source, supported: true, wantDispatch: 1, wantUpstream: 1},
		{name: "advertised endpoint snapshot", infoModel: source, snapshot: `,"supported_endpoints":["/v1/decisions"]`, supported: true, wantDispatch: 1, wantUpstream: 1},
		{name: "effort-only snapshot uses compatibility profile", infoModel: source, snapshot: `,"default_reasoning_effort":"high"`, supported: true, wantDispatch: 1, wantUpstream: 1},
		{name: "explicitly empty snapshot", infoModel: source, snapshot: `,"supported_endpoints":[]`, supported: true, wantDispatch: 2, wantError: "no supported endpoint"},
		{name: "conflicting endpoint snapshot", infoModel: source, snapshot: `,"supported_endpoints":["/responses"]`, supported: true, wantDispatch: 2, wantError: "no supported endpoint"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := cliproxyauth.NewManager(nil, nil, nil)
			m.SetConfig(cfg)
			snapshot := ""
			if tc.snapshot != "" {
				snapshot = fmt.Sprintf(`,"copilot_catalog":{"auth_id":%q,"base_url":"https://api.business.githubcopilot.com","expires_at":%q,"models":[{"id":"gpt-6-luna-decisions"%s}]}`, authID, time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano), tc.snapshot)
			}
			modelInfo := ""
			if tc.infoModel != "" {
				modelInfo = fmt.Sprintf(`,"model_info":{"id":%q}`, tc.infoModel)
			}
			d := &copilotDecisionsDispatcher{supported: tc.supported, reply: fmt.Sprintf(`{"model":%q,"provider":"copilot","auth":{"id":%q,"provider":"copilot","metadata":{"base_url":"https://api.business.githubcopilot.com","access_token":"token-B"}}%s%s}`, source, authID, modelInfo, snapshot)}
			m.PublishHomeDispatch(d, executionregistry.New(), 1)
			m.RegisterExecutor(NewCopilotExecutor(cfg))
			calls := 0
			ctx := context.WithValue(t.Context(), "cliproxy.roundtripper", roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				raw, err := io.ReadAll(req.Body)
				if err != nil {
					return nil, err
				}
				if req.URL.String() != "https://api.business.githubcopilot.com/v1/decisions" || req.Header.Get("Authorization") != "Bearer token-B" || ojson.GetBytesNoCopy(raw, "model").String() != "gpt-6-luna-decisions" {
					t.Fatal("wrong Home destination or model")
				}
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(response)), Request: req}, nil
			}))
			got, err := m.Execute(ctx, []string{"home"}, cliproxyexecutor.Request{Model: "ticket-router", Payload: []byte(`{"model":"ticket-router","input":"hello","questions":[{"type":"predicate","name":"urgent","instructions":"Is it urgent?"}]}`)}, cliproxyexecutor.Options{SourceFormat: tr.FormatOpenAIDecisions})
			if calls != tc.wantUpstream || d.calls != tc.wantDispatch {
				t.Fatalf("upstream=%d dispatches=%d error=%v", calls, d.calls, err)
			}
			if tc.wantUpstream == 0 {
				if err == nil || (tc.wantError != "" && !strings.Contains(err.Error(), tc.wantError)) {
					t.Fatalf("expected Home route error containing %q: %v", tc.wantError, err)
				}
			} else if err != nil || string(got.Payload) != response {
				t.Fatalf("bad Decisions response: %q %v", got.Payload, err)
			} else {
				waitCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				for {
					select {
					case record := <-records:
						if record.AuthID != authID || record.Failed {
							continue
						}
						if record.Model != source || record.ResponseModel == "gpt-6-luna" || record.Detail.InputTokens != 8 || record.Detail.OutputTokens != 0 {
							t.Fatalf("bad Decisions usage: model=%q response_model=%q tokens=%+v", record.Model, record.ResponseModel, record.Detail)
						}
						return
					case <-waitCtx.Done():
						t.Fatal("missing Decisions usage")
					}
				}
			}
		})
	}
}
