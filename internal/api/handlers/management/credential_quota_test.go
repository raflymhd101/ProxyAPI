package management

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type mockQuotaProvider struct {
	identifier string
	supported  []string
	fetchFn    func(context.Context, pluginapi.QuotaFetchRequest) (pluginapi.QuotaFetchResponse, error)
	resetFn    func(context.Context, pluginapi.QuotaResetRequest) (pluginapi.QuotaResetResponse, error)
}

func (m *mockQuotaProvider) Identifier() string {
	return m.identifier
}

func (m *mockQuotaProvider) DescribeQuota(ctx context.Context, req pluginapi.QuotaDescribeRequest) (pluginapi.QuotaDescribeResponse, error) {
	supported := m.supported
	if supported == nil {
		supported = []string{m.identifier}
	}
	return pluginapi.QuotaDescribeResponse{
		SupportedProviders: supported,
		DisplayName:        "Mock Quota " + m.identifier,
		SupportsReset:      true,
	}, nil
}

func (m *mockQuotaProvider) FetchQuota(ctx context.Context, req pluginapi.QuotaFetchRequest) (pluginapi.QuotaFetchResponse, error) {
	if m.fetchFn != nil {
		return m.fetchFn(ctx, req)
	}
	return pluginapi.QuotaFetchResponse{
		Subscription: &pluginapi.QuotaSubscription{
			Plan:     "Pro",
			TierName: "Tier Pro",
			TierID:   "pro-tier",
		},
		ServerTimeOffsetMs: 42,
		Summary: []pluginapi.QuotaMetric{
			{Key: "credits_used", Label: "Credits used", Value: 1740.28, Unit: "credits"},
		},
		Groups: []pluginapi.QuotaGroup{
			{
				DisplayName: "Standard Limits",
				Buckets: []pluginapi.QuotaBucket{
					{
						Window:            "rolling",
						RemainingFraction: 0.9,
						ResetTime:         "2026-09-13T12:00:00Z",
						Description:       "90% remaining",
					},
				},
			},
		},
	}, nil
}

func (m *mockQuotaProvider) ResetQuota(ctx context.Context, req pluginapi.QuotaResetRequest) (pluginapi.QuotaResetResponse, error) {
	if m.resetFn != nil {
		return m.resetFn(ctx, req)
	}
	return pluginapi.QuotaResetResponse{
		Success: true,
		Message: "credits reset successfully",
	}, nil
}

func TestFetchCredentialQuota_DeclarativeProbe(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if authHdr := r.Header.Get("Authorization"); authHdr != "Bearer secret-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Date", time.Now().UTC().Format(http.TimeFormat))
		_, _ = w.Write([]byte(`{
			"subscription": {"plan": "ProbePro"},
			"groups": [
				{
					"displayName": "API Limits",
					"buckets": [
						{"window": "monthly", "remainingFraction": 0.65, "resetTime": "2026-10-01T00:00:00Z"}
					]
				}
			]
		}`))
	}))
	defer upstream.Close()

	manager := coreauth.NewManager(nil, nil, nil)
	auth := &coreauth.Auth{
		ID:       "probe-auth",
		FileName: "probe.json",
		Provider: "probe-provider",
		Metadata: map[string]any{
			"token": "secret-token",
			"quota_probe": map[string]any{
				"url":    upstream.URL + "/usage",
				"method": "GET",
				"header": map[string]any{
					"Authorization": "Bearer $TOKEN$",
				},
			},
		},
	}
	authIndex := auth.EnsureIndex()
	_, _ = manager.Register(context.Background(), auth)

	h := NewHandlerWithoutConfigFilePath(&config.Config{AuthDir: t.TempDir()}, manager)

	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v0/management/quota/fetch", strings.NewReader(`{"auth_index":"`+authIndex+`"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	h.FetchCredentialQuota(ctx)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var quotaResp pluginapi.QuotaFetchResponse
	if errUnmarshal := json.Unmarshal(rec.Body.Bytes(), &quotaResp); errUnmarshal != nil {
		t.Fatalf("failed to decode response: %v", errUnmarshal)
	}
	if quotaResp.Subscription == nil || quotaResp.Subscription.Plan != "ProbePro" {
		t.Fatalf("unexpected probe subscription: %+v", quotaResp.Subscription)
	}
	if len(quotaResp.Groups) != 1 || quotaResp.Groups[0].Buckets[0].RemainingFraction != 0.65 {
		t.Fatalf("unexpected probe groups: %+v", quotaResp.Groups)
	}
}

