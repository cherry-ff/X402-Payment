package registry

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/captain/x402-payment/internal/audit"
	"github.com/captain/x402-payment/internal/ledger"
)

var (
	ErrProviderNotFound     = errors.New("provider not found")
	ErrManifestNotFound     = errors.New("manifest not found")
	ErrPaymentNotFound      = errors.New("payment not found")
	ErrInvalidAPIKey        = errors.New("invalid provider api key")
	ErrInvalidCursor        = errors.New("invalid cursor")
	ErrProviderIDMismatch   = errors.New("provider id mismatch")
	ErrRouteConflict        = errors.New("published route conflicts with existing method/path")
	ErrInvalidProviderInput = errors.New("invalid provider input")
)

type interfaceKey struct {
	providerID  string
	interfaceID string
}

type auditReader interface {
	ListByProvider(providerID string) []audit.Event
}

type ledgerReader interface {
	ListInvocations(providerID string) []ledger.InvocationRecord
	ListSettlements(providerID string) []ledger.SettlementLedgerEntry
	ListPaymentResults(providerID string) []ledger.PaymentResult
}

// MemoryService is a dev-only in-memory control-plane backend.
type MemoryService struct {
	mu           sync.RWMutex
	providers    map[string]Provider
	manifests    map[interfaceKey]PaidInterfaceManifest
	apiKeyAuth   map[string]ProviderAuth
	apiKeys      map[string]ProviderAPIKey
	publisher    *Publisher
	auditSink    audit.AuditSink
	auditReader  auditReader
	ledgerReader ledgerReader
}

func NewMemoryService(publisher *Publisher, auditSink audit.AuditSink, auditReader auditReader, ledgerReader ledgerReader) *MemoryService {
	return &MemoryService{
		providers:    make(map[string]Provider),
		manifests:    make(map[interfaceKey]PaidInterfaceManifest),
		apiKeyAuth:   make(map[string]ProviderAuth),
		apiKeys:      make(map[string]ProviderAPIKey),
		publisher:    publisher,
		auditSink:    auditSink,
		auditReader:  auditReader,
		ledgerReader: ledgerReader,
	}
}

func (s *MemoryService) CreateProvider(ctx context.Context, input Provider) (Provider, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UTC()
	if err := validateProviderInput(input); err != nil {
		return Provider{}, "", err
	}
	provider := normalizeProviderInput(input, now)
	key, apiKey, err := newProviderAPIKey(provider.ProviderID, "default", []string{string(APIKeyScopeWrite)}, now)
	if err != nil {
		return Provider{}, "", err
	}
	s.providers[provider.ProviderID] = provider
	s.apiKeys[key.KeyID] = key
	s.apiKeyAuth[hashAPIKey(apiKey)] = ProviderAuth{
		ProviderID: provider.ProviderID,
		KeyID:      key.KeyID,
		Scopes:     slices.Clone(key.Scopes),
	}
	s.appendAuditLocked(ctx, audit.Event{
		Type:       audit.EventProviderRegistered,
		ProviderID: provider.ProviderID,
		Payload:    fmt.Sprintf(`{"display_name":%q}`, provider.DisplayName),
		CreatedAt:  now,
	})
	s.appendAuditLocked(ctx, audit.Event{
		Type:       audit.EventProviderAPIKeyCreated,
		ProviderID: provider.ProviderID,
		Payload:    fmt.Sprintf(`{"key_id":%q,"label":%q}`, key.KeyID, key.Label),
		CreatedAt:  now,
	})
	return provider, apiKey, nil
}

