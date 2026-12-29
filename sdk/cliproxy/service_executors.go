package cliproxy

import (
	"context"
	"strconv"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/constant"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
	log "github.com/sirupsen/logrus"
)

type openAICompatibilityRegistrationCache struct {
	cfg     *config.Config
	byName  map[string]*openAICompatibilityRegistrationEntry
	byIndex map[int]*openAICompatibilityRegistrationEntry
}

type openAICompatibilityRegistrationEntry struct {
	providerKey string
	compatName  string
	baseURL     string
	models      []*ModelInfo
}

func (s *Service) newOpenAICompatibilityRegistrationCache() *openAICompatibilityRegistrationCache {
	if s == nil {
		return nil
	}
	return newOpenAICompatibilityRegistrationCacheForConfig(s.currentConfig())
}

func newOpenAICompatibilityRegistrationCacheForConfig(cfg *config.Config) *openAICompatibilityRegistrationCache {
	if cfg == nil || len(cfg.OpenAICompatibility) == 0 {
		return nil
	}

	cache := &openAICompatibilityRegistrationCache{
		cfg:     cfg,
		byName:  make(map[string]*openAICompatibilityRegistrationEntry, len(cfg.OpenAICompatibility)),
		byIndex: make(map[int]*openAICompatibilityRegistrationEntry, len(cfg.OpenAICompatibility)),
	}
	for i := range cfg.OpenAICompatibility {
		compat := &cfg.OpenAICompatibility[i]
		if compat.Disabled {
			continue
		}
		compatName := strings.TrimSpace(compat.Name)
		key := strings.ToLower(compatName)
		providerName := strings.ToLower(compatName)
		if providerName == "" {
			providerName = "openai-compatibility"
		}
		entry := &openAICompatibilityRegistrationEntry{
			providerKey: util.OpenAICompatibleProviderKey(providerName),
			compatName:  compatName,
			baseURL:     strings.TrimSpace(compat.BaseURL),
			models:      buildOpenAICompatibilityConfigModels(compat),
		}
		cache.byIndex[i] = entry
		if _, exists := cache.byName[key]; !exists {
			cache.byName[key] = entry
		}
	}
	if len(cache.byName) == 0 {
		return nil
	}
	return cache
}

func (c *openAICompatibilityRegistrationCache) lookup(auth *coreauth.Auth, compatName string) (*openAICompatibilityRegistrationEntry, bool) {
	if c == nil {
		return nil, false
	}
	if auth != nil && auth.AuthSourceKind() == coreauth.AuthSourceConfig && auth.Attributes != nil {
		if index, errIndex := strconv.Atoi(strings.TrimSpace(auth.Attributes[coreauth.AttributeConfigIndex])); errIndex == nil {
			if entry, ok := c.byIndex[index]; ok && coreauth.MatchesCatalogCompatibility(entry.compatName, entry.baseURL, compatName, auth) {
				return entry, true
			}
		}
	}
	entry, ok := c.byName[strings.ToLower(strings.TrimSpace(compatName))]
	if !ok || entry == nil {
		return nil, false
	}
	if auth != nil && auth.Attributes != nil {
		if attrBase := strings.TrimSpace(auth.Attributes["base_url"]); attrBase != "" && !coreauth.MatchesCatalogCompatibility(entry.compatName, entry.baseURL, compatName, auth) {
			return nil, false
		}
	}
	return entry, true
}

func (s *Service) ownedExecutor(provider string) (coreauth.ProviderExecutor, bool) {
	if s == nil || s.coreManager == nil {
		return nil, false
	}
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		return nil, false
	}
	if s.ownedExecutors != nil {
		if exec, ok := s.ownedExecutors[provider]; ok && exec != nil {
			if revision, okRev := s.ownedRevisions[provider]; okRev {
				if s.coreManager.ExecutorRevision(provider) != revision {
					// Published changed since the service registered this
					// executor (external overwrite or removal). The cache is
					// stale; fall back to the currently published executor.
					delete(s.ownedExecutors, provider)
					delete(s.ownedRevisions, provider)
					return s.coreManager.Executor(provider)
				}
				return exec, true
			}
			// Legacy entry without revision (not written by registerExecutor):
			// fall back to the published executor.
			delete(s.ownedExecutors, provider)
			return s.coreManager.Executor(provider)
		}
	}
	return s.coreManager.Executor(provider)
}

