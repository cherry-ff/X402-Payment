package ledger

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestMemoryStoreListsProviderEntriesSortedDesc(t *testing.T) {
	store := NewMemoryStore()
	older := time.Date(2026, 3, 14, 10, 0, 0, 0, time.UTC)
	newer := older.Add(time.Minute)

	if err := store.RecordInvocation(context.Background(), InvocationRecord{
		InvocationID: "inv_old",
		ProviderID:   "prov_a",
		CreatedAt:    older,
		UpdatedAt:    older,
	}); err != nil {
		t.Fatalf("record old invocation: %v", err)
	}
	if err := store.RecordInvocation(context.Background(), InvocationRecord{
		InvocationID: "inv_new",
		ProviderID:   "prov_a",
		CreatedAt:    newer,
		UpdatedAt:    newer,
	}); err != nil {
		t.Fatalf("record new invocation: %v", err)
	}
	if err := store.RecordInvocation(context.Background(), InvocationRecord{
		InvocationID: "inv_other",
		ProviderID:   "prov_b",
		CreatedAt:    newer,
		UpdatedAt:    newer,
	}); err != nil {
		t.Fatalf("record unrelated invocation: %v", err)
	}

	if err := store.RecordSettlement(context.Background(), SettlementLedgerEntry{
		LedgerID:    "set_old",
		PaymentID:   "pay_old",
		ProviderID:  "prov_a",
		RequestedAt: older,
		ResolvedAt:  older,
		Amount:      "1000",
	}); err != nil {
		t.Fatalf("record old settlement: %v", err)
	}
	if err := store.RecordSettlement(context.Background(), SettlementLedgerEntry{
		LedgerID:    "set_new",
		PaymentID:   "pay_new",
		ProviderID:  "prov_a",
		RequestedAt: newer,
		ResolvedAt:  newer,
		Amount:      "2000",
	}); err != nil {
		t.Fatalf("record new settlement: %v", err)
	}

	invocations := store.ListInvocations("prov_a")
	if len(invocations) != 2 {
		t.Fatalf("expected 2 invocations, got %d", len(invocations))
	}
	if invocations[0].InvocationID != "inv_new" {
		t.Fatalf("expected latest invocation first, got %q", invocations[0].InvocationID)
	}

	settlements := store.ListSettlements("prov_a")
	if len(settlements) != 2 {
		t.Fatalf("expected 2 settlements, got %d", len(settlements))
	}
	if settlements[0].PaymentID != "pay_new" {
		t.Fatalf("expected latest settlement first, got %q", settlements[0].PaymentID)
	}
}

