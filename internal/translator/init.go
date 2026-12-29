package translator

import (
	_ "github.com/raflymhd101/ProxyAPI/internal/translator/claude/gemini"
	_ "github.com/raflymhd101/ProxyAPI/internal/translator/claude/interactions"
	_ "github.com/raflymhd101/ProxyAPI/internal/translator/claude/openai/chat-completions"
	_ "github.com/raflymhd101/ProxyAPI/internal/translator/claude/openai/responses"

	_ "github.com/raflymhd101/ProxyAPI/internal/translator/codex/claude"
	_ "github.com/raflymhd101/ProxyAPI/internal/translator/codex/gemini"
	_ "github.com/raflymhd101/ProxyAPI/internal/translator/codex/interactions"
	_ "github.com/raflymhd101/ProxyAPI/internal/translator/codex/openai/chat-completions"
	_ "github.com/raflymhd101/ProxyAPI/internal/translator/codex/openai/responses"

	_ "github.com/raflymhd101/ProxyAPI/internal/translator/gemini/claude"
	_ "github.com/raflymhd101/ProxyAPI/internal/translator/gemini/gemini"
	_ "github.com/raflymhd101/ProxyAPI/internal/translator/gemini/interactions"
	_ "github.com/raflymhd101/ProxyAPI/internal/translator/gemini/openai/chat-completions"
	_ "github.com/raflymhd101/ProxyAPI/internal/translator/gemini/openai/responses"

	_ "github.com/raflymhd101/ProxyAPI/internal/translator/interactions/claude"

	_ "github.com/raflymhd101/ProxyAPI/internal/translator/openai/claude"
	_ "github.com/raflymhd101/ProxyAPI/internal/translator/openai/gemini"
	_ "github.com/raflymhd101/ProxyAPI/internal/translator/openai/interactions/chat-completions"
	_ "github.com/raflymhd101/ProxyAPI/internal/translator/openai/interactions/responses"
	_ "github.com/raflymhd101/ProxyAPI/internal/translator/openai/openai/chat-completions"
	_ "github.com/raflymhd101/ProxyAPI/internal/translator/openai/openai/responses"

	_ "github.com/raflymhd101/ProxyAPI/internal/translator/antigravity/claude"
	_ "github.com/raflymhd101/ProxyAPI/internal/translator/antigravity/gemini"
	_ "github.com/raflymhd101/ProxyAPI/internal/translator/antigravity/interactions"
	_ "github.com/raflymhd101/ProxyAPI/internal/translator/antigravity/openai/chat-completions"
	_ "github.com/raflymhd101/ProxyAPI/internal/translator/antigravity/openai/responses"
)
