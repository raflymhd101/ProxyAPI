package executor

import (
	"context"
	"net/http"

	"github.com/raflymhd101/ProxyAPI/internal/runtime/executor/helps"
	sdkauth "github.com/raflymhd101/ProxyAPI/sdk/auth"
	cliproxyauth "github.com/raflymhd101/ProxyAPI/sdk/cliproxy/auth"
	log "github.com/sirupsen/logrus"
)

// Refresh refreshes xAI OAuth credentials using the stored refresh token.
func (e *XAIExecutor) Refresh(ctx context.Context, auth *cliproxyauth.Auth) (*cliproxyauth.Auth, error) {
	log.Debugf("xai executor: refresh called")
	if refreshed, handled, err := helps.RefreshAuthViaHome(ctx, e.cfg, auth); handled {
		return refreshed, err
	}
	if auth == nil {
		return nil, statusErr{code: http.StatusInternalServerError, msg: "xai executor: auth is nil"}
	}
	return sdkauth.RefreshXAI(ctx, e.cfg, auth, nil)
}
