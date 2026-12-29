package synthesizer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/MoeForge/moego/json"
	sdkauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/auth"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
	log "github.com/sirupsen/logrus"
)

// FileSynthesizer generates Auth entries from OAuth JSON files.
// It handles file-based authentication.
type FileSynthesizer struct{}

// NewFileSynthesizer creates a new FileSynthesizer instance.
func NewFileSynthesizer() *FileSynthesizer {
	return &FileSynthesizer{}
}

// Synthesize generates Auth entries from auth files in the auth directory.
func (s *FileSynthesizer) Synthesize(ctx *SynthesisContext) ([]*coreauth.Auth, error) {
	out := make([]*coreauth.Auth, 0, 16)
	if ctx == nil || ctx.AuthDir == "" {
		return out, nil
	}

	entries, err := os.ReadDir(ctx.AuthDir)
	if err != nil {
		// A missing directory holds no auths; any other read failure keeps the loaded ones.
		if !errors.Is(err, fs.ErrNotExist) {
			ctx.RecordIncompleteFile(ctx.AuthDir)
		}
		return out, nil
	}

	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(strings.ToLower(name), ".json") {
			continue
		}
		full := filepath.Join(ctx.AuthDir, name)
		data, errRead := os.ReadFile(full)
		if errRead != nil {
			if !errors.Is(errRead, fs.ErrNotExist) {
				ctx.RecordIncompleteFile(full)
			}
			continue
		}
		if !json.Valid(data) {
			ctx.RecordIncompleteFile(full)
			continue
		}
		auths, _, errSynthesize := synthesizeFileAuths(ctx, full, data)
		if errSynthesize != nil {
			log.WithError(errSynthesize).Warnf("skipping auth file %s", name)
			continue
		}
		if len(auths) == 0 {
			continue
		}
		out = append(out, auths...)
	}
	return out, nil
}

// SynthesizeAuthFile generates Auth entries for one auth JSON file payload.
// It shares exactly the same mapping behavior as FileSynthesizer.Synthesize.
func SynthesizeAuthFile(ctx *SynthesisContext, fullPath string, data []byte) ([]*coreauth.Auth, error) {
	auths, _, errSynthesize := synthesizeFileAuths(ctx, fullPath, data)
	return auths, errSynthesize
}

// SynthesizeAuthFileDetailed generates Auth entries for one auth JSON file payload
// and reports whether a plugin auth parser claimed the file.
func SynthesizeAuthFileDetailed(ctx *SynthesisContext, fullPath string, data []byte) ([]*coreauth.Auth, bool, error) {
	return synthesizeFileAuths(ctx, fullPath, data)
}