func (s *Service) registerExecutor(exec coreauth.ProviderExecutor) {
	if s == nil || s.coreManager == nil || exec == nil {
		return
	}
	owned := exec
	if s.executorWrapper != nil {
		if wrapped := s.executorWrapper(strings.ToLower(strings.TrimSpace(exec.Identifier())), exec); wrapped != nil {
			exec = wrapped
		}
	}
	provider := strings.ToLower(strings.TrimSpace(exec.Identifier()))
	if provider != "" {
		if s.ownedExecutors == nil {
			s.ownedExecutors = make(map[string]coreauth.ProviderExecutor)
		}
		s.ownedExecutors[provider] = owned
		if s.ownedRevisions == nil {
			s.ownedRevisions = make(map[string]uint64)
		}
	}
	revision := s.coreManager.RegisterExecutorWithRevision(exec)
	if provider != "" && revision != 0 {
		s.ownedRevisions[provider] = revision
	}
}

func (s *Service) ensureExecutorsForAuth(a *coreauth.Auth) {
	s.ensureExecutorsForAuthWithContext(context.Background(), a, false)
}

func (s *Service) ensureExecutorsForAuthWithMode(a *coreauth.Auth, forceReplace bool) {
	s.ensureExecutorsForAuthWithContext(context.Background(), a, forceReplace)
}

func (s *Service) ensureExecutorsForAuthWithContext(ctx context.Context, a *coreauth.Auth, forceReplace bool) {
	if a == nil || (ctx != nil && ctx.Err() != nil) {
		return
	}
	s.registerAvailableExecutors(ctx, executorRegistrationOptions{
		auths:             []*coreauth.Auth{a},
		forceReplaceAuths: forceReplace,
	})
}

func (s *Service) registerAvailableExecutors(ctx context.Context, opts executorRegistrationOptions) {
	if s == nil || s.coreManager == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.executorRegistrationMu.Lock()
	defer s.executorRegistrationMu.Unlock()
	if ctx.Err() != nil {
		return
	}
	// Keep all Service-owned executor registration paths here so native, Home,
	// auth-derived, and plugin executors stay in the same binding order.
	if opts.includeBaseline {
		s.registerExecutorsForAuths(baselineExecutorAuths(), opts.forceReplaceAuths)
	}
	if len(opts.auths) > 0 {
		s.registerExecutorsForAuths(opts.auths, opts.forceReplaceAuths)
	}
}

func baselineExecutorAuths() []*coreauth.Auth {
	providers := []string{
		"codex",
		"claude",
		constant.Gemini,
		constant.GeminiInteractions,
		constant.GoogleUltra,
		"vertex",
		"aistudio",
		"antigravity",
		"kimi",
		"kimi-ai",
		"kimi.ai",
		"xai",
		"copilot",
		"devin",
		"meta",
		"openai-compatibility",
	}
	auths := make([]*coreauth.Auth, 0, len(providers))
	for _, provider := range providers {
		auth := &coreauth.Auth{
			ID:       provider,
			Provider: provider,
		}
		if provider == "openai-compatibility" {
			auth.Attributes = map[string]string{"compat_name": "openai-compatibility"}
		}
		auths = append(auths, auth)
	}
	return auths
}

func (s *Service) registerExecutorsForAuths(auths []*coreauth.Auth, forceReplace bool) {
	reboundCodex := false
	reboundXAI := false
	for _, auth := range auths {
		if auth != nil && strings.EqualFold(strings.TrimSpace(auth.Provider), "codex") {
			if reboundCodex && forceReplace {
				continue
			}
			reboundCodex = true
		}
		if auth != nil && !auth.Disabled && strings.EqualFold(strings.TrimSpace(auth.Provider), "xai") {
			if reboundXAI && forceReplace {
				continue
			}
			reboundXAI = true
		}
		s.registerExecutorForAuth(auth, forceReplace)
	}
}

