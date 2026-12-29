package chat_completions

import (
	. "github.com/raflymhd101/ProxyAPI/internal/constant"
	"github.com/raflymhd101/ProxyAPI/internal/interfaces"
	"github.com/raflymhd101/ProxyAPI/internal/translator/translator"
	sdktranslator "github.com/raflymhd101/ProxyAPI/sdk/translator"
)

func init() {
	translator.Register(
		OpenAI,
		Claude,
		nil,
		interfaces.TranslateResponse{
			Stream:    ConvertClaudeResponseToOpenAI,
			NonStream: ConvertClaudeResponseToOpenAINonStream,
		},
	)
	// The envelope form receives the request context, which carries any
	// system placement policy pinned by the executor for the request.
	sdktranslator.RegisterRequestEnvelope(
		sdktranslator.FormatOpenAI,
		sdktranslator.FormatClaude,
		ConvertOpenAIRequestEnvelopeToClaude,
	)
}
