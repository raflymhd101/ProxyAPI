package claude

import baseauth "github.com/raflymhd101/ProxyAPI/internal/auth"

// ErrClaudeRefreshDeferred indicates Claude OAuth renewal should be deferred and retried later.
var ErrClaudeRefreshDeferred = baseauth.ErrRefreshDeferred