func (s *Service) registerExecutorForAuth(a *coreauth.Auth, forceReplace bool) {
	if s == nil || s.coreManager == nil || a == nil {
		return
	}
	s.cfgMu.RLock()
	cfg := s.cfg
	s.cfgMu.RUnlock()
	if strings.EqualFold(strings.TrimSpace(a.Provider), "codex") {
		if !forceReplace {
			existingExecutor, hasExecutor := s.ownedExecutor("codex")
			if hasExecutor {
				existingCodexAutoExecutor, isCodexAutoExecutor := existingExecutor.(*executor.CodexAutoExecutor)
				if isCodexAutoExecutor && existingCodexAutoExecutor.UsesConfig(cfg) {
					return
				}
			}
		}
		s.registerExecutor(executor.NewCodexAutoExecutor(cfg))
		return
	}
	// Skip disabled auth entries when (re)binding executors.
	// Disabled auths can linger during config reloads (e.g., removed OpenAI-compat entries)
	// and must not override active provider executors.
	if a.Disabled {
		return
	}
	if compatProviderKey, _, isCompat := openAICompatInfoFromAuth(a); isCompat {
		if compatProviderKey == "" {
			compatProviderKey = strings.ToLower(strings.TrimSpace(a.Provider))
		}
		if compatProviderKey == "" {
			compatProviderKey = "openai-compatibility"
		}
		s.registerOpenAICompatProviderExecutor(compatProviderKey, a, cfg, forceReplace, false)
		return
	}
	switch strings.ToLower(a.Provider) {
	case constant.Gemini:
		s.registerExecutor(executor.NewGeminiExecutor(cfg))
	case constant.GeminiInteractions:
		s.registerExecutor(executor.NewGeminiInteractionsExecutor(cfg))
	case constant.GoogleUltra:
		s.registerExecutor(executor.NewGoogleUltraExecutor(cfg))
	case "vertex":
		s.registerExecutor(executor.NewGeminiVertexExecutor(cfg))
	case "aistudio":
		if s.wsGateway != nil {
			s.registerExecutor(executor.NewAIStudioExecutor(cfg, a.ID, s.wsGateway))
		}
		return
	case "antigravity":
		s.registerExecutor(executor.NewAntigravityExecutor(cfg))
	case "claude":
		if existing, found := s.ownedExecutor("claude"); found {
			if previous, ok := existing.(*executor.ClaudeExecutor); ok {
				s.registerExecutor(previous.WithConfig(cfg))
				return
			}
		}
		s.registerExecutor(executor.NewClaudeExecutor(cfg))
	case "kimi", "kimi-ai", "kimi.ai", "kimi.com":
		s.registerExecutor(executor.NewKimiExecutor(cfg))
	case "xai":
		if !forceReplace {
			existingExecutor, hasExecutor := s.ownedExecutor("xai")
			if hasExecutor {
				existingXAIAutoExecutor, isXAIAutoExecutor := existingExecutor.(*executor.XAIAutoExecutor)
				if isXAIAutoExecutor && existingXAIAutoExecutor.UsesConfig(cfg) {
					return
				}
			}
		}
		s.registerExecutor(executor.NewXAIAutoExecutor(cfg))
	case "copilot":
		if existing, found := s.ownedExecutor("copilot"); found {
			if previous, ok := existing.(*executor.CopilotExecutor); ok {
				s.registerExecutor(previous.WithConfig(cfg))
				return
			}
		}
		s.registerExecutor(executor.NewCopilotExecutor(cfg))
	case "devin":
		s.registerExecutor(executor.NewDevinExecutor(cfg))
	case "meta":
		s.registerExecutor(executor.NewMetaExecutor(cfg))
	default:
		providerKey := strings.ToLower(strings.TrimSpace(a.Provider))
		if providerKey == "" {
			providerKey = "openai-compatibility"
		}
		s.registerOpenAICompatProviderExecutor(providerKey, a, cfg, forceReplace, true)
	}
}

// registerOpenAICompatProviderExecutor binds a native OpenAI-compat executor.
// When respectNonOwned is true, an existing non-owned executor is preserved.
func (s *Service) registerOpenAICompatProviderExecutor(providerKey string, auth *coreauth.Auth, cfg *config.Config, forceReplace bool, respectNonOwned bool) {
	if s == nil || s.coreManager == nil {
		return
	}
	providerKey = strings.ToLower(strings.TrimSpace(providerKey))
	if providerKey == "" {
		providerKey = "openai-compatibility"
	}
	compatExecutor := executor.NewOpenAICompatExecutor(providerKey, cfg)
	var nextExecutor coreauth.ProviderExecutor = compatExecutor
	if !forceReplace {
		if existingExecutor, hasExecutor := s.coreManager.Executor(providerKey); hasExecutor {
			decisionExisting := existingExecutor
			if _, hasOwned := s.ownedExecutor(providerKey); hasOwned {
				if owned, ownedOK := s.ownedExecutor(providerKey); ownedOK && owned != nil {
					decisionExisting = owned
				}
			}
			if shouldKeepExistingOpenAICompatExecutor(s, decisionExisting, nextExecutor, cfg, respectNonOwned) {
				return
			}
		}
	}
	s.registerExecutor(nextExecutor)
}

