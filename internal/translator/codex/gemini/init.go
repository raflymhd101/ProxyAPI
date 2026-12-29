package gemini

import (
	. "github.com/raflymhd101/ProxyAPI/internal/constant"
	"github.com/raflymhd101/ProxyAPI/internal/interfaces"
	"github.com/raflymhd101/ProxyAPI/internal/translator/translator"
)

func init() {
	translator.Register(
		Gemini,
		Codex,
		ConvertGeminiRequestToCodex,
		interfaces.TranslateResponse{
			Stream:     ConvertCodexResponseToGemini,
			NonStream:  ConvertCodexResponseToGeminiNonStream,
			TokenCount: GeminiTokenCount,
		},
	)
}