func TestFetchCredentialQuota_DeclarativeProbeSummaryOnly(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"summary":[{"key":"balance","label":"Balance","value":42,"unit":"credits"}]}`))
	}))
	defer upstream.Close()

	manager := coreauth.NewManager(nil, nil, nil)
	auth := &coreauth.Auth{
		ID:       "probe-summary-auth",
		FileName: "probe-summary.json",
		Provider: "probe-summary",
		Metadata: map[string]any{"quota_probe": map[string]any{"url": upstream.URL, "method": "GET"}},
	}
	authIndex := auth.EnsureIndex()
	_, _ = manager.Register(context.Background(), auth)

	h := NewHandlerWithoutConfigFilePath(&config.Config{AuthDir: t.TempDir()}, manager)
	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v0/management/quota/fetch", strings.NewReader(`{"auth_index":"`+authIndex+`"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	h.FetchCredentialQuota(ctx)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var quotaResp pluginapi.QuotaFetchResponse
	if errUnmarshal := json.Unmarshal(rec.Body.Bytes(), &quotaResp); errUnmarshal != nil {
		t.Fatalf("failed to decode response: %v", errUnmarshal)
	}
	if len(quotaResp.Summary) != 1 || quotaResp.Summary[0].Key != "balance" || quotaResp.Summary[0].Value != 42 {
		t.Fatalf("unexpected summary: %+v", quotaResp.Summary)
	}
}

func TestFilterUsableQuotaSummaryRequiresStringIdentifiers(t *testing.T) {
	summary := filterUsableQuotaSummary([]byte(`{"summary":[{"key":123,"label":true,"value":1},{"key":"balance","label":"Balance","value":0}]}`))
	if len(summary) != 1 || summary[0].Key != "balance" || summary[0].Value != 0 {
		t.Fatalf("summary = %#v", summary)
	}
}

