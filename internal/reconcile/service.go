package reconcile

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/captain/x402-payment/internal/audit"
	"github.com/captain/x402-payment/internal/ledger"
)

var (
	ErrUnknownSettlementNotFound   = errors.New("unknown settlement not found")
	ErrUnsupportedResolutionStatus = errors.New("unsupported resolution status")
	ErrResolutionTxHashRequired    = errors.New("tx_hash is required when resolving to settled")
)

const pendingReservationExpiredDetail = "pending_reservation_expired"

type Service struct {
	db        *sql.DB
	auditSink audit.AuditSink
}

func NewService(db *sql.DB, auditSink audit.AuditSink) *Service {
	return &Service{db: db, auditSink: auditSink}
}

func (s *Service) ListUnknown(ctx context.Context, providerID string) ([]ledger.SettlementLedgerEntry, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("reconcile service is not configured")
	}

	query := `
		SELECT
			ledger_id,
			payment_id,
			provider_id,
			interface_id,
			request_digest,
			settlement_status,
			fulfillment_status,
			payer,
			pay_to,
			amount,
			asset,
			network,
			facilitator_url,
			tx_hash,
			requested_at,
			resolved_at,
			error_detail
		FROM settlement_ledger_entries
		WHERE settlement_status = 'unknown'
	`
	args := []any{}
	if strings.TrimSpace(providerID) != "" {
		query += "\n\t\tAND provider_id = ?"
		args = append(args, providerID)
	}
	query += "\n\t\tORDER BY requested_at DESC"

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]ledger.SettlementLedgerEntry, 0)
	for rows.Next() {
		var entry ledger.SettlementLedgerEntry
		if err := rows.Scan(
			&entry.LedgerID,
			&entry.PaymentID,
			&entry.ProviderID,
			&entry.InterfaceID,
			&entry.RequestDigest,
			&entry.SettlementStatus,
			&entry.FulfillmentStatus,
			&entry.Payer,
			&entry.PayTo,
			&entry.Amount,
			&entry.Asset,
			&entry.Network,
			&entry.FacilitatorURL,
			&entry.TxHash,
			&entry.RequestedAt,
			&entry.ResolvedAt,
			&entry.ErrorDetail,
		); err != nil {
			return nil, err
		}
		items = append(items, entry)
	}
	return items, rows.Err()
}

func (s *Service) ListProviderManagedPending(ctx context.Context, limit int) ([]ledger.SettlementLedgerEntry, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("reconcile service is not configured")
	}
	if limit <= 0 {
		limit = 50
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT
			ledger_id,
			payment_id,
			provider_id,
			interface_id,
			request_digest,
			provider_operation_id,
			settlement_status,
			fulfillment_status,
			payer,
			pay_to,
			amount,
			asset,
			network,
			facilitator_url,
			tx_hash,
			requested_at,
			resolved_at,
			error_detail
		FROM settlement_ledger_entries
		WHERE settlement_status = 'settled' AND fulfillment_status = 'unknown'
		ORDER BY resolved_at ASC, requested_at ASC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]ledger.SettlementLedgerEntry, 0)
	for rows.Next() {
		var entry ledger.SettlementLedgerEntry
		if err := rows.Scan(
			&entry.LedgerID,
			&entry.PaymentID,
			&entry.ProviderID,
			&entry.InterfaceID,
			&entry.RequestDigest,
			&entry.ProviderOperationID,
			&entry.SettlementStatus,
			&entry.FulfillmentStatus,
			&entry.Payer,
			&entry.PayTo,
			&entry.Amount,
			&entry.Asset,
			&entry.Network,
			&entry.FacilitatorURL,
			&entry.TxHash,
			&entry.RequestedAt,
			&entry.ResolvedAt,
			&entry.ErrorDetail,
		); err != nil {
			return nil, err
		}
		items = append(items, entry)
	}
	return items, rows.Err()
}

