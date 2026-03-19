package ledger

import (
	"context"
	"time"
)

type ReserveSettlementResult struct {
	Reserved bool
	Existing SettlementLedgerEntry
}

// LedgerWriter is the narrow seam that can later move from sync MySQL writes to async publishing.
type LedgerWriter interface {
	ReserveSettlement(ctx context.Context, entry SettlementLedgerEntry) (ReserveSettlementResult, error)
	RecordInvocation(ctx context.Context, record InvocationRecord) error
	RecordSettlement(ctx context.Context, entry SettlementLedgerEntry) error
	RecordPaymentResult(ctx context.Context, result PaymentResult) error
	RecordSettlementWithResult(ctx context.Context, entry SettlementLedgerEntry, result PaymentResult) error
	GetPaymentResult(ctx context.Context, paymentID string) (PaymentResult, error)
	GetSettlement(ctx context.Context, paymentID string) (SettlementLedgerEntry, error)
	PurgeExpiredPaymentResults(ctx context.Context, before time.Time, limit int) (int, error)
}