func TestExecuteQuotaProbeStripsSummaryKeyCaseInsensitively(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"subscription":{"plan":"ProbePro"},"Summary":"usage text"}`))
	}))
	defer upstream.Close()

	h := NewHandlerWithoutConfigFilePath(&config.Config{AuthDir: t.TempDir()}, nil)
	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/probe", nil)

	quotaResp, handled, errProbe := h.executeQuotaProbe(ctx, &coreauth.Auth{}, map[string]any{
		"url": upstream.URL,
	})
	if !handled || errProbe != nil {
		t.Fatalf("executeQuotaProbe() handled=%v err=%v", handled, errProbe)
	}
	if quotaResp.Subscription == nil || quotaResp.Subscription.Plan != "ProbePro" {
		t.Fatalf("unexpected response: %+v", quotaResp)
	}
}

func TestMapProbeResponseAcceptsSummaryOnly(t *testing.T) {
	resp, err := mapProbeResponse([]byte(`{"summary":[{"key":"balance","label":"Balance","value":42}]}`), map[string]any{"plan": "missing.plan"})
	if err != nil {
		t.Fatalf("mapProbeResponse() error = %v", err)
	}
	if len(resp.Summary) != 1 || resp.Summary[0].Key != "balance" || resp.Summary[0].Value != 42 {
		t.Fatalf("summary = %#v", resp.Summary)
	}
}

func TestFilterUsableQuotaSummaryRequiresValidCurrencyCode(t *testing.T) {
	summary := filterUsableQuotaSummary([]byte(`{"summary":[
		{"key":"invalid","label":"Invalid","value":1,"format":"currency","currency":"US"},
		{"key":"valid","label":"Valid","value":2,"format":"currency","currency":"USD"}
	]}`))
	if len(summary) != 2 {
		t.Fatalf("summary = %#v", summary)
	}
	if summary[0].Format != "" || summary[0].Currency != "" {
		t.Fatalf("invalid currency metadata = %#v", summary[0])
	}
	if summary[1].Format != "currency" || summary[1].Currency != "USD" {
		t.Fatalf("valid currency metadata = %#v", summary[1])
	}
}

func TestFilterUsableQuotaSummaryOmitsNonStringOptionalMetadata(t *testing.T) {
	summary := filterUsableQuotaSummary([]byte(`{"summary":[{"key":"balance","label":"Balance","value":42,"unit":123,"format":true,"currency":["USD"]}]}`))
	if len(summary) != 1 {
		t.Fatalf("summary = %#v", summary)
	}
	if summary[0].Unit != "" || summary[0].Format != "" || summary[0].Currency != "" {
		t.Fatalf("summary metadata = %#v", summary[0])
	}
}

func TestFetchCredentialQuota_DeclarativeProbeSummaryWithoutValueReturnsError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"summary":[{"key":"balance","label":"Balance"}]}`))
	}))
	defer upstream.Close()

	manager := coreauth.NewManager(nil, nil, nil)
	auth := &coreauth.Auth{
		ID:       "probe-summary-without-value-auth",
		FileName: "probe-summary-without-value.json",
		Provider: "probe-summary",
		Metadata: map[string]any{"quota_probe": map[string]any{"url": upstream.URL, "method": "GET"}},
	}
	authIndex := auth.EnsureIndex()
	_, _ = manager.Register(context.Background(), auth)

	h := NewHandlerWithoutConfigFilePath(&config.Config{AuthDir: t.TempDir()}, manager)
	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v0/management/quota/fetch", strings.NewReader(`{"auth_index":"`+authIndex+`"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	h.FetchCredentialQuota(ctx)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected status 502, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestFetchCredentialQuota_DeclarativeProbeIgnoresMalformedOptionalSummary(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"subscription":{"plan":"ProbePro"},"summary":"usage text"}`))
	}))
	defer upstream.Close()

	manager := coreauth.NewManager(nil, nil, nil)
	auth := &coreauth.Auth{
		ID:       "probe-malformed-summary-auth",
		FileName: "probe-malformed-summary.json",
		Provider: "probe-summary",
		Metadata: map[string]any{"quota_probe": map[string]any{"url": upstream.URL, "method": "GET"}},
	}
	authIndex := auth.EnsureIndex()
	_, _ = manager.Register(context.Background(), auth)

	h := NewHandlerWithoutConfigFilePath(&config.Config{AuthDir: t.TempDir()}, manager)
	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v0/management/quota/fetch", strings.NewReader(`{"auth_index":"`+authIndex+`"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	h.FetchCredentialQuota(ctx)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var quotaResp pluginapi.QuotaFetchResponse
	if errUnmarshal := json.Unmarshal(rec.Body.Bytes(), &quotaResp); errUnmarshal != nil {
		t.Fatalf("failed to decode response: %v", errUnmarshal)
	}
	if quotaResp.Subscription == nil || quotaResp.Subscription.Plan != "ProbePro" || len(quotaResp.Summary) != 0 {
		t.Fatalf("unexpected response: %+v", quotaResp)
	}
}

