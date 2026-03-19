package registry

import (
	"errors"
	"strings"
	"time"
)

type APIKeyScope string

const (
	APIKeyScopeRead  APIKeyScope = "read"
	APIKeyScopeWrite APIKeyScope = "write"
)

var (
	ErrAPIKeyNotFound           = errors.New("provider api key not found")
	ErrAPIKeyAlreadyRevoked     = errors.New("provider api key already revoked")
	ErrInvalidAPIKeyScope       = errors.New("invalid provider api key scope")
	ErrCannotRevokeLastWriteKey = errors.New("cannot revoke the last active write api key")
	ErrInvalidProviderStatus    = errors.New("invalid provider status")
	ErrProviderNotActive        = errors.New("provider must be active for this operation")
)

type ProviderAPIKey struct {
	KeyID         string     `json:"key_id"`
	ProviderID    string     `json:"provider_id"`
	Label         string     `json:"label"`
	Scopes        []string   `json:"scopes"`
	CreatedAt     time.Time  `json:"created_at"`
	LastUsedAt    *time.Time `json:"last_used_at,omitempty"`
	RevokedAt     *time.Time `json:"revoked_at,omitempty"`
	RevokedReason string     `json:"revoked_reason,omitempty"`
}

type CreateAPIKeyInput struct {
	Label  string   `json:"label"`
	Scopes []string `json:"scopes"`
}

type ProviderAuth struct {
	ProviderID string
	KeyID      string
	Scopes     []string
}

func (a ProviderAuth) Allows(scope APIKeyScope) bool {
	return scopesAllow(a.Scopes, scope)
}

func newProviderAPIKey(providerID, label string, scopes []string, now time.Time) (ProviderAPIKey, string, error) {
	normalizedScopes, err := normalizeAPIKeyScopes(scopes)
	if err != nil {
		return ProviderAPIKey{}, "", err
	}

	key := ProviderAPIKey{
		KeyID:      "pk_" + randomHex(8),
		ProviderID: providerID,
		Label:      normalizeAPIKeyLabel(label),
		Scopes:     normalizedScopes,
		CreatedAt:  now,
	}
	raw := "prov_key_" + randomHex(16)
	return key, raw, nil
}

func normalizeAPIKeyLabel(label string) string {
	trimmed := strings.TrimSpace(label)
	if trimmed != "" {
		return trimmed
	}
	return "key-" + randomHex(4)
}

func normalizeAPIKeyScopes(scopes []string) ([]string, error) {
	if len(scopes) == 0 {
		return []string{string(APIKeyScopeWrite)}, nil
	}

	read := false
	write := false
	for _, scope := range scopes {
		switch strings.ToLower(strings.TrimSpace(scope)) {
		case string(APIKeyScopeRead):
			read = true
		case string(APIKeyScopeWrite):
			write = true
		case "":
			continue
		default:
			return nil, ErrInvalidAPIKeyScope
		}
	}

	switch {
	case write:
		return []string{string(APIKeyScopeWrite)}, nil
	case read:
		return []string{string(APIKeyScopeRead)}, nil
	default:
		return nil, ErrInvalidAPIKeyScope
	}
}

func scopesAllow(scopes []string, required APIKeyScope) bool {
	hasRead := false
	hasWrite := false
	for _, scope := range scopes {
		switch strings.ToLower(strings.TrimSpace(scope)) {
		case string(APIKeyScopeRead):
			hasRead = true
		case string(APIKeyScopeWrite):
			hasWrite = true
		}
	}

	switch required {
	case APIKeyScopeRead:
		return hasRead || hasWrite
	case APIKeyScopeWrite:
		return hasWrite
	default:
		return false
	}
}