func (s *MemoryService) AdminMetrics(ctx context.Context) (AdminMetrics, error) {
	_ = ctx
	s.mu.RLock()
	defer s.mu.RUnlock()

	metrics := AdminMetrics{
		GeneratedAt: time.Now().UTC(),
	}
	for _, provider := range s.providers {
		metrics.Providers.Total++
		switch provider.Status {
		case ProviderStatusActive:
			metrics.Providers.Active++
		case ProviderStatusSuspended:
			metrics.Providers.Suspended++
		case ProviderStatusDisabled:
			metrics.Providers.Disabled++
		case ProviderStatusDraft:
			metrics.Providers.Draft++
		}
	}
	if s.ledgerReader != nil {
		for providerID := range s.providers {
			for _, item := range s.ledgerReader.ListSettlements(providerID) {
				switch {
				case item.SettlementStatus == "pending":
					metrics.Settlements.PendingReservations++
				case item.SettlementStatus == "unknown":
					metrics.Settlements.UnknownSettlements++
				case item.SettlementStatus == "settled" && item.FulfillmentStatus == "unknown":
					metrics.Settlements.ProviderManagedPendingResult++
				}
			}
		}
	}
	return metrics, nil
}

func (s *MemoryService) ListProviders(ctx context.Context, query ProviderQuery) ([]Provider, error) {
	_ = ctx
	s.mu.RLock()
	defer s.mu.RUnlock()

	statusFilter := strings.ToLower(strings.TrimSpace(query.Status))
	if statusFilter != "" {
		if _, err := normalizeProviderStatus(ProviderStatus(statusFilter)); err != nil {
			return nil, err
		}
	}
	var (
		cursorCreatedAt  time.Time
		cursorProviderID string
	)
	if strings.TrimSpace(query.Cursor) != "" {
		var err error
		cursorCreatedAt, cursorProviderID, err = DecodeProviderCursor(query.Cursor)
		if err != nil {
			return nil, err
		}
	}
	items := make([]Provider, 0)
	for _, provider := range s.providers {
		if statusFilter != "" && strings.ToLower(string(provider.Status)) != statusFilter {
			continue
		}
		if query.CreatedAfter != nil && provider.CreatedAt.Before(*query.CreatedAfter) {
			continue
		}
		if query.CreatedBefore != nil && provider.CreatedAt.After(*query.CreatedBefore) {
			continue
		}
		if cursorProviderID != "" && !ProviderComesAfterCursor(provider, cursorCreatedAt, cursorProviderID) {
			continue
		}
		items = append(items, provider)
	}
	slices.SortFunc(items, func(a, b Provider) int {
		if a.CreatedAt.Equal(b.CreatedAt) {
			switch {
			case a.ProviderID > b.ProviderID:
				return -1
			case a.ProviderID < b.ProviderID:
				return 1
			default:
				return 0
			}
		}
		if a.CreatedAt.After(b.CreatedAt) {
			return -1
		}
		return 1
	})
	items = limitProviders(items, query.Limit)
	return items, nil
}

func (s *MemoryService) UpdatePayToAddresses(ctx context.Context, providerID string, addresses []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	provider, ok := s.providers[providerID]
	if !ok {
		return ErrProviderNotFound
	}
	if err := requireActiveProvider(provider); err != nil {
		return err
	}
	if !slices.Contains(addresses, provider.DefaultPayTo) {
		return ErrDefaultPayToNotAllowed
	}
	provider.AllowedPayToAddresses = slices.Clone(addresses)
	provider.UpdatedAt = time.Now().UTC()
	s.providers[providerID] = provider
	s.appendAuditLocked(ctx, audit.Event{
		Type:       audit.EventPayToAddressesUpdated,
		ProviderID: providerID,
		Payload:    fmt.Sprintf(`{"address_count":%d}`, len(addresses)),
		CreatedAt:  provider.UpdatedAt,
	})
	return nil
}

func (s *MemoryService) GetProvider(ctx context.Context, providerID string) (Provider, error) {
	_ = ctx
	s.mu.RLock()
	defer s.mu.RUnlock()

	provider, ok := s.providers[providerID]
	if !ok {
		return Provider{}, ErrProviderNotFound
	}
	return provider, nil
}

