package claude

import (
	. "github.com/raflymhd101/ProxyAPI/internal/constant"
	"github.com/raflymhd101/ProxyAPI/internal/interfaces"
	"github.com/raflymhd101/ProxyAPI/internal/translator/translator"
)

func init() {
	translator.Register(
		Claude,
		Interactions,
		ConvertClaudeRequestToInteractions,
		interfaces.TranslateResponse{
			Stream:     ConvertInteractionsResponseToClaude,
			NonStream:  ConvertInteractionsResponseToClaudeNonStream,
			TokenCount: ClaudeTokenCount,
		},
	)
}