func (s *Service) ListExpiredPending(ctx context.Context, providerID string, olderThan time.Time, limit int) ([]ledger.SettlementLedgerEntry, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("reconcile service is not configured")
	}
	if limit <= 0 {
		limit = 100
	}

	query := `
		SELECT
			ledger_id,
			payment_id,
			provider_id,
			interface_id,
			request_digest,
			settlement_status,
			fulfillment_status,
			payer,
			pay_to,
			amount,
			asset,
			network,
			facilitator_url,
			tx_hash,
			requested_at,
			resolved_at,
			error_detail
		FROM settlement_ledger_entries
		WHERE settlement_status = 'pending' AND requested_at <= ?
	`
	args := []any{olderThan.UTC()}
	if strings.TrimSpace(providerID) != "" {
		query += "\n\t\tAND provider_id = ?"
		args = append(args, providerID)
	}
	query += "\n\t\tORDER BY requested_at ASC\n\t\tLIMIT ?"
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]ledger.SettlementLedgerEntry, 0)
	for rows.Next() {
		var entry ledger.SettlementLedgerEntry
		if err := rows.Scan(
			&entry.LedgerID,
			&entry.PaymentID,
			&entry.ProviderID,
			&entry.InterfaceID,
			&entry.RequestDigest,
			&entry.SettlementStatus,
			&entry.FulfillmentStatus,
			&entry.Payer,
			&entry.PayTo,
			&entry.Amount,
			&entry.Asset,
			&entry.Network,
			&entry.FacilitatorURL,
			&entry.TxHash,
			&entry.RequestedAt,
			&entry.ResolvedAt,
			&entry.ErrorDetail,
		); err != nil {
			return nil, err
		}
		items = append(items, entry)
	}
	return items, rows.Err()
}

func (s *Service) ExpirePending(ctx context.Context, olderThan time.Time, limit int) ([]ledger.SettlementLedgerEntry, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("reconcile service is not configured")
	}
	if limit <= 0 {
		limit = 100
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		if tx != nil {
			_ = tx.Rollback()
		}
	}()

	rows, err := tx.QueryContext(ctx, `
		SELECT
			ledger_id,
			payment_id,
			provider_id,
			interface_id,
			request_digest,
			settlement_status,
			fulfillment_status,
			payer,
			pay_to,
			amount,
			asset,
			network,
			facilitator_url,
			tx_hash,
			requested_at,
			resolved_at,
			error_detail
		FROM settlement_ledger_entries
		WHERE settlement_status = 'pending' AND requested_at <= ?
		ORDER BY requested_at ASC
		LIMIT ?
		FOR UPDATE
	`, olderThan.UTC(), limit)
	if err != nil {
		return nil, err
	}

	items := make([]ledger.SettlementLedgerEntry, 0)
	for rows.Next() {
		var entry ledger.SettlementLedgerEntry
		if err := rows.Scan(
			&entry.LedgerID,
			&entry.PaymentID,
			&entry.ProviderID,
			&entry.InterfaceID,
			&entry.RequestDigest,
			&entry.SettlementStatus,
			&entry.FulfillmentStatus,
			&entry.Payer,
			&entry.PayTo,
			&entry.Amount,
			&entry.Asset,
			&entry.Network,
			&entry.FacilitatorURL,
			&entry.TxHash,
			&entry.RequestedAt,
			&entry.ResolvedAt,
			&entry.ErrorDetail,
		); err != nil {
			_ = rows.Close()
			return nil, err
		}
		items = append(items, entry)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	if len(items) == 0 {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		tx = nil
		return []ledger.SettlementLedgerEntry{}, nil
	}

	now := time.Now().UTC()
	for i := range items {
		if _, err := tx.ExecContext(ctx, `
			UPDATE settlement_ledger_entries
			SET settlement_status = 'not_started', fulfillment_status = 'failed', resolved_at = ?, error_detail = ?
			WHERE payment_id = ? AND settlement_status = 'pending'
		`, now, pendingReservationExpiredDetail, items[i].PaymentID); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE invocation_records
			SET settlement_status = 'not_started', fulfillment_status = 'failed', error_code = ?, error_detail = ?, updated_at = ?
			WHERE payment_id = ? AND settlement_status = 'pending'
		`, pendingReservationExpiredDetail, pendingReservationExpiredDetail, now, items[i].PaymentID); err != nil {
			return nil, err
		}
		items[i].SettlementStatus = "not_started"
		items[i].FulfillmentStatus = "failed"
		items[i].ResolvedAt = now
		items[i].ErrorDetail = pendingReservationExpiredDetail
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	tx = nil

	if s.auditSink != nil {
		for _, item := range items {
			_ = s.auditSink.Append(ctx, audit.Event{
				Type:        audit.EventPendingReservationExpired,
				ProviderID:  item.ProviderID,
				InterfaceID: item.InterfaceID,
				PaymentID:   item.PaymentID,
				Payload:     fmt.Sprintf(`{"requested_at":%q,"expired_after_seconds":%d}`, item.RequestedAt.UTC().Format(time.RFC3339Nano), int(ledger.PendingReservationLease/time.Second)),
				CreatedAt:   now,
			})
		}
	}

	return items, nil
}

func (s *Service) Resolve(ctx context.Context, paymentID, status, txHash, errorDetail string) (ledger.SettlementLedgerEntry, error) {
	if s == nil || s.db == nil {
		return ledger.SettlementLedgerEntry{}, fmt.Errorf("reconcile service is not configured")
	}

	normalizedStatus, normalizedTxHash, normalizedErrorDetail, err := normalizeResolutionInput(status, txHash, errorDetail)
	if err != nil {
		return ledger.SettlementLedgerEntry{}, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ledger.SettlementLedgerEntry{}, err
	}
	defer func() {
		if tx != nil {
			_ = tx.Rollback()
		}
	}()

	entry, err := getUnknownSettlementForUpdate(ctx, tx, paymentID)
	if err != nil {
		return ledger.SettlementLedgerEntry{}, err
	}

	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `
		UPDATE settlement_ledger_entries
		SET settlement_status = ?, tx_hash = ?, resolved_at = ?, error_detail = ?
		WHERE payment_id = ? AND settlement_status = 'unknown'
	`, normalizedStatus, normalizedTxHash, now, normalizedErrorDetail, paymentID); err != nil {
		return ledger.SettlementLedgerEntry{}, err
	}

	errorCode := ""
	if normalizedStatus == "failed" {
		errorCode = "manual_reconcile_failed"
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE invocation_records
		SET settlement_status = ?, tx_hash = ?, error_code = ?, error_detail = ?, updated_at = ?
		WHERE payment_id = ? AND settlement_status = 'unknown'
	`, normalizedStatus, normalizedTxHash, errorCode, normalizedErrorDetail, now, paymentID); err != nil {
		return ledger.SettlementLedgerEntry{}, err
	}

	if err := tx.Commit(); err != nil {
		return ledger.SettlementLedgerEntry{}, err
	}
	tx = nil

	entry.SettlementStatus = normalizedStatus
	entry.TxHash = normalizedTxHash
	entry.ResolvedAt = now
	entry.ErrorDetail = normalizedErrorDetail

	if s.auditSink != nil {
		_ = s.auditSink.Append(ctx, audit.Event{
			Type:        audit.EventSettlementReconciled,
			ProviderID:  entry.ProviderID,
			InterfaceID: entry.InterfaceID,
			PaymentID:   entry.PaymentID,
			Payload:     fmt.Sprintf(`{"status":%q,"tx_hash":%q}`, normalizedStatus, normalizedTxHash),
			CreatedAt:   now,
		})
	}

	return entry, nil
}