func shouldKeepExistingOpenAICompatExecutor(s *Service, existing, next coreauth.ProviderExecutor, cfg *config.Config, respectNonOwned bool) bool {
	if existing == nil || next == nil {
		return false
	}
	if cfgHolder, ok := existing.(interface{ UsesConfig(*config.Config) bool }); ok && !cfgHolder.UsesConfig(cfg) {
		return false
	}
	_, existingBare := existing.(*executor.OpenAICompatExecutor)
	_, nextBare := next.(*executor.OpenAICompatExecutor)
	if existingBare && nextBare {
		return true
	}
	if !respectNonOwned {
		// Historical openai-compatibility path only short-circuits bare native executors.
		return existingBare
	}
	return true
}

func normalizeModelsForRegistration(models []*ModelInfo) []*ModelInfo {
	if len(models) == 0 {
		return nil
	}
	normalized := make([]*ModelInfo, 0, len(models))
	for _, model := range models {
		if model == nil {
			continue
		}
		modelID := strings.TrimSpace(model.ID)
		if modelID == "" {
			continue
		}
		clone := *model
		clone.ID = modelID
		normalized = append(normalized, &clone)
	}
	return normalized
}

// registerResolvedModelsForAuthFenced publishes models only if fence still
// matches inherited global exclusions and the current auth snapshot, and the
// registry epoch has not advanced. A superseded registration must not
// overwrite or remove a newer one. The returned value is false only when
// the fence rejected the publication; true also covers no-op inputs, so
// it never by itself proves models were published. Callers that drive a
// completion pass use false to reconcile the latest auth instead of
// losing the registration.
func (s *Service) registerResolvedModelsForAuthFenced(a *coreauth.Auth, fence modelRegistrationFence, providerKey string, models []*ModelInfo) bool {
	return s.registerResolvedModelsWithCandidatesForAuthFenced(a, fence, providerKey, models, nil)
}

func (s *Service) registerResolvedModelsWithCandidatesForAuthFenced(a *coreauth.Auth, fence modelRegistrationFence, providerKey string, models, candidates []*ModelInfo) bool {
	if a == nil || a.ID == "" {
		return true
	}
	providerKey = strings.ToLower(strings.TrimSpace(providerKey))
	if providerKey == "" {
		return s.unregisterModelsForAuthFenced(a, fence)
	}
	normalizedModels := normalizeModelsForRegistration(models)
	normalizedCandidates := normalizeModelsForRegistration(candidates)
	if len(normalizedModels) == 0 && len(normalizedCandidates) == 0 {
		return s.unregisterModelsForAuthFenced(a, fence)
	}
	if !fence.publishModelsWithCandidates(s, a.ID, providerKey, normalizedModels, normalizedCandidates) {
		log.WithFields(log.Fields{"auth_id": a.ID, "provider": providerKey, "models": len(normalizedModels)}).Warnf("model registration for auth %s was superseded during computation; discarded the stale publication instead of overwriting the latest auth state", a.ID)
		return false
	}
	return true
}

// unregisterModelsForAuthFenced removes a client's models only if fence
// still matches inherited global exclusions and the current auth snapshot, and
// the registry epoch has not advanced since the registration began. The
// returned value is false only when the fence rejected the removal.
func (s *Service) unregisterModelsForAuthFenced(a *coreauth.Auth, fence modelRegistrationFence) bool {
	if a == nil || a.ID == "" {
		return true
	}
	if !fence.publishUnregister(s, a.ID) {
		log.WithFields(log.Fields{"auth_id": a.ID}).Warnf("model unregistration for auth %s was superseded during computation; discarded the stale removal instead of deleting the latest auth state", a.ID)
		return false
	}
	return true
}