func (s *MemoryService) UpdateProviderStatus(ctx context.Context, providerID string, status ProviderStatus) (Provider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	provider, ok := s.providers[providerID]
	if !ok {
		return Provider{}, ErrProviderNotFound
	}
	normalizedStatus, err := normalizeProviderStatus(status)
	if err != nil {
		return Provider{}, err
	}

	provider.Status = normalizedStatus
	provider.UpdatedAt = time.Now().UTC()
	s.providers[providerID] = provider

	if normalizedStatus != ProviderStatusActive {
		for key, manifest := range s.manifests {
			if key.providerID == providerID && manifest.Status == ManifestStatusPublished {
				manifest.Status = ManifestStatusSuspended
				manifest.UpdatedAt = provider.UpdatedAt
				s.manifests[key] = manifest
			}
		}
		if s.publisher != nil && s.publisher.index != nil {
			_ = s.publisher.index.RemoveProvider(ctx, providerID)
		}
	}

	s.appendAuditLocked(ctx, audit.Event{
		Type:       audit.EventProviderStatusUpdated,
		ProviderID: providerID,
		Payload:    fmt.Sprintf(`{"status":%q}`, normalizedStatus),
		CreatedAt:  provider.UpdatedAt,
	})
	return provider, nil
}

func (s *MemoryService) ListAPIKeys(ctx context.Context, providerID string) ([]ProviderAPIKey, error) {
	_ = ctx
	s.mu.RLock()
	defer s.mu.RUnlock()

	if _, ok := s.providers[providerID]; !ok {
		return nil, ErrProviderNotFound
	}

	items := make([]ProviderAPIKey, 0)
	for _, item := range s.apiKeys {
		if item.ProviderID == providerID {
			items = append(items, cloneProviderAPIKey(item))
		}
	}
	slices.SortFunc(items, func(a, b ProviderAPIKey) int {
		if a.CreatedAt.Equal(b.CreatedAt) {
			switch {
			case a.KeyID < b.KeyID:
				return -1
			case a.KeyID > b.KeyID:
				return 1
			default:
				return 0
			}
		}
		if a.CreatedAt.After(b.CreatedAt) {
			return -1
		}
		return 1
	})
	return items, nil
}

func (s *MemoryService) CreateAPIKey(ctx context.Context, providerID string, input CreateAPIKeyInput) (ProviderAPIKey, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.providers[providerID]; !ok {
		return ProviderAPIKey{}, "", ErrProviderNotFound
	}
	if err := requireActiveProvider(s.providers[providerID]); err != nil {
		return ProviderAPIKey{}, "", err
	}
	now := time.Now().UTC()
	key, rawKey, err := newProviderAPIKey(providerID, input.Label, input.Scopes, now)
	if err != nil {
		return ProviderAPIKey{}, "", err
	}
	s.apiKeys[key.KeyID] = key
	s.apiKeyAuth[hashAPIKey(rawKey)] = ProviderAuth{
		ProviderID: providerID,
		KeyID:      key.KeyID,
		Scopes:     slices.Clone(key.Scopes),
	}
	s.appendAuditLocked(ctx, audit.Event{
		Type:       audit.EventProviderAPIKeyCreated,
		ProviderID: providerID,
		Payload:    fmt.Sprintf(`{"key_id":%q,"label":%q}`, key.KeyID, key.Label),
		CreatedAt:  now,
	})
	return cloneProviderAPIKey(key), rawKey, nil
}

