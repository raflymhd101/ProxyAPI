package responses

import (
	. "github.com/raflymhd101/ProxyAPI/internal/constant"
	"github.com/raflymhd101/ProxyAPI/internal/interfaces"
	sdktranslator "github.com/raflymhd101/ProxyAPI/sdk/translator"
)

func init() {
	sdktranslator.Default().RegisterModelOnlyResponse(
		sdktranslator.FromString(OpenaiResponse),
		sdktranslator.FromString(Codex),
		ConvertOpenAIResponsesRequestToCodex,
		interfaces.TranslateResponse{
			Stream:    ConvertCodexResponseToOpenAIResponses,
			NonStream: ConvertCodexResponseToOpenAIResponsesNonStream,
		},
	)
	sdktranslator.RegisterRequestDoc(
		sdktranslator.FromString(OpenaiResponse),
		sdktranslator.FromString(Codex),
		ConvertOpenAIResponsesRequestToCodexDoc,
	)
}
