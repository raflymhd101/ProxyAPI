package responses

import (
	. "github.com/raflymhd101/ProxyAPI/internal/constant"
	"github.com/raflymhd101/ProxyAPI/internal/interfaces"
	"github.com/raflymhd101/ProxyAPI/internal/translator/translator"
	sdktranslator "github.com/raflymhd101/ProxyAPI/sdk/translator"
)

func init() {
	translator.Register(
		OpenaiResponse,
		Antigravity,
		nil,
		interfaces.TranslateResponse{
			Stream:    ConvertAntigravityResponseToOpenAIResponses,
			NonStream: ConvertAntigravityResponseToOpenAIResponsesNonStream,
		},
	)
	sdktranslator.RegisterRequestEnvelope(
		sdktranslator.FormatOpenAIResponse,
		sdktranslator.FormatAntigravity,
		ConvertOpenAIResponsesRequestEnvelopeToAntigravity,
	)
}