func (s *MemoryService) RotateAPIKey(ctx context.Context, providerID, currentKeyID string) (ProviderAPIKey, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.providers[providerID]; !ok {
		return ProviderAPIKey{}, "", ErrProviderNotFound
	}
	if err := requireActiveProvider(s.providers[providerID]); err != nil {
		return ProviderAPIKey{}, "", err
	}
	current, ok := s.apiKeys[currentKeyID]
	if !ok || current.ProviderID != providerID {
		return ProviderAPIKey{}, "", ErrAPIKeyNotFound
	}
	if current.RevokedAt != nil {
		return ProviderAPIKey{}, "", ErrAPIKeyAlreadyRevoked
	}

	now := time.Now().UTC()
	key, rawKey, err := newProviderAPIKey(providerID, current.Label, current.Scopes, now)
	if err != nil {
		return ProviderAPIKey{}, "", err
	}
	s.apiKeys[key.KeyID] = key
	s.apiKeyAuth[hashAPIKey(rawKey)] = ProviderAuth{
		ProviderID: providerID,
		KeyID:      key.KeyID,
		Scopes:     slices.Clone(key.Scopes),
	}

	current.RevokedAt = timePtr(now)
	current.RevokedReason = "rotated"
	s.apiKeys[current.KeyID] = current
	s.deleteAPIKeyAuthLocked(current.KeyID)

	s.appendAuditLocked(ctx, audit.Event{
		Type:       audit.EventProviderAPIKeyCreated,
		ProviderID: providerID,
		Payload:    fmt.Sprintf(`{"key_id":%q,"label":%q}`, key.KeyID, key.Label),
		CreatedAt:  now,
	})
	s.appendAuditLocked(ctx, audit.Event{
		Type:       audit.EventProviderAPIKeyRevoked,
		ProviderID: providerID,
		Payload:    fmt.Sprintf(`{"key_id":%q,"reason":"rotated"}`, current.KeyID),
		CreatedAt:  now,
	})
	s.appendAuditLocked(ctx, audit.Event{
		Type:       audit.EventProviderAPIKeyRotated,
		ProviderID: providerID,
		Payload:    fmt.Sprintf(`{"old_key_id":%q,"new_key_id":%q}`, current.KeyID, key.KeyID),
		CreatedAt:  now,
	})
	return cloneProviderAPIKey(key), rawKey, nil
}

func (s *MemoryService) RevokeAPIKey(ctx context.Context, providerID, keyID, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.providers[providerID]; !ok {
		return ErrProviderNotFound
	}
	if err := requireActiveProvider(s.providers[providerID]); err != nil {
		return err
	}
	key, ok := s.apiKeys[keyID]
	if !ok || key.ProviderID != providerID {
		return ErrAPIKeyNotFound
	}
	if key.RevokedAt != nil {
		return ErrAPIKeyAlreadyRevoked
	}
	if scopesAllow(key.Scopes, APIKeyScopeWrite) && s.countActiveWriteKeysLocked(providerID) <= 1 {
		return ErrCannotRevokeLastWriteKey
	}

	now := time.Now().UTC()
	key.RevokedAt = timePtr(now)
	key.RevokedReason = strings.TrimSpace(reason)
	if key.RevokedReason == "" {
		key.RevokedReason = "manual_revocation"
	}
	s.apiKeys[keyID] = key
	s.deleteAPIKeyAuthLocked(keyID)
	s.appendAuditLocked(ctx, audit.Event{
		Type:       audit.EventProviderAPIKeyRevoked,
		ProviderID: providerID,
		Payload:    fmt.Sprintf(`{"key_id":%q,"reason":%q}`, keyID, key.RevokedReason),
		CreatedAt:  now,
	})
	return nil
}

func (s *MemoryService) SubmitManifest(ctx context.Context, manifest PaidInterfaceManifest) (PaidInterfaceManifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.providers[manifest.ProviderID]; !ok {
		return PaidInterfaceManifest{}, ErrProviderNotFound
	}
	if err := requireActiveProvider(s.providers[manifest.ProviderID]); err != nil {
		return PaidInterfaceManifest{}, err
	}
	if strings.TrimSpace(manifest.Version) == "" {
		manifest.Version = "v1"
	}
	if manifest.Status == "" {
		manifest.Status = ManifestStatusDraft
	}
	now := time.Now().UTC()
	manifest.CreatedAt = now
	manifest.UpdatedAt = now
	s.manifests[interfaceKey{providerID: manifest.ProviderID, interfaceID: manifest.InterfaceID}] = manifest
	s.appendAuditLocked(ctx, audit.Event{
		Type:        audit.EventManifestSubmitted,
		ProviderID:  manifest.ProviderID,
		InterfaceID: manifest.InterfaceID,
		Payload:     fmt.Sprintf(`{"version":%q}`, manifest.Version),
		CreatedAt:   now,
	})
	return manifest, nil
}

