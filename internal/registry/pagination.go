package registry

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/captain/x402-payment/internal/audit"
	"github.com/captain/x402-payment/internal/ledger"
)

type providerCursor struct {
	CreatedAt  time.Time `json:"created_at"`
	ProviderID string    `json:"provider_id"`
}

type auditCursor struct {
	CreatedAt time.Time `json:"created_at"`
	EventID   int64     `json:"event_id"`
}

type settlementCursor struct {
	RequestedAt time.Time `json:"requested_at"`
	LedgerID    string    `json:"ledger_id"`
}

func EncodeProviderCursor(provider Provider) string {
	return encodeCursor(providerCursor{
		CreatedAt:  provider.CreatedAt.UTC(),
		ProviderID: provider.ProviderID,
	})
}

func DecodeProviderCursor(raw string) (time.Time, string, error) {
	var cursor providerCursor
	if err := decodeCursor(raw, &cursor); err != nil {
		return time.Time{}, "", err
	}
	if strings.TrimSpace(cursor.ProviderID) == "" {
		return time.Time{}, "", ErrInvalidCursor
	}
	return cursor.CreatedAt.UTC(), cursor.ProviderID, nil
}

func ProviderComesAfterCursor(provider Provider, cursorCreatedAt time.Time, cursorProviderID string) bool {
	createdAt := provider.CreatedAt.UTC()
	if createdAt.Before(cursorCreatedAt) {
		return true
	}
	if createdAt.After(cursorCreatedAt) {
		return false
	}
	return provider.ProviderID < cursorProviderID
}

func EncodeAuditCursor(event audit.Event) string {
	return encodeCursor(auditCursor{
		CreatedAt: event.CreatedAt.UTC(),
		EventID:   event.EventID,
	})
}

func DecodeAuditCursor(raw string) (time.Time, int64, error) {
	var cursor auditCursor
	if err := decodeCursor(raw, &cursor); err != nil {
		return time.Time{}, 0, err
	}
	if cursor.EventID <= 0 {
		return time.Time{}, 0, ErrInvalidCursor
	}
	return cursor.CreatedAt.UTC(), cursor.EventID, nil
}

func AuditEventComesAfterCursor(event audit.Event, cursorCreatedAt time.Time, cursorEventID int64) bool {
	createdAt := event.CreatedAt.UTC()
	if createdAt.Before(cursorCreatedAt) {
		return true
	}
	if createdAt.After(cursorCreatedAt) {
		return false
	}
	return event.EventID < cursorEventID
}

func EncodeSettlementCursor(entry ledger.SettlementLedgerEntry) string {
	return encodeCursor(settlementCursor{
		RequestedAt: entry.RequestedAt.UTC(),
		LedgerID:    entry.LedgerID,
	})
}

func DecodeSettlementCursor(raw string) (time.Time, string, error) {
	var cursor settlementCursor
	if err := decodeCursor(raw, &cursor); err != nil {
		return time.Time{}, "", err
	}
	if strings.TrimSpace(cursor.LedgerID) == "" {
		return time.Time{}, "", ErrInvalidCursor
	}
	return cursor.RequestedAt.UTC(), cursor.LedgerID, nil
}

func SettlementComesAfterCursor(entry ledger.SettlementLedgerEntry, cursorRequestedAt time.Time, cursorLedgerID string) bool {
	requestedAt := entry.RequestedAt.UTC()
	if requestedAt.Before(cursorRequestedAt) {
		return true
	}
	if requestedAt.After(cursorRequestedAt) {
		return false
	}
	return entry.LedgerID < cursorLedgerID
}

func encodeCursor(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(encoded)
}

func decodeCursor(raw string, out any) error {
	if strings.TrimSpace(raw) == "" {
		return ErrInvalidCursor
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return fmt.Errorf("%w: invalid base64 cursor", ErrInvalidCursor)
	}
	if err := json.Unmarshal(decoded, out); err != nil {
		return fmt.Errorf("%w: invalid cursor payload", ErrInvalidCursor)
	}
	return nil
}
