package api

import (
	_ "embed"
	"strings"

	"github.com/MoeForge/moego/base64"
	"github.com/MoeForge/moego/regexp"
)

// panelBrandName replaces the upstream product name in the served management panel.
const panelBrandName = "ProxyAPI"

//go:embed assets/gopher.png
var panelLogoPNG []byte

// panelLogoDataURI is the gopher logo (Gopher by Renée French, CC BY 4.0) inlined for the panel.
var panelLogoDataURI = "data:image/png;base64," + base64.StdEncoding.EncodeToString(panelLogoPNG)

var (
	// Upstream embeds its logo as JPEG data URIs; the panel has no other inline JPEGs.
	panelUpstreamLogoPattern = regexp.MustCompile(`data:image/jpeg;base64,[A-Za-z0-9+/=]+`)
	panelFaviconPattern      = regexp.MustCompile(`<link rel="icon"[^>]*>`)
	// Longest name first so the full title is not left half-replaced.
	panelNameReplacer = strings.NewReplacer(
		"CLI Proxy API Management Center", panelBrandName,
		"CLI Proxy API", panelBrandName,
		"CPAMC", panelBrandName,
	)
)

// panelThemeSnippet overrides upstream theme variables; doubled :root beats upstream specificity.
// Upstream themes: default light ("Wool Paper"), data-theme=white ("Pure White"), data-theme=dark.
const panelThemeSnippet = `<style>` +
	`:root:root:not([data-theme=dark]):not([data-theme=white]){--bg-primary:#f7fafc;--bg-secondary:#eef3f7;--bg-tertiary:#e4ecf2;--bg-hover:#dbe5ec;--bg-quinary:#f2f6f9;--sidebar-bg:#e6eef4;--floating-surface:#fff;` +
	`--text-primary:#0f1b24;--text-secondary:#42525e;--text-tertiary:#5f6e79;--text-quaternary:#97a4ad;` +
	`--border-color:#d8e2e9;--border-primary:#c3d1db;--border-hover:#a9bccb;` +
	`--primary-color:#007D9C;--primary-hover:#006a85;--primary-active:#00566c;--primary-contrast:#fff}` +
	// Pure White keeps upstream white surfaces and only takes the brand accent.
	`:root:root[data-theme=white]{--primary-color:#007D9C;--primary-hover:#006a85;--primary-active:#00566c;--primary-contrast:#fff}` +
	`:root:root[data-theme=dark]{--bg-primary:#0f1720;--bg-secondary:#0b1219;--bg-tertiary:#16212c;--bg-hover:#1d2a36;--bg-quinary:#0d141b;--sidebar-bg:#081017;--floating-surface:#16212c;` +
	`--text-primary:#e8f1f6;--text-secondary:#a9bac6;--text-tertiary:#7f919e;--text-quaternary:#51616d;` +
	`--border-color:#1f2c38;--border-primary:#2b3b49;--border-hover:#3b4e5e;` +
	`--primary-color:#5DC9E2;--primary-hover:#7fd5ea;--primary-active:#a3e2f0;--primary-solid:#007D9C;--primary-solid-hover:#0091b4;--primary-contrast:#f2fbfd}` +
	// The login page scopes its own --login-* palette on its container and language dropdown.
	`:root:root:not([data-theme=dark]) [class*="LoginPage-module__container"],:root:root:not([data-theme=dark]) [class*="LoginPage-module__languageDropdown"]{--login-dot-color:#007D9C;--login-title:#0f1b24;--login-text:#0f1b24;` +
	`--login-focus-border:#007D9C;--login-submit-bg:#007D9C;--login-submit-hover:#006a85;--login-submit-fg:#fff;--login-loader-bar:#007D9C;` +
	`--primary-color:#007D9C;--primary-hover:#006a85;--primary-active:#00566c;--primary-contrast:#fff}` +
	`:root:root:not([data-theme=dark]):not([data-theme=white]) [class*="LoginPage-module__container"]{--login-bg:#f7fafc}` +
	`:root:root[data-theme=dark] [class*="LoginPage-module__container"],:root:root[data-theme=dark] [class*="LoginPage-module__languageDropdown"]{--login-bg:#0f1720;--login-dot-color:#5DC9E2;--login-title:#e8f1f6;--login-text:#e8f1f6;` +
	`--login-focus-border:#5DC9E2;--login-submit-bg:#5DC9E2;--login-submit-hover:#7fd5ea;--login-submit-fg:#0b1219;--login-loader-bar:#5DC9E2;--login-dropdown-bg:#16212c;` +
	`--bg-primary:#16212c;--primary-color:#5DC9E2;--primary-hover:#7fd5ea;--primary-active:#a3e2f0;--primary-contrast:#0b1219}` +
	`::selection{background:#00ADD833}` +
	`</style>`

// brandManagementPanel rebrands the upstream panel bundle at serve time so panel auto-updates keep the branding.
func brandManagementPanel(html string) string {
	html = panelUpstreamLogoPattern.ReplaceAllLiteralString(html, panelLogoDataURI)
	html = panelFaviconPattern.ReplaceAllLiteralString(html, `<link rel="icon" type="image/png" href="`+panelLogoDataURI+`">`)
	html = panelNameReplacer.Replace(html)
	if i := strings.Index(html, "</head>"); i >= 0 {
		html = html[:i] + panelThemeSnippet + html[i:]
	}
	return html
}