func (s *MemoryService) ListManifests(ctx context.Context, providerID string) ([]PaidInterfaceManifest, error) {
	_ = ctx
	s.mu.RLock()
	defer s.mu.RUnlock()

	if _, ok := s.providers[providerID]; !ok {
		return nil, ErrProviderNotFound
	}
	items := make([]PaidInterfaceManifest, 0)
	for key, manifest := range s.manifests {
		if key.providerID == providerID {
			items = append(items, manifest)
		}
	}
	return items, nil
}

func (s *MemoryService) PublishManifest(ctx context.Context, providerID, interfaceID string) (PublishedRoute, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.publisher == nil {
		return PublishedRoute{}, fmt.Errorf("publisher is not configured")
	}
	provider, ok := s.providers[providerID]
	if !ok {
		return PublishedRoute{}, ErrProviderNotFound
	}
	if err := requireActiveProvider(provider); err != nil {
		return PublishedRoute{}, err
	}
	key := interfaceKey{providerID: providerID, interfaceID: interfaceID}
	manifest, ok := s.manifests[key]
	if !ok {
		return PublishedRoute{}, ErrManifestNotFound
	}

	if existing, err := s.publisher.index.Match(ctx, manifest.PublicMethod, manifest.PublicPath); err == nil && existing.RouteID != "" &&
		(existing.ProviderID != providerID || existing.InterfaceID != interfaceID) {
		return PublishedRoute{}, ErrRouteConflict
	}

	route, err := s.publisher.Publish(ctx, provider, manifest)
	if err != nil {
		return PublishedRoute{}, err
	}
	manifest.Status = ManifestStatusPublished
	manifest.UpdatedAt = time.Now().UTC()
	s.manifests[key] = manifest
	s.appendAuditLocked(ctx, audit.Event{
		Type:        audit.EventManifestPublished,
		ProviderID:  providerID,
		InterfaceID: interfaceID,
		Payload:     fmt.Sprintf(`{"route_id":%q}`, route.RouteID),
		CreatedAt:   manifest.UpdatedAt,
	})
	return route, nil
}

func (s *MemoryService) UnpublishManifest(ctx context.Context, providerID, interfaceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.publisher == nil || s.publisher.index == nil {
		return ErrRouteNotFound
	}
	if _, ok := s.providers[providerID]; !ok {
		return ErrProviderNotFound
	}
	if err := requireActiveProvider(s.providers[providerID]); err != nil {
		return err
	}
	key := interfaceKey{providerID: providerID, interfaceID: interfaceID}
	manifest, ok := s.manifests[key]
	if !ok {
		return ErrManifestNotFound
	}
	if err := s.publisher.index.Remove(ctx, providerID, interfaceID); err != nil {
		return err
	}

	manifest.Status = ManifestStatusSuspended
	manifest.UpdatedAt = time.Now().UTC()
	s.manifests[key] = manifest
	s.appendAuditLocked(ctx, audit.Event{
		Type:        audit.EventManifestUnpublished,
		ProviderID:  providerID,
		InterfaceID: interfaceID,
		Payload:     `{"status":"suspended"}`,
		CreatedAt:   manifest.UpdatedAt,
	})
	return nil
}

func (s *MemoryService) ListPublishedRoutes(ctx context.Context, providerID string) ([]PublishedRoute, error) {
	_ = ctx
	s.mu.RLock()
	defer s.mu.RUnlock()

	if _, ok := s.providers[providerID]; !ok {
		return nil, ErrProviderNotFound
	}
	if s.publisher == nil || s.publisher.index == nil {
		return []PublishedRoute{}, nil
	}
	return s.publisher.index.ListByProvider(ctx, providerID)
}

