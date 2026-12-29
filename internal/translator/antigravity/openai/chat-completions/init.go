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
		Antigravity,
		nil,
		interfaces.TranslateResponse{
			Stream:    ConvertAntigravityResponseToOpenAI,
			NonStream: ConvertAntigravityResponseToOpenAINonStream,
		},
	)
	sdktranslator.RegisterRequestEnvelope(
		sdktranslator.FormatOpenAI,
		sdktranslator.FormatAntigravity,
		ConvertOpenAIRequestEnvelopeToAntigravity,
	)
}