func synthesizeFileAuths(ctx *SynthesisContext, fullPath string, data []byte) ([]*coreauth.Auth, bool, error) {
	if ctx == nil || len(data) == 0 {
		return nil, false, nil
	}
	now := ctx.Now
	metadata, perAccountExcluded, errMetadata := sdkauth.DecodeOAuthFileMetadata(data, false)
	if metadata == nil {
		if ctx.StrictFileParsing {
			return nil, false, fmt.Errorf("parse auth file: %w", errMetadata)
		}
		return nil, false, nil
	}
	if errMetadata != nil {
		if !errors.Is(errMetadata, sdkauth.ErrInvalidOAuthExclusions) {
			return nil, false, fmt.Errorf("auth file %s: %w", filepath.Base(fullPath), errMetadata)
		}
		log.WithError(errMetadata).Warnf("ignoring invalid excluded models in auth file %s", filepath.Base(fullPath))
	}
	provider, pluginRequired := sdkauth.OAuthFileProvider(metadata)
	defaultID := fileRelativeAuthID(ctx.AuthDir, fullPath)
	if provider == "" || pluginRequired {
		return nil, false, nil
	}
	provider, label := sdkauth.OAuthFileIdentity(provider, metadata)
	// Use relative path under authDir as ID to stay consistent with the file-based token store.
	id := defaultID

	a := &coreauth.Auth{
		ID:       id,
		FileName: filepath.Base(fullPath),
		Provider: provider,
		Label:    label,
		Status:   coreauth.StatusActive,
		Attributes: map[string]string{
			coreauth.AttributeSource:        fullPath,
			coreauth.AttributePath:          fullPath,
			coreauth.AttributeSourceBackend: coreauth.AuthSourceFile,
		},
		Metadata:  metadata,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if errWeight := sdkauth.ApplyOAuthFileMetadata(a, metadata, false); errWeight != nil {
		return nil, false, fmt.Errorf("invalid auth weight in %s: %w", filepath.Base(fullPath), errWeight)
	}
	ApplyAuthExcludedModelsMeta(a, perAccountExcluded, resolveSynthesizedFileAuthKind(a))
	a.BindFileSnapshot(fullPath, data)
	return []*coreauth.Auth{a}, false, nil
}

// resolveSynthesizedFileAuthKind resolves the canonical auth_kind for a
// file-backed credential, defaulting to OAuth when none is detected.
// Unrecognized non-empty auth_kind attributes (such as setup_token) return
// empty so ApplyAuthExcludedModelsMeta leaves them intact.
func resolveSynthesizedFileAuthKind(auth *coreauth.Auth) string {
	return coreauth.ResolveFileAuthKind(auth)
}

func fileRelativeAuthID(authDir, fullPath string) string {
	id := fullPath
	if trimmedDir := strings.TrimSpace(authDir); trimmedDir != "" {
		if rel, errRel := filepath.Rel(trimmedDir, fullPath); errRel == nil && rel != "" && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			id = rel
		} else {
			cleanDir := filepath.Clean(trimmedDir)
			cleanPath := filepath.Clean(fullPath)
			if !filepath.IsAbs(cleanDir) {
				if absDir, errAbs := filepath.Abs(cleanDir); errAbs == nil {
					cleanDir = absDir
				}
			}
			if !filepath.IsAbs(cleanPath) {
				if absPath, errAbs := filepath.Abs(cleanPath); errAbs == nil {
					cleanPath = absPath
				}
			}
			if relAbs, errRelAbs := filepath.Rel(cleanDir, cleanPath); errRelAbs == nil && relAbs != "" && relAbs != "." && relAbs != ".." && !strings.HasPrefix(relAbs, ".."+string(filepath.Separator)) {
				id = relAbs
			} else if evalDir, evalPath := evalSynthesizerPathSymlinks(cleanDir), evalSynthesizerPathSymlinks(cleanPath); evalDir != "" && evalPath != "" {
				if relEval, errRelEval := filepath.Rel(evalDir, evalPath); errRelEval == nil && relEval != "" && relEval != "." && relEval != ".." && !strings.HasPrefix(relEval, ".."+string(filepath.Separator)) {
					id = relEval
				}
			}
		}
	}
	if runtime.GOOS == "windows" {
		id = strings.ToLower(id)
	}
	return id
}

func evalSynthesizerPathSymlinks(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if real, errEval := filepath.EvalSymlinks(path); errEval == nil && strings.TrimSpace(real) != "" {
		return filepath.Clean(real)
	}
	if parent, errParent := filepath.EvalSymlinks(filepath.Dir(path)); errParent == nil && strings.TrimSpace(parent) != "" {
		return filepath.Clean(filepath.Join(parent, filepath.Base(path)))
	}
	return filepath.Clean(path)
}

type defaultAuthDirMultiParser interface {
	ParseAuthsWithDefaultAuthDir(context.Context, pluginapi.AuthParseRequest, string) ([]*coreauth.Auth, bool, error)
}

// ExtractExcludedModelsFromMetadata preserves lenient parsing for existing management callers.
func ExtractExcludedModelsFromMetadata(metadata map[string]any) ([]string, error) {
	return sdkauth.ExtractExcludedModelsFromMetadata(metadata)
}
