package auth

import (
	"context"
	"fmt"
	"testing"

	internalconfig "github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executionregistry"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

func TestHomeContinuityRequiresCapabilityAndSkipsUpstreamWebsocket(t *testing.T) {
	for _, protocol := range []int{0, 1} {
		for _, websocket := range []bool{false, true} {
			t.Run(fmt.Sprintf("protocol=%d/websocket=%t", protocol, websocket), func(t *testing.T) {
				manager := NewManager(nil, nil, nil)
				manager.SetConfig(&internalconfig.Config{Home: internalconfig.HomeConfig{Enabled: true}})
				manager.PublishHomeDispatch(&homeContinuityDispatcher{protocol: protocol}, executionregistry.New(), 1)
				ctx := context.Context(t.Context())
				if websocket {
					ctx = cliproxyexecutor.WithRequiredUpstreamWebsocket(ctx)
				}
				_, supported := manager.canRunCodexContinuity(ctx, []string{"codex"})
				if supported != (protocol == 1 && !websocket) {
					t.Fatalf("supported=%t", supported)
				}
			})
		}
	}
}
