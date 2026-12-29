package api

import (
	"strings"
	"testing"
)

// Catches: the upstream logo, favicon or product name leaking through to the served panel.
func TestBrandManagementPanelReplacesLogoAndName(t *testing.T) {
	in := `<head><link rel="icon" type="image/svg+xml" href="data:image/svg+xml,%3Csvg%3E"></head>` +
		`<title>CLI Proxy API Management Center</title><img src="data:image/jpeg;base64,AAAA+/=="><i>CPAMC</i><b>Please upgrade CLI Proxy API</b>`
	out := brandManagementPanel(in)

	if got := strings.Count(out, panelLogoDataURI); got < 2 {
		t.Fatalf("logo data URI count = %d, want >= 2 (img + favicon)", got)
	}
	for _, want := range []string{"<title>ProxyAPI</title>", "Please upgrade ProxyAPI", "<i>ProxyAPI</i>"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q", want)
		}
	}
	for _, gone := range []string{"data:image/jpeg;base64", "image/svg+xml", "CLI Proxy API", "CPAMC"} {
		if strings.Contains(out, gone) {
			t.Errorf("output still contains %q", gone)
		}
	}
}

// Catches: theme overrides missing, or injected in the wrong place / more than once.
func TestBrandManagementPanelInjectsThemeBeforeHead(t *testing.T) {
	out := brandManagementPanel("<html><head><title>x</title></head><body></body></html>")

	if got := strings.Count(out, "</head>"); got != 1 {
		t.Fatalf("</head> count = %d, want 1", got)
	}
	head := out[:strings.Index(out, "</head>")]
	for _, want := range []string{"--primary-color:#007D9C", "--primary-color:#5DC9E2"} {
		if !strings.Contains(head, want) {
			t.Errorf("head missing %q", want)
		}
	}
}

// Catches: content being dropped or mangled when the bundle has no head or logo.
func TestBrandManagementPanelWithoutHeadOrLogo(t *testing.T) {
	if got := brandManagementPanel("hello CLI Proxy API"); got != "hello ProxyAPI" {
		t.Fatalf("got %q, want %q", got, "hello ProxyAPI")
	}
}

// Catches: the login page keeping upstream black/white colors (it defines its own --login-* variables).
func TestBrandManagementPanelThemesLoginPage(t *testing.T) {
	out := brandManagementPanel("<head></head>")
	for _, want := range []string{"--login-submit-bg:#007D9C", "--login-submit-bg:#5DC9E2", "--login-bg:#0f1720"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q", want)
		}
	}
}

// Catches: the light palette overriding upstream's "white" and "dark" themes (the light block must exclude both).
func TestBrandManagementPanelKeepsWhiteThemeDistinct(t *testing.T) {
	out := brandManagementPanel("<head></head>")
	for _, want := range []string{
		`:root:root:not([data-theme=dark]):not([data-theme=white]){--bg-primary:#f7fafc`,
		`:root:root[data-theme=white]{--primary-color:#007D9C`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q", want)
		}
	}
}
