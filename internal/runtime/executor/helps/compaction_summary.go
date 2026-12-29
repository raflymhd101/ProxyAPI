package helps

import (
	"github.com/MoeForge/moego/ojson"
)

// PrepareCompactionSummaryPayload builds the built-in summary request payload.
func PrepareCompactionSummaryPayload(sourcePayload []byte, baseModel string, publicMode bool) ([]byte, error) {
	if publicMode {
		return PrepareAntigravityPublicCompactionSummaryPayloadWithPrompt(sourcePayload, baseModel, ""), nil
	}
	doc := ojson.NewDoc(sourcePayload)
	// A tool-free summary cannot inherit the client's clock-dependent mode.
	if doc.Get(sdkPersistentPath).Exists() {
		if err := removeSDKPersistentSetting(doc, ""); err != nil {
			return nil, err
		}
	}
	PrepareAntigravityCompactionSummaryPayloadDocWithPrompt(doc, baseModel, "")
	return doc.Bytes(), nil
}