func TestMemoryStoreStoresPaymentResults(t *testing.T) {
	store := NewMemoryStore()
	now := time.Date(2026, 3, 15, 10, 0, 0, 0, time.UTC)
	result := PaymentResult{
		PaymentID:       "pay_1",
		ProviderID:      "prov_a",
		InterfaceID:     "weather.v1.current",
		RequestDigest:   "digest_1",
		BuyerHTTPStatus: 200,
		ResponseHeaders: http.Header{"Content-Type": []string{"application/json"}},
		ResponseBody:    []byte(`{"ok":true}`),
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	if err := store.RecordPaymentResult(context.Background(), result); err != nil {
		t.Fatalf("record payment result: %v", err)
	}

	got, err := store.GetPaymentResult(context.Background(), "pay_1")
	if err != nil {
		t.Fatalf("get payment result: %v", err)
	}
	if got.BuyerHTTPStatus != 200 {
		t.Fatalf("expected status 200, got %d", got.BuyerHTTPStatus)
	}
	if string(got.ResponseBody) != `{"ok":true}` {
		t.Fatalf("unexpected response body: %s", string(got.ResponseBody))
	}
	if got.ResponseHeaders.Get("Content-Type") != "application/json" {
		t.Fatalf("unexpected content-type: %q", got.ResponseHeaders.Get("Content-Type"))
	}
}

func TestMemoryStorePurgesExpiredPaymentResults(t *testing.T) {
	store := NewMemoryStore()
	now := time.Date(2026, 3, 15, 10, 0, 0, 0, time.UTC)
	expiredAt := now.Add(-time.Minute)
	futureAt := now.Add(time.Hour)

	if err := store.RecordPaymentResult(context.Background(), PaymentResult{
		PaymentID:       "pay_expired",
		RetentionClass:  ResultRetentionEphemeral,
		RetainUntil:     &expiredAt,
		ResponseHeaders: make(http.Header),
		CreatedAt:       now,
		UpdatedAt:       now,
	}); err != nil {
		t.Fatalf("record expired result: %v", err)
	}
	if err := store.RecordPaymentResult(context.Background(), PaymentResult{
		PaymentID:       "pay_future",
		RetentionClass:  ResultRetentionEphemeral,
		RetainUntil:     &futureAt,
		ResponseHeaders: make(http.Header),
		CreatedAt:       now,
		UpdatedAt:       now,
	}); err != nil {
		t.Fatalf("record future result: %v", err)
	}
	if err := store.RecordPaymentResult(context.Background(), PaymentResult{
		PaymentID:       "pay_durable",
		RetentionClass:  ResultRetentionDurable,
		ResponseHeaders: make(http.Header),
		CreatedAt:       now,
		UpdatedAt:       now,
	}); err != nil {
		t.Fatalf("record durable result: %v", err)
	}

	removed, err := store.PurgeExpiredPaymentResults(context.Background(), now, 10)
	if err != nil {
		t.Fatalf("PurgeExpiredPaymentResults: %v", err)
	}
	if removed != 1 {
		t.Fatalf("expected 1 removed result, got %d", removed)
	}
	if _, err := store.GetPaymentResult(context.Background(), "pay_expired"); err != ErrPaymentResultNotFound {
		t.Fatalf("expected expired result to be removed, got %v", err)
	}
	if _, err := store.GetPaymentResult(context.Background(), "pay_future"); err != nil {
		t.Fatalf("expected future result to remain, got %v", err)
	}
	if _, err := store.GetPaymentResult(context.Background(), "pay_durable"); err != nil {
		t.Fatalf("expected durable result to remain, got %v", err)
	}
}

func TestMemoryStoreReserveSettlementTakesOverExpiredPendingEntry(t *testing.T) {
	store := NewMemoryStore()
	now := time.Now().UTC()
	expired := SettlementLedgerEntry{
		LedgerID:          "ledger_old",
		PaymentID:         "pay_takeover",
		ProviderID:        "prov_a",
		InterfaceID:       "checkout.v1.charge",
		RequestDigest:     "digest_old",
		SettlementStatus:  "pending",
		FulfillmentStatus: "not_started",
		RequestedAt:       now.Add(-PendingReservationLease - time.Second),
		ResolvedAt:        now.Add(-PendingReservationLease - time.Second),
	}
	if err := store.RecordSettlement(context.Background(), expired); err != nil {
		t.Fatalf("seed pending settlement: %v", err)
	}

	replacement := expired
	replacement.LedgerID = "ledger_new"
	replacement.RequestedAt = now
	replacement.ResolvedAt = now

	result, err := store.ReserveSettlement(context.Background(), replacement)
	if err != nil {
		t.Fatalf("ReserveSettlement: %v", err)
	}
	if !result.Reserved {
		t.Fatal("expected stale pending settlement to be reclaimable")
	}

	got, err := store.GetSettlement(context.Background(), "pay_takeover")
	if err != nil {
		t.Fatalf("GetSettlement: %v", err)
	}
	if got.RequestDigest != "digest_old" {
		t.Fatalf("expected replacement request_digest to stay bound, got %q", got.RequestDigest)
	}
}

func TestMemoryStoreReserveSettlementRejectsDigestChangeOnExpiredPendingEntry(t *testing.T) {
	store := NewMemoryStore()
	now := time.Now().UTC()
	expired := SettlementLedgerEntry{
		LedgerID:          "ledger_old",
		PaymentID:         "pay_conflict",
		ProviderID:        "prov_a",
		InterfaceID:       "checkout.v1.charge",
		RequestDigest:     "digest_old",
		SettlementStatus:  "pending",
		FulfillmentStatus: "not_started",
		RequestedAt:       now.Add(-PendingReservationLease - time.Second),
		ResolvedAt:        now.Add(-PendingReservationLease - time.Second),
	}
	if err := store.RecordSettlement(context.Background(), expired); err != nil {
		t.Fatalf("seed pending settlement: %v", err)
	}

	replacement := expired
	replacement.RequestDigest = "digest_new"
	replacement.RequestedAt = now
	replacement.ResolvedAt = now

	result, err := store.ReserveSettlement(context.Background(), replacement)
	if err != nil {
		t.Fatalf("ReserveSettlement: %v", err)
	}
	if result.Reserved {
		t.Fatal("expected different request_digest to be rejected")
	}
	if result.Existing.RequestDigest != "digest_old" {
		t.Fatalf("expected existing request_digest digest_old, got %q", result.Existing.RequestDigest)
	}
}