func (s *MemoryService) AuthenticateProviderKey(ctx context.Context, rawKey string) (ProviderAuth, error) {
	_ = ctx
	s.mu.Lock()
	defer s.mu.Unlock()

	authn, ok := s.apiKeyAuth[hashAPIKey(rawKey)]
	if !ok {
		return ProviderAuth{}, ErrInvalidAPIKey
	}
	key, ok := s.apiKeys[authn.KeyID]
	if !ok || key.RevokedAt != nil {
		return ProviderAuth{}, ErrInvalidAPIKey
	}
	now := time.Now().UTC()
	key.LastUsedAt = timePtr(now)
	s.apiKeys[key.KeyID] = key
	authn.Scopes = slices.Clone(key.Scopes)
	return authn, nil
}

func (s *MemoryService) ListProviderLedger(ctx context.Context, providerID string, query LedgerQuery) (any, error) {
	_ = ctx
	s.mu.RLock()
	defer s.mu.RUnlock()

	if _, ok := s.providers[providerID]; !ok {
		return nil, ErrProviderNotFound
	}

	var (
		cursorRequestedAt time.Time
		cursorLedgerID    string
	)
	if strings.TrimSpace(query.Cursor) != "" {
		var err error
		cursorRequestedAt, cursorLedgerID, err = DecodeSettlementCursor(query.Cursor)
		if err != nil {
			return nil, err
		}
	}

	invocations := []ledger.InvocationRecord{}
	settlements := []ledger.SettlementLedgerEntry{}
	if s.ledgerReader != nil {
		for _, item := range s.ledgerReader.ListSettlements(providerID) {
			if !matchesSettlementQuery(item, query) {
				continue
			}
			if cursorLedgerID != "" && !SettlementComesAfterCursor(item, cursorRequestedAt, cursorLedgerID) {
				continue
			}
			settlements = append(settlements, item)
		}
		restrictToSettlements := settlementQueryNeedsPaymentJoin(query) || cursorLedgerID != ""
		if restrictToSettlements {
			paymentIDs := make(map[string]struct{}, len(settlements))
			for _, item := range settlements {
				paymentIDs[item.PaymentID] = struct{}{}
			}
			for _, item := range s.ledgerReader.ListInvocations(providerID) {
				if !matchesInvocationQuery(item, query) {
					continue
				}
				if _, ok := paymentIDs[item.PaymentID]; ok {
					invocations = append(invocations, item)
				}
			}
		} else {
			for _, item := range s.ledgerReader.ListInvocations(providerID) {
				if !matchesInvocationQuery(item, query) {
					continue
				}
				invocations = append(invocations, item)
			}
		}
	}
	invocations = limitInvocations(invocations, query.Limit)
	settlements = limitSettlements(settlements, query.Limit)
	results := []PaymentResultView{}
	if s.ledgerReader != nil {
		for _, item := range s.ledgerReader.ListPaymentResults(providerID) {
			if !matchesPaymentResultQuery(item, query, settlements) {
				continue
			}
			results = append(results, paymentResultView(item))
		}
	}
	results = limitPaymentResults(results, query.Limit)
	return map[string]any{
		"provider_id":       providerID,
		"settlement_status": query.SettlementStatus,
		"interface_id":      query.InterfaceID,
		"payment_id":        query.PaymentID,
		"limit":             query.Limit,
		"invocations":       invocations,
		"settlements":       settlements,
		"results":           results,
	}, nil
}

