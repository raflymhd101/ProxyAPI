package executor

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	_ "github.com/router-for-me/CLIProxyAPI/v8/internal/translator"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

type codexTokenSchemaHooks struct {
	body []byte
}

func (h *codexTokenSchemaHooks) NormalizeRequest(_ context.Context, _, _ sdktranslator.Format, _ string, body []byte, _ bool) []byte {
	h.body = bytes.Clone(body)
	return body
}

func (*codexTokenSchemaHooks) TranslateRequest(context.Context, sdktranslator.Format, sdktranslator.Format, string, []byte, bool) ([]byte, bool) {
	return nil, false
}

func (*codexTokenSchemaHooks) NormalizeResponseBefore(context.Context, sdktranslator.Format, sdktranslator.Format, string, []byte, []byte, []byte, bool) []byte {
	return nil
}

func (*codexTokenSchemaHooks) TranslateResponse(context.Context, sdktranslator.Format, sdktranslator.Format, string, []byte, []byte, []byte, bool) ([]byte, bool) {
	return nil, false
}

func (*codexTokenSchemaHooks) NormalizeResponseAfter(context.Context, sdktranslator.Format, sdktranslator.Format, string, []byte, []byte, []byte, bool) []byte {
	return nil
}

func TestCodexExecutorCountTokensClaudeModelEstimates(t *testing.T) {
	exec := NewCodexExecutor(&config.Config{})
	for _, tc := range []struct {
		model string
		want  int64
	}{
		{"gpt-6.2-sol", 16},
		{"gpt-6-astra", 16},
		{"gpt-6", 16},
		{"gpt-5.6-sol", 16},
		{"gpt-4.1", 16},
		{"gpt-4o", 16},
		{"gpt-4", 24},
		{"gpt-60", 24},
	} {
		t.Run(tc.model, func(t *testing.T) {
			resp, errCount := exec.CountTokens(t.Context(), nil, cliproxyexecutor.Request{
				Model:   tc.model,
				Payload: []byte(fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"你好，世界！这是一个用于测试分词器的中文句子。"}]}`, tc.model)),
			}, cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatClaude})
			if errCount != nil {
				t.Fatal(errCount)
			}
			if got := ojson.GetBytes(resp.Payload, "input_tokens").Int(); got != tc.want {
				t.Errorf("input_tokens = %d, want %d", got, tc.want)
			}
		})
	}
}
