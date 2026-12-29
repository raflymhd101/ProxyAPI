package responses

import (
	. "github.com/raflymhd101/ProxyAPI/internal/constant"
	"github.com/raflymhd101/ProxyAPI/internal/interfaces"
	"github.com/raflymhd101/ProxyAPI/internal/translator/translator"
)

func init() {
	translator.Register(
		OpenaiResponse,
		Gemini,
		ConvertOpenAIResponsesRequestToGemini,
		interfaces.TranslateResponse{
			Stream:    ConvertGeminiResponseToOpenAIResponses,
			NonStream: ConvertGeminiResponseToOpenAIResponsesNonStream,
		},
	)
}