func (s *MemoryService) GetProviderPayment(ctx context.Context, providerID, paymentID string) (any, error) {
	_ = ctx
	s.mu.RLock()
	defer s.mu.RUnlock()

	if _, ok := s.providers[providerID]; !ok {
		return nil, ErrProviderNotFound
	}

	invocations := make([]ledger.InvocationRecord, 0)
	settlements := make([]ledger.SettlementLedgerEntry, 0)
	results := make([]PaymentResultView, 0)
	if s.ledgerReader != nil {
		for _, item := range s.ledgerReader.ListInvocations(providerID) {
			if item.PaymentID == paymentID {
				invocations = append(invocations, item)
			}
		}
		for _, item := range s.ledgerReader.ListSettlements(providerID) {
			if item.PaymentID == paymentID {
				settlements = append(settlements, item)
			}
		}
		for _, item := range s.ledgerReader.ListPaymentResults(providerID) {
			if item.PaymentID == paymentID {
				results = append(results, paymentResultView(item))
			}
		}
	}
	if len(invocations) == 0 && len(settlements) == 0 && len(results) == 0 {
		return nil, ErrPaymentNotFound
	}
	return map[string]any{
		"provider_id": providerID,
		"payment_id":  paymentID,
		"invocations": invocations,
		"settlements": settlements,
		"results":     results,
	}, nil
}

func (s *MemoryService) ListProviderAudit(ctx context.Context, providerID string, query AuditQuery) (any, error) {
	_ = ctx
	s.mu.RLock()
	defer s.mu.RUnlock()

	if _, ok := s.providers[providerID]; !ok {
		return nil, ErrProviderNotFound
	}

	var (
		cursorCreatedAt time.Time
		cursorEventID   int64
	)
	if strings.TrimSpace(query.Cursor) != "" {
		var err error
		cursorCreatedAt, cursorEventID, err = DecodeAuditCursor(query.Cursor)
		if err != nil {
			return nil, err
		}
	}

	events := []audit.Event{}
	if s.auditReader != nil {
		for _, event := range s.auditReader.ListByProvider(providerID) {
			if !matchesAuditQuery(event, query) {
				continue
			}
			if cursorEventID > 0 && !AuditEventComesAfterCursor(event, cursorCreatedAt, cursorEventID) {
				continue
			}
			events = append(events, event)
		}
	}
	events = limitAuditEvents(events, query.Limit)
	return map[string]any{
		"provider_id":  providerID,
		"event_type":   query.EventType,
		"interface_id": query.InterfaceID,
		"payment_id":   query.PaymentID,
		"limit":        query.Limit,
		"events":       events,
	}, nil
}

func (s *MemoryService) appendAuditLocked(ctx context.Context, event audit.Event) {
	if s.auditSink == nil {
		return
	}
	_ = s.auditSink.Append(ctx, event)
}

func (s *MemoryService) deleteAPIKeyAuthLocked(keyID string) {
	for hash, authn := range s.apiKeyAuth {
		if authn.KeyID == keyID {
			delete(s.apiKeyAuth, hash)
		}
	}
}

func (s *MemoryService) countActiveWriteKeysLocked(providerID string) int {
	count := 0
	for _, key := range s.apiKeys {
		if key.ProviderID == providerID && key.RevokedAt == nil && scopesAllow(key.Scopes, APIKeyScopeWrite) {
			count++
		}
	}
	return count
}

func cloneProviderAPIKey(input ProviderAPIKey) ProviderAPIKey {
	cloned := input
	cloned.Scopes = slices.Clone(input.Scopes)
	if input.LastUsedAt != nil {
		cloned.LastUsedAt = timePtr(*input.LastUsedAt)
	}
	if input.RevokedAt != nil {
		cloned.RevokedAt = timePtr(*input.RevokedAt)
	}
	return cloned
}

func timePtr(value time.Time) *time.Time {
	cloned := value
	return &cloned
}

func timePtrOrNil(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	return timePtr(*value)
}