func TestFetchCredentialQuota_DeclarativeProbeWithMapping(t *testing.T) {
	futureServerTime := time.Now().Add(5 * time.Minute).UTC().Truncate(time.Second)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Date", futureServerTime.Format(http.TimeFormat))
		// Upstream returns raw non-normalized billing format
		_, _ = w.Write([]byte(`{
			"user": {"tier": "Enterprise"},
			"Summary": [{"key": "credits_used", "label": "Credits used", "value": 40}],
			"packages": [
				{
					"period": "monthly",
					"used": 40,
					"total": 200,
					"remain": 160,
					"expires": "2026-10-15T00:00:00Z"
				}
			]
		}`))
	}))
	defer upstream.Close()

	manager := coreauth.NewManager(nil, nil, nil)
	auth := &coreauth.Auth{
		ID:       "probe-mapping-auth",
		FileName: "probe-mapping.json",
		Provider: "probe-mapping",
		Metadata: map[string]any{
			"quota_probe": map[string]any{
				"url":    upstream.URL + "/billing",
				"method": "GET",
				"mapping": map[string]any{
					"plan": "user.tier",
					"groups": []any{
						map[string]any{
							"display_name":         "Resource Packages",
							"buckets_path":         "packages",
							"window_key":           "period",
							"remaining_amount_key": "remain",
							"total_amount_key":     "total",
							"reset_time_key":       "expires",
						},
					},
				},
			},
		},
	}
	authIndex := auth.EnsureIndex()
	_, _ = manager.Register(context.Background(), auth)

	h := NewHandlerWithoutConfigFilePath(&config.Config{AuthDir: t.TempDir()}, manager)

	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v0/management/quota/fetch", strings.NewReader(`{"auth_index":"`+authIndex+`"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	h.FetchCredentialQuota(ctx)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var quotaResp pluginapi.QuotaFetchResponse
	if errUnmarshal := json.Unmarshal(rec.Body.Bytes(), &quotaResp); errUnmarshal != nil {
		t.Fatalf("failed to decode response: %v", errUnmarshal)
	}
	if quotaResp.Subscription == nil || quotaResp.Subscription.Plan != "Enterprise" {
		t.Fatalf("unexpected plan: %+v", quotaResp.Subscription)
	}
	if len(quotaResp.Summary) != 1 || quotaResp.Summary[0].Key != "credits_used" || quotaResp.Summary[0].Value != 40 {
		t.Fatalf("unexpected summary: %+v", quotaResp.Summary)
	}
	if len(quotaResp.Groups) != 1 || len(quotaResp.Groups[0].Buckets) != 1 {
		t.Fatalf("unexpected groups: %+v", quotaResp.Groups)
	}
	bucket := quotaResp.Groups[0].Buckets[0]
	if bucket.Window != "monthly" || bucket.ResetTime != "2026-10-15T00:00:00Z" {
		t.Fatalf("unexpected bucket: %+v", bucket)
	}
	// 160 / 200 = 0.8
	if bucket.RemainingFraction != 0.8 {
		t.Fatalf("expected remaining fraction 0.8, got %f", bucket.RemainingFraction)
	}
	// Verify serverTimeOffsetMs is positive since server clock is in the future
	if quotaResp.ServerTimeOffsetMs <= 0 {
		t.Fatalf("expected positive serverTimeOffsetMs for future server clock, got %d", quotaResp.ServerTimeOffsetMs)
	}
}

func TestFetchCredentialQuota_DeclarativeProbeInvalidReturnsError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("random unmapped text"))
	}))
	defer upstream.Close()

	manager := coreauth.NewManager(nil, nil, nil)
	auth := &coreauth.Auth{
		ID:       "probe-invalid-auth",
		FileName: "probe-invalid.json",
		Provider: "probe-invalid",
		Metadata: map[string]any{
			"quota_probe": map[string]any{
				"url":    upstream.URL + "/invalid",
				"method": "GET",
			},
		},
	}
	authIndex := auth.EnsureIndex()
	_, _ = manager.Register(context.Background(), auth)

	h := NewHandlerWithoutConfigFilePath(&config.Config{AuthDir: t.TempDir()}, manager)

	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v0/management/quota/fetch", strings.NewReader(`{"auth_index":"`+authIndex+`"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	h.FetchCredentialQuota(ctx)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected status 502 Bad Gateway for unmapped invalid probe response, got %d", rec.Code)
	}
}

