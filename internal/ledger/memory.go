package ledger

import (
	"context"
	"sort"
	"sync"
	"time"
)

// MemoryStore is the dev-only synchronous in-memory ledger implementation.
type MemoryStore struct {
	mu          sync.RWMutex
	invocations map[string]InvocationRecord
	settlements map[string]SettlementLedgerEntry
	results     map[string]PaymentResult
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		invocations: make(map[string]InvocationRecord),
		settlements: make(map[string]SettlementLedgerEntry),
		results:     make(map[string]PaymentResult),
	}
}

func (s *MemoryStore) ReserveSettlement(_ context.Context, entry SettlementLedgerEntry) (ReserveSettlementResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	key := entry.PaymentID
	if key == "" {
		key = entry.LedgerID
	}
	existing, ok := s.settlements[key]
	if !ok {
		s.settlements[key] = entry
		return ReserveSettlementResult{Reserved: true}, nil
	}
	sameRequest := existing.RequestDigest == "" || entry.RequestDigest == "" || existing.RequestDigest == entry.RequestDigest
	if sameRequest &&
		((existing.SettlementStatus == "not_started" && existing.FulfillmentStatus == "failed") ||
			PendingReservationExpired(existing, time.Now().UTC())) {
		s.settlements[key] = entry
		return ReserveSettlementResult{Reserved: true}, nil
	}
	return ReserveSettlementResult{
		Reserved: false,
		Existing: existing,
	}, nil
}

func (s *MemoryStore) RecordInvocation(_ context.Context, record InvocationRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.invocations[record.InvocationID] = record
	return nil
}

func (s *MemoryStore) RecordSettlement(_ context.Context, entry SettlementLedgerEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	key := entry.PaymentID
	if key == "" {
		key = entry.LedgerID
	}
	s.settlements[key] = entry
	return nil
}

func (s *MemoryStore) RecordPaymentResult(_ context.Context, result PaymentResult) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.results[result.PaymentID] = result
	return nil
}

func (s *MemoryStore) RecordSettlementWithResult(_ context.Context, entry SettlementLedgerEntry, result PaymentResult) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	key := entry.PaymentID
	if key == "" {
		key = entry.LedgerID
	}
	s.settlements[key] = entry
	s.results[result.PaymentID] = result
	return nil
}

func (s *MemoryStore) GetPaymentResult(_ context.Context, paymentID string) (PaymentResult, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result, ok := s.results[paymentID]
	if !ok {
		return PaymentResult{}, ErrPaymentResultNotFound
	}
	return clonePaymentResult(result), nil
}

func (s *MemoryStore) GetSettlement(_ context.Context, paymentID string) (SettlementLedgerEntry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entry, ok := s.settlements[paymentID]
	if !ok {
		return SettlementLedgerEntry{}, ErrSettlementNotFound
	}
	return entry, nil
}

func (s *MemoryStore) PurgeExpiredPaymentResults(_ context.Context, before time.Time, limit int) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if limit <= 0 {
		limit = len(s.results)
	}
	removed := 0
	for paymentID, result := range s.results {
		if removed >= limit {
			break
		}
		if result.RetainUntil == nil || result.RetainUntil.IsZero() {
			continue
		}
		if result.RetainUntil.After(before) {
			continue
		}
		delete(s.results, paymentID)
		removed++
	}
	return removed, nil
}

func (s *MemoryStore) ListInvocations(providerID string) []InvocationRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()

	items := make([]InvocationRecord, 0)
	for _, item := range s.invocations {
		if item.ProviderID == providerID {
			items = append(items, item)
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].UpdatedAt.After(items[j].UpdatedAt)
		}
		return items[i].CreatedAt.After(items[j].CreatedAt)
	})
	return items
}

func (s *MemoryStore) ListSettlements(providerID string) []SettlementLedgerEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()

	items := make([]SettlementLedgerEntry, 0)
	for _, item := range s.settlements {
		if item.ProviderID == providerID {
			items = append(items, item)
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].RequestedAt.Equal(items[j].RequestedAt) {
			return items[i].ResolvedAt.After(items[j].ResolvedAt)
		}
		return items[i].RequestedAt.After(items[j].RequestedAt)
	})
	return items
}

func (s *MemoryStore) ListPaymentResults(providerID string) []PaymentResult {
	s.mu.RLock()
	defer s.mu.RUnlock()

	items := make([]PaymentResult, 0)
	for _, item := range s.results {
		if item.ProviderID == providerID {
			items = append(items, clonePaymentResult(item))
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].UpdatedAt.Equal(items[j].UpdatedAt) {
			return items[i].CreatedAt.After(items[j].CreatedAt)
		}
		return items[i].UpdatedAt.After(items[j].UpdatedAt)
	})
	return items
}

func clonePaymentResult(result PaymentResult) PaymentResult {
	result.ResponseBody = append([]byte(nil), result.ResponseBody...)
	if result.ResponseHeaders != nil {
		result.ResponseHeaders = result.ResponseHeaders.Clone()
	}
	if result.RetainUntil != nil {
		retainUntil := *result.RetainUntil
		result.RetainUntil = &retainUntil
	}
	return result
}