func hashAPIKey(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func randomHex(numBytes int) string {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	return hex.EncodeToString(buf)
}

func validateProviderInput(input Provider) error {
	if strings.TrimSpace(input.DisplayName) == "" {
		return fmt.Errorf("%w: display_name must not be empty", ErrInvalidProviderInput)
	}
	if strings.TrimSpace(input.DefaultPayTo) == "" {
		return fmt.Errorf("%w: default_pay_to must not be empty", ErrInvalidProviderInput)
	}
	return nil
}

func requireActiveProvider(provider Provider) error {
	if provider.Status != ProviderStatusActive {
		return ErrProviderNotActive
	}
	return nil
}

func matchesSettlementQuery(item ledger.SettlementLedgerEntry, query LedgerQuery) bool {
	if query.SettlementStatus != "" && item.SettlementStatus != query.SettlementStatus {
		return false
	}
	if query.InterfaceID != "" && item.InterfaceID != query.InterfaceID {
		return false
	}
	if query.PaymentID != "" && item.PaymentID != query.PaymentID {
		return false
	}
	if query.RequestedAfter != nil && item.RequestedAt.Before(*query.RequestedAfter) {
		return false
	}
	if query.RequestedBefore != nil && item.RequestedAt.After(*query.RequestedBefore) {
		return false
	}
	return true
}

func matchesInvocationQuery(item ledger.InvocationRecord, query LedgerQuery) bool {
	if query.InterfaceID != "" && item.InterfaceID != query.InterfaceID {
		return false
	}
	if query.PaymentID != "" && item.PaymentID != query.PaymentID {
		return false
	}
	return true
}

func matchesPaymentResultQuery(item ledger.PaymentResult, query LedgerQuery, settlements []ledger.SettlementLedgerEntry) bool {
	if query.InterfaceID != "" && item.InterfaceID != query.InterfaceID {
		return false
	}
	if query.PaymentID != "" && item.PaymentID != query.PaymentID {
		return false
	}
	if query.SettlementStatus == "" && query.RequestedAfter == nil && query.RequestedBefore == nil {
		return true
	}
	for _, settlement := range settlements {
		if settlement.PaymentID == item.PaymentID {
			return true
		}
	}
	return false
}

func matchesAuditQuery(event audit.Event, query AuditQuery) bool {
	if query.EventType != "" && event.Type != query.EventType {
		return false
	}
	if query.InterfaceID != "" && event.InterfaceID != query.InterfaceID {
		return false
	}
	if query.PaymentID != "" && event.PaymentID != query.PaymentID {
		return false
	}
	if query.CreatedAfter != nil && event.CreatedAt.Before(*query.CreatedAfter) {
		return false
	}
	if query.CreatedBefore != nil && event.CreatedAt.After(*query.CreatedBefore) {
		return false
	}
	return true
}

func settlementQueryNeedsPaymentJoin(query LedgerQuery) bool {
	return query.SettlementStatus != "" || query.RequestedAfter != nil || query.RequestedBefore != nil
}

func limitProviders(items []Provider, limit int) []Provider {
	if limit > 0 && len(items) > limit {
		return items[:limit]
	}
	return items
}

func limitInvocations(items []ledger.InvocationRecord, limit int) []ledger.InvocationRecord {
	if limit > 0 && len(items) > limit {
		return items[:limit]
	}
	return items
}

func limitSettlements(items []ledger.SettlementLedgerEntry, limit int) []ledger.SettlementLedgerEntry {
	if limit > 0 && len(items) > limit {
		return items[:limit]
	}
	return items
}

func limitAuditEvents(items []audit.Event, limit int) []audit.Event {
	if limit > 0 && len(items) > limit {
		return items[:limit]
	}
	return items
}

func limitPaymentResults(items []PaymentResultView, limit int) []PaymentResultView {
	if limit > 0 && len(items) > limit {
		return items[:limit]
	}
	return items
}

func paymentResultView(item ledger.PaymentResult) PaymentResultView {
	return PaymentResultView{
		PaymentID:       item.PaymentID,
		ProviderID:      item.ProviderID,
		InterfaceID:     item.InterfaceID,
		RequestDigest:   item.RequestDigest,
		BuyerHTTPStatus: item.BuyerHTTPStatus,
		RetentionClass:  item.RetentionClass,
		RetainUntil:     timePtrOrNil(item.RetainUntil),
		CreatedAt:       item.CreatedAt,
		UpdatedAt:       item.UpdatedAt,
	}
}