func TestFetchCredentialQuota_DeclarativeProbeMissingPathReturnsError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Empty JSON object, missing all declared paths
		_, _ = w.Write([]byte(`{}`))
	}))
	defer upstream.Close()

	manager := coreauth.NewManager(nil, nil, nil)
	auth := &coreauth.Auth{
		ID:       "probe-missing-path-auth",
		FileName: "probe-missing.json",
		Provider: "probe-missing",
		Metadata: map[string]any{
			"quota_probe": map[string]any{
				"url":    upstream.URL + "/empty",
				"method": "GET",
				"mapping": map[string]any{
					"plan": "missing.plan.path",
					"groups": []any{
						map[string]any{
							"display_name": "Monthly",
							"buckets": []any{
								map[string]any{
									"remaining_fraction": "missing.fraction.path",
								},
							},
						},
					},
				},
			},
		},
	}
	authIndex := auth.EnsureIndex()
	_, _ = manager.Register(context.Background(), auth)

	h := NewHandlerWithoutConfigFilePath(&config.Config{AuthDir: t.TempDir()}, manager)

	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v0/management/quota/fetch", strings.NewReader(`{"auth_index":"`+authIndex+`"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	h.FetchCredentialQuota(ctx)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected status 502 Bad Gateway when mapping paths are missing, got %d", rec.Code)
	}
}

func TestFetchCredentialQuota_DeclarativeProbeNonJSONWithMappingReturnsError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html>502 Gateway Timeout</html>`))
	}))
	defer upstream.Close()

	manager := coreauth.NewManager(nil, nil, nil)
	auth := &coreauth.Auth{
		ID:       "probe-nonjson-auth",
		FileName: "probe-nonjson.json",
		Provider: "probe-nonjson",
		Metadata: map[string]any{
			"quota_probe": map[string]any{
				"url":    upstream.URL + "/html",
				"method": "GET",
				"mapping": map[string]any{
					"plan": "user.plan",
				},
			},
		},
	}
	authIndex := auth.EnsureIndex()
	_, _ = manager.Register(context.Background(), auth)

	h := NewHandlerWithoutConfigFilePath(&config.Config{AuthDir: t.TempDir()}, manager)

	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v0/management/quota/fetch", strings.NewReader(`{"auth_index":"`+authIndex+`"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	h.FetchCredentialQuota(ctx)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected status 502 Bad Gateway for non-JSON upstream with mapping, got %d", rec.Code)
	}
}

func TestFetchCredentialQuota_MalformedNormalizedGroupsReturnsError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Malformed normalized shape with empty group and no buckets or plan
		_, _ = w.Write([]byte(`{"groups": [{}]}`))
	}))
	defer upstream.Close()

	manager := coreauth.NewManager(nil, nil, nil)
	auth := &coreauth.Auth{
		ID:       "probe-malformed-auth",
		FileName: "probe-malformed.json",
		Provider: "probe-malformed",
		Metadata: map[string]any{
			"quota_probe": map[string]any{
				"url":    upstream.URL + "/malformed",
				"method": "GET",
			},
		},
	}
	authIndex := auth.EnsureIndex()
	_, _ = manager.Register(context.Background(), auth)

	h := NewHandlerWithoutConfigFilePath(&config.Config{AuthDir: t.TempDir()}, manager)

	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v0/management/quota/fetch", strings.NewReader(`{"auth_index":"`+authIndex+`"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	h.FetchCredentialQuota(ctx)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected status 502 Bad Gateway for malformed normalized groups, got %d", rec.Code)
	}
}

