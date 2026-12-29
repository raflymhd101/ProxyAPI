package helps

import (
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
)

func TestCompactionPluginPromptOverrideAndSafeJSONEscaping(t *testing.T) {
	source := []byte(`{"model":"claude-sonnet-5","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"Fix build error in internal/app.go"}]},{"type":"compaction_trigger"}]}`)
	customPrompt := "Preserve constraints, file paths, and \"exact\" errors.\nList pending tasks."

	prepared := PrepareAntigravityCompactionSummaryPayloadWithPrompt(source, "claude-sonnet-5", customPrompt)
	if !ojson.ValidBytes(prepared) {
		t.Fatalf("prepared payload is not valid JSON: %s", string(prepared))
	}
	input := ojson.GetBytesNoCopy(prepared, "input")
	if !input.IsArray() || len(input.Array()) != 2 {
		t.Fatalf("input len = %d, want 2; payload = %s", len(input.Array()), string(prepared))
	}
	gotPrompt := input.Array()[1].Get("content.0.text").String()
	if gotPrompt != customPrompt {
		t.Fatalf("summary prompt = %q, want %q", gotPrompt, customPrompt)
	}
	if strings.Contains(string(prepared), DefaultCompactionSummaryPrompt) {
		t.Fatalf("default prompt leaked into overridden summary payload: %s", string(prepared))
	}
}