func normalizeResolutionInput(status, txHash, errorDetail string) (string, string, string, error) {
	normalizedStatus := strings.ToLower(strings.TrimSpace(status))
	normalizedTxHash := strings.TrimSpace(txHash)
	normalizedErrorDetail := strings.TrimSpace(errorDetail)

	switch normalizedStatus {
	case "settled":
		if normalizedTxHash == "" {
			return "", "", "", ErrResolutionTxHashRequired
		}
		return normalizedStatus, normalizedTxHash, "", nil
	case "failed":
		if normalizedErrorDetail == "" {
			normalizedErrorDetail = "manually_marked_failed"
		}
		return normalizedStatus, "", normalizedErrorDetail, nil
	default:
		return "", "", "", ErrUnsupportedResolutionStatus
	}
}

func getUnknownSettlementForUpdate(ctx context.Context, tx *sql.Tx, paymentID string) (ledger.SettlementLedgerEntry, error) {
	var entry ledger.SettlementLedgerEntry
	err := tx.QueryRowContext(ctx, `
		SELECT
			ledger_id,
			payment_id,
			provider_id,
			interface_id,
			request_digest,
			settlement_status,
			fulfillment_status,
			payer,
			pay_to,
			amount,
			asset,
			network,
			facilitator_url,
			tx_hash,
			requested_at,
			resolved_at,
			error_detail
		FROM settlement_ledger_entries
		WHERE payment_id = ? AND settlement_status = 'unknown'
		LIMIT 1
		FOR UPDATE
	`, paymentID).Scan(
		&entry.LedgerID,
		&entry.PaymentID,
		&entry.ProviderID,
		&entry.InterfaceID,
		&entry.RequestDigest,
		&entry.SettlementStatus,
		&entry.FulfillmentStatus,
		&entry.Payer,
		&entry.PayTo,
		&entry.Amount,
		&entry.Asset,
		&entry.Network,
		&entry.FacilitatorURL,
		&entry.TxHash,
		&entry.RequestedAt,
		&entry.ResolvedAt,
		&entry.ErrorDetail,
	)
	if err == sql.ErrNoRows {
		return ledger.SettlementLedgerEntry{}, ErrUnknownSettlementNotFound
	}
	return entry, err
}