func TestFetchCredentialQuota_NonNumericFractionReturnsError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Non-numeric string value for fraction
		_, _ = w.Write([]byte(`{
			"quota": {
				"remaining": "unknown",
				"total": "unlimited"
			}
		}`))
	}))
	defer upstream.Close()

	manager := coreauth.NewManager(nil, nil, nil)
	auth := &coreauth.Auth{
		ID:       "probe-nonnumeric-auth",
		FileName: "probe-nonnumeric.json",
		Provider: "probe-nonnumeric",
		Metadata: map[string]any{
			"quota_probe": map[string]any{
				"url":    upstream.URL + "/usage",
				"method": "GET",
				"mapping": map[string]any{
					"groups": []any{
						map[string]any{
							"display_name": "API Limits",
							"buckets": []any{
								map[string]any{
									"remaining_fraction": "quota.remaining",
								},
							},
						},
					},
				},
			},
		},
	}
	authIndex := auth.EnsureIndex()
	_, _ = manager.Register(context.Background(), auth)

	h := NewHandlerWithoutConfigFilePath(&config.Config{AuthDir: t.TempDir()}, manager)

	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v0/management/quota/fetch", strings.NewReader(`{"auth_index":"`+authIndex+`"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	h.FetchCredentialQuota(ctx)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected status 502 Bad Gateway for non-numeric fraction string, got %d", rec.Code)
	}
}

func TestFetchCredentialQuota_EmptyBucketsNormalizedReturnsError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Malformed normalized shape with group containing an empty bucket object
		_, _ = w.Write([]byte(`{"groups":[{"buckets":[{}]}]}`))
	}))
	defer upstream.Close()

	manager := coreauth.NewManager(nil, nil, nil)
	auth := &coreauth.Auth{
		ID:       "probe-empty-bucket-auth",
		FileName: "probe-empty-bucket.json",
		Provider: "probe-empty-bucket",
		Metadata: map[string]any{
			"quota_probe": map[string]any{
				"url":    upstream.URL + "/empty-bucket",
				"method": "GET",
			},
		},
	}
	authIndex := auth.EnsureIndex()
	_, _ = manager.Register(context.Background(), auth)

	h := NewHandlerWithoutConfigFilePath(&config.Config{AuthDir: t.TempDir()}, manager)

	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v0/management/quota/fetch", strings.NewReader(`{"auth_index":"`+authIndex+`"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	h.FetchCredentialQuota(ctx)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected status 502 Bad Gateway for empty bucket normalized groups, got %d", rec.Code)
	}
}

func TestFetchCredentialQuota_LegitimateZeroQuotaAccepted(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Legitimate exhausted quota with remainingFraction: 0
		_, _ = w.Write([]byte(`{"groups":[{"displayName":"Daily","buckets":[{"window":"daily","remainingFraction":0}]}]}`))
	}))
	defer upstream.Close()

	manager := coreauth.NewManager(nil, nil, nil)
	auth := &coreauth.Auth{
		ID:       "probe-zero-quota-auth",
		FileName: "probe-zero.json",
		Provider: "probe-zero",
		Metadata: map[string]any{
			"quota_probe": map[string]any{
				"url":    upstream.URL + "/zero-quota",
				"method": "GET",
			},
		},
	}
	authIndex := auth.EnsureIndex()
	_, _ = manager.Register(context.Background(), auth)

	h := NewHandlerWithoutConfigFilePath(&config.Config{AuthDir: t.TempDir()}, manager)

	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v0/management/quota/fetch", strings.NewReader(`{"auth_index":"`+authIndex+`"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	h.FetchCredentialQuota(ctx)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 for legitimate zero remaining fraction, got %d: %s", rec.Code, rec.Body.String())
	}
	var quotaResp pluginapi.QuotaFetchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &quotaResp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if len(quotaResp.Groups) != 1 || len(quotaResp.Groups[0].Buckets) != 1 || quotaResp.Groups[0].Buckets[0].RemainingFraction != 0 {
		t.Fatalf("unexpected quota groups: %+v", quotaResp.Groups)
	}
}

func TestFetchCredentialQuota_WindowOnlyBucketReturnsError(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Bucket has window label but completely lacks remaining fraction or amount
		_, _ = w.Write([]byte(`{"groups":[{"displayName":"Weekly","buckets":[{"window":"weekly"}]}]}`))
	}))
	defer upstream.Close()

	manager := coreauth.NewManager(nil, nil, nil)
	auth := &coreauth.Auth{
		ID:       "probe-window-only-auth",
		FileName: "probe-window.json",
		Provider: "probe-window",
		Metadata: map[string]any{
			"quota_probe": map[string]any{
				"url":    upstream.URL + "/window-only",
				"method": "GET",
			},
		},
	}
	authIndex := auth.EnsureIndex()
	_, _ = manager.Register(context.Background(), auth)

	h := NewHandlerWithoutConfigFilePath(&config.Config{AuthDir: t.TempDir()}, manager)

	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v0/management/quota/fetch", strings.NewReader(`{"auth_index":"`+authIndex+`"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	h.FetchCredentialQuota(ctx)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected status 502 Bad Gateway for bucket without remaining fraction, got %d", rec.Code)
	}
}

