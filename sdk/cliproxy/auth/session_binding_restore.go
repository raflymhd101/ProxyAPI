package auth

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"strings"
	"time"

	cliproxysession "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/session"
)

const (
	sessionBindingRestoreKeyVersion     = "sbr1"
	sessionBindingRestoreSessionVersion = "sbs1"
)

// ExplicitSessionBindingKey returns a deterministic, opaque key scoped to caller,
// routing provider, canonical routing model, and explicit session identity.
// Raw session IDs and caller scopes are never exposed in the returned key.
func ExplicitSessionBindingKey(callerScope, provider, model, sessionID string) string {
	boundedSession := cliproxysession.BoundSessionIdentity(strings.TrimSpace(sessionID))
	if boundedSession == "" {
		return ""
	}
	caller := strings.TrimSpace(callerScope)
	prov := canonicalSchedulingProvider(provider)
	modelKey := canonicalModelKey(model)

	hasher := sha256.New()
	writeFramedHashField(hasher, sessionBindingRestoreKeyVersion)
	writeFramedHashField(hasher, caller)
	writeFramedHashField(hasher, prov)
	writeFramedHashField(hasher, modelKey)
	writeFramedHashField(hasher, boundedSession)
	sum := hasher.Sum(nil)
	return sessionBindingRestoreKeyVersion + ":" + hex.EncodeToString(sum)
}

// ExplicitSessionKey returns a deterministic, opaque session-level key derived solely
// from the normalized explicit session identity so explicit session releases can
// invalidate persisted plugin hints even when the host's in-memory cache is empty.
func ExplicitSessionKey(sessionID string) string {
	boundedSession := cliproxysession.BoundSessionIdentity(strings.TrimSpace(sessionID))
	if boundedSession == "" {
		return ""
	}
	hasher := sha256.New()
	writeFramedHashField(hasher, sessionBindingRestoreSessionVersion)
	writeFramedHashField(hasher, boundedSession)
	sum := hasher.Sum(nil)
	return sessionBindingRestoreSessionVersion + ":" + hex.EncodeToString(sum)
}

func verifiedAliasSessionKeys(canonicalID string, aliasIDs []string) []string {
	if canonicalID == "" || len(aliasIDs) == 0 {
		return nil
	}
	canonicalKey := ExplicitSessionKey(canonicalID)
	seen := make(map[string]struct{}, len(aliasIDs))
	if canonicalKey != "" {
		seen[canonicalKey] = struct{}{}
	}
	keys := make([]string, 0, len(aliasIDs))
	for _, aliasID := range aliasIDs {
		if aliasID == "" || aliasID == canonicalID {
			continue
		}
		if !cliproxysession.IsVerifiedAntigravityFNVAlias(canonicalID, aliasID) &&
			!cliproxysession.IsVerifiedAntigravityFNVAlias(aliasID, canonicalID) {
			continue
		}
		key := ExplicitSessionKey(aliasID)
		if key == "" {
			continue
		}
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return nil
	}
	return keys
}

func writeFramedHashField(hasher interface{ Write([]byte) (int, error) }, value string) {
	var lenBuf [8]byte
	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(value)))
	_, _ = hasher.Write(lenBuf[:])
	_, _ = hasher.Write([]byte(value))
}

type explicitBindingCommitObservation struct {
	BindingKey        string
	SessionKey        string
	AliasSessionKeys  []string
	Provider          string
	Model             string
	AuthID            string
	AffinityTTL       time.Duration
	ObservedAt        time.Time
	ExpiresAt         time.Time
	HostStartedAt     time.Time
	CrossAccount      bool
	TouchEpoch        uint64
	GuardedSessionIDs []string
	CallerScope       string
}