func TestFetchCredentialQuota_MixedValidAndInvalidBuckets(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Mixed valid bucket and invalid bucket without remaining fraction
		_, _ = w.Write([]byte(`{"groups":[{"displayName":"Limits","buckets":[
			{"window":"daily","remainingFraction":0.8,"description":"valid"},
			{"window":"weekly","description":"missing fraction"}
		]}]}`))
	}))
	defer upstream.Close()

	manager := coreauth.NewManager(nil, nil, nil)
	auth := &coreauth.Auth{
		ID:       "probe-mixed-auth",
		FileName: "probe-mixed.json",
		Provider: "probe-mixed",
		Metadata: map[string]any{
			"quota_probe": map[string]any{
				"url":    upstream.URL + "/mixed",
				"method": "GET",
			},
		},
	}
	authIndex := auth.EnsureIndex()
	_, _ = manager.Register(context.Background(), auth)

	h := NewHandlerWithoutConfigFilePath(&config.Config{AuthDir: t.TempDir()}, manager)

	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v0/management/quota/fetch", strings.NewReader(`{"auth_index":"`+authIndex+`"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	h.FetchCredentialQuota(ctx)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 for response with at least one valid bucket, got %d: %s", rec.Code, rec.Body.String())
	}
	var quotaResp pluginapi.QuotaFetchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &quotaResp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if len(quotaResp.Groups) != 1 {
		t.Fatalf("expected 1 group, got %d", len(quotaResp.Groups))
	}
	// Crucial: The invalid second bucket must be filtered out, leaving exactly 1 bucket
	if len(quotaResp.Groups[0].Buckets) != 1 {
		t.Fatalf("expected invalid bucket to be filtered out, got %d buckets: %+v", len(quotaResp.Groups[0].Buckets), quotaResp.Groups[0].Buckets)
	}
	if quotaResp.Groups[0].Buckets[0].Window != "daily" || quotaResp.Groups[0].Buckets[0].RemainingFraction != 0.8 {
		t.Fatalf("unexpected remaining valid bucket: %+v", quotaResp.Groups[0].Buckets[0])
	}
}

func TestFetchCredentialQuota_MissingTokenDoesNotHitUpstream(t *testing.T) {
	var upstreamHit bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHit = true
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"subscription":{"plan":"Fake"}}`))
	}))
	defer upstream.Close()

	manager := coreauth.NewManager(nil, nil, nil)
	// Auth with NO token/api_key
	auth := &coreauth.Auth{
		ID:       "probe-no-token-auth",
		FileName: "probe-no-token.json",
		Provider: "probe-no-token",
		Metadata: map[string]any{
			"quota_probe": map[string]any{
				"url":    upstream.URL + "/usage",
				"method": "GET",
				"header": map[string]any{
					"Authorization": "Bearer $TOKEN$",
				},
			},
		},
	}
	authIndex := auth.EnsureIndex()
	_, _ = manager.Register(context.Background(), auth)

	h := NewHandlerWithoutConfigFilePath(&config.Config{AuthDir: t.TempDir()}, manager)

	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v0/management/quota/fetch", strings.NewReader(`{"auth_index":"`+authIndex+`"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	h.FetchCredentialQuota(ctx)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected status 502 Bad Gateway when token is missing, got %d", rec.Code)
	}
	// Upstream must NEVER be contacted
	if upstreamHit {
		t.Fatal("upstream server must NOT be contacted when template requires token but token is missing")
	}
}
