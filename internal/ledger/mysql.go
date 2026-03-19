package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// MySQLStore is the Phase 1 synchronous ledger implementation.
type MySQLStore struct {
	db *sql.DB
}

type execContext interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func NewMySQLStore(db *sql.DB) *MySQLStore {
	return &MySQLStore{db: db}
}

func (s *MySQLStore) ReserveSettlement(ctx context.Context, entry SettlementLedgerEntry) (ReserveSettlementResult, error) {
	if s == nil || s.db == nil {
		return ReserveSettlementResult{Reserved: true}, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ReserveSettlementResult{}, err
	}
	defer func() {
		if tx != nil {
			_ = tx.Rollback()
		}
	}()

	result, err := tx.ExecContext(ctx, `
		INSERT INTO settlement_ledger_entries (
			ledger_id,
			payment_id,
			provider_id,
			interface_id,
			request_digest,
			recovery_key_hash,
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
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
			payment_id = payment_id
	`,
		entry.LedgerID,
		entry.PaymentID,
		entry.ProviderID,
		entry.InterfaceID,
		entry.RequestDigest,
		entry.RecoveryKeyHash,
		entry.ProviderOperationID,
		entry.SettlementStatus,
		entry.FulfillmentStatus,
		entry.Payer,
		entry.PayTo,
		entry.Amount,
		entry.Asset,
		entry.Network,
		entry.FacilitatorURL,
		entry.TxHash,
		entry.RequestedAt,
		entry.ResolvedAt,
		entry.ErrorDetail,
	)
	if err != nil {
		return ReserveSettlementResult{}, err
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return ReserveSettlementResult{}, err
	}
	if rowsAffected == 1 {
		if err := tx.Commit(); err != nil {
			return ReserveSettlementResult{}, err
		}
		tx = nil
		return ReserveSettlementResult{Reserved: true}, nil
	}

	existing, err := getSettlementForUpdate(ctx, tx, entry.PaymentID)
	if err != nil {
		return ReserveSettlementResult{}, err
	}
	sameRequest := existing.RequestDigest == "" || entry.RequestDigest == "" || existing.RequestDigest == entry.RequestDigest
	if sameRequest &&
		((existing.SettlementStatus == "not_started" && existing.FulfillmentStatus == "failed") ||
			PendingReservationExpired(existing, time.Now().UTC())) {
		if _, err := tx.ExecContext(ctx, `
			UPDATE settlement_ledger_entries
			SET
				ledger_id = ?,
				provider_id = ?,
				interface_id = ?,
				request_digest = ?,
				recovery_key_hash = ?,
				provider_operation_id = ?,
				settlement_status = ?,
				fulfillment_status = ?,
				payer = ?,
				pay_to = ?,
				amount = ?,
				asset = ?,
				network = ?,
				facilitator_url = ?,
				tx_hash = ?,
				requested_at = ?,
				resolved_at = ?,
				error_detail = ?
			WHERE payment_id = ?
		`,
			entry.LedgerID,
			entry.ProviderID,
			entry.InterfaceID,
			entry.RequestDigest,
			entry.RecoveryKeyHash,
			entry.ProviderOperationID,
			entry.SettlementStatus,
			entry.FulfillmentStatus,
			entry.Payer,
			entry.PayTo,
			entry.Amount,
			entry.Asset,
			entry.Network,
			entry.FacilitatorURL,
			entry.TxHash,
			entry.RequestedAt,
			entry.ResolvedAt,
			entry.ErrorDetail,
			entry.PaymentID,
		); err != nil {
			return ReserveSettlementResult{}, err
		}
		if err := tx.Commit(); err != nil {
			return ReserveSettlementResult{}, err
		}
		tx = nil
		return ReserveSettlementResult{Reserved: true}, nil
	}

	if err := tx.Commit(); err != nil {
		return ReserveSettlementResult{}, err
	}
	tx = nil
	return ReserveSettlementResult{
		Reserved: false,
		Existing: existing,
	}, nil
}

func (s *MySQLStore) RecordInvocation(ctx context.Context, record InvocationRecord) error {
	if s == nil || s.db == nil {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO invocation_records (
			invocation_id,
			payment_id,
			provider_id,
			interface_id,
			request_digest,
			settlement_status,
			fulfillment_status,
			upstream_http_status,
			buyer_http_status,
			tx_hash,
			error_code,
			error_detail,
			created_at,
			updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
			payment_id = VALUES(payment_id),
			provider_id = VALUES(provider_id),
			interface_id = VALUES(interface_id),
			request_digest = VALUES(request_digest),
			settlement_status = VALUES(settlement_status),
			fulfillment_status = VALUES(fulfillment_status),
			upstream_http_status = VALUES(upstream_http_status),
			buyer_http_status = VALUES(buyer_http_status),
			tx_hash = VALUES(tx_hash),
			error_code = VALUES(error_code),
			error_detail = VALUES(error_detail),
			updated_at = VALUES(updated_at)
	`,
		record.InvocationID,
		record.PaymentID,
		record.ProviderID,
		record.InterfaceID,
		record.RequestDigest,
		record.SettlementStatus,
		record.FulfillmentStatus,
		record.UpstreamHTTPStatus,
		record.BuyerHTTPStatus,
		record.TxHash,
		record.ErrorCode,
		record.ErrorDetail,
		record.CreatedAt,
		record.UpdatedAt,
	)
	return err
}

func recordSettlementWithExec(ctx context.Context, execer execContext, entry SettlementLedgerEntry) error {
	_, err := execer.ExecContext(ctx, `
		INSERT INTO settlement_ledger_entries (
			ledger_id,
			payment_id,
			provider_id,
			interface_id,
			request_digest,
			recovery_key_hash,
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
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
			ledger_id = VALUES(ledger_id),
			provider_id = VALUES(provider_id),
			interface_id = VALUES(interface_id),
			request_digest = VALUES(request_digest),
			recovery_key_hash = VALUES(recovery_key_hash),
			provider_operation_id = VALUES(provider_operation_id),
			settlement_status = VALUES(settlement_status),
			fulfillment_status = VALUES(fulfillment_status),
			payer = VALUES(payer),
			pay_to = VALUES(pay_to),
			amount = VALUES(amount),
			asset = VALUES(asset),
			network = VALUES(network),
			facilitator_url = VALUES(facilitator_url),
			tx_hash = VALUES(tx_hash),
			requested_at = VALUES(requested_at),
			resolved_at = VALUES(resolved_at),
			error_detail = VALUES(error_detail)
	`,
		entry.LedgerID,
		entry.PaymentID,
		entry.ProviderID,
		entry.InterfaceID,
		entry.RequestDigest,
		entry.RecoveryKeyHash,
		entry.ProviderOperationID,
		entry.SettlementStatus,
		entry.FulfillmentStatus,
		entry.Payer,
		entry.PayTo,
		entry.Amount,
		entry.Asset,
		entry.Network,
		entry.FacilitatorURL,
		entry.TxHash,
		entry.RequestedAt,
		entry.ResolvedAt,
		entry.ErrorDetail,
	)
	return err
}

func (s *MySQLStore) RecordSettlement(ctx context.Context, entry SettlementLedgerEntry) error {
	if s == nil || s.db == nil {
		return nil
	}
	return recordSettlementWithExec(ctx, s.db, entry)
}

func recordPaymentResultWithExec(ctx context.Context, execer execContext, result PaymentResult) error {
	headersJSON, err := json.Marshal(result.ResponseHeaders)
	if err != nil {
		return err
	}
	_, err = execer.ExecContext(ctx, `
		INSERT INTO payment_result_cache (
			payment_id,
			provider_id,
			interface_id,
			request_digest,
			buyer_http_status,
			response_headers,
			response_body,
			retention_class,
			retain_until,
			created_at,
			updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
			provider_id = VALUES(provider_id),
			interface_id = VALUES(interface_id),
			request_digest = VALUES(request_digest),
			buyer_http_status = VALUES(buyer_http_status),
			response_headers = VALUES(response_headers),
			response_body = VALUES(response_body),
			retention_class = VALUES(retention_class),
			retain_until = VALUES(retain_until),
			updated_at = VALUES(updated_at)
	`,
		result.PaymentID,
		result.ProviderID,
		result.InterfaceID,
		result.RequestDigest,
		result.BuyerHTTPStatus,
		string(headersJSON),
		result.ResponseBody,
		result.RetentionClass,
		result.RetainUntil,
		result.CreatedAt,
		result.UpdatedAt,
	)
	return err
}

func (s *MySQLStore) RecordPaymentResult(ctx context.Context, result PaymentResult) error {
	if s == nil || s.db == nil {
		return nil
	}
	return recordPaymentResultWithExec(ctx, s.db, result)
}

func (s *MySQLStore) RecordSettlementWithResult(ctx context.Context, entry SettlementLedgerEntry, result PaymentResult) error {
	if s == nil || s.db == nil {
		return nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if tx != nil {
			_ = tx.Rollback()
		}
	}()

	if err := recordSettlementWithExec(ctx, tx, entry); err != nil {
		return err
	}
	if err := recordPaymentResultWithExec(ctx, tx, result); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	tx = nil
	return nil
}

func (s *MySQLStore) GetPaymentResult(ctx context.Context, paymentID string) (PaymentResult, error) {
	if s == nil || s.db == nil {
		return PaymentResult{}, ErrPaymentResultNotFound
	}
	var result PaymentResult
	var headersJSON string
	var retainUntil sql.NullTime
	err := s.db.QueryRowContext(ctx, `
		SELECT
			payment_id,
			provider_id,
			interface_id,
			request_digest,
			buyer_http_status,
			response_headers,
			response_body,
			retention_class,
			retain_until,
			created_at,
			updated_at
		FROM payment_result_cache
		WHERE payment_id = ?
		LIMIT 1
	`, paymentID).Scan(
		&result.PaymentID,
		&result.ProviderID,
		&result.InterfaceID,
		&result.RequestDigest,
		&result.BuyerHTTPStatus,
		&headersJSON,
		&result.ResponseBody,
		&result.RetentionClass,
		&retainUntil,
		&result.CreatedAt,
		&result.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return PaymentResult{}, ErrPaymentResultNotFound
	}
	if err != nil {
		return PaymentResult{}, err
	}
	if headersJSON == "" {
		result.ResponseHeaders = make(http.Header)
		if retainUntil.Valid {
			retainAt := retainUntil.Time
			result.RetainUntil = &retainAt
		}
		return result, nil
	}
	result.ResponseHeaders = make(http.Header)
	if err := json.Unmarshal([]byte(headersJSON), &result.ResponseHeaders); err != nil {
		return PaymentResult{}, err
	}
	if retainUntil.Valid {
		retainAt := retainUntil.Time
		result.RetainUntil = &retainAt
	}
	return result, nil
}

func (s *MySQLStore) PurgeExpiredPaymentResults(ctx context.Context, before time.Time, limit int) (int, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	if limit <= 0 {
		limit = 500
	}
	result, err := s.db.ExecContext(ctx, `
		DELETE FROM payment_result_cache
		WHERE retain_until IS NOT NULL AND retain_until <= ?
		ORDER BY retain_until ASC
		LIMIT ?
	`, before, limit)
	if err != nil {
		return 0, err
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	return int(rowsAffected), nil
}

func (s *MySQLStore) GetSettlement(ctx context.Context, paymentID string) (SettlementLedgerEntry, error) {
	if s == nil || s.db == nil {
		return SettlementLedgerEntry{}, ErrSettlementNotFound
	}
	entry, err := getSettlement(ctx, s.db, paymentID)
	if errors.Is(err, sql.ErrNoRows) {
		return SettlementLedgerEntry{}, ErrSettlementNotFound
	}
	return entry, err
}

func getSettlementForUpdate(ctx context.Context, tx *sql.Tx, paymentID string) (SettlementLedgerEntry, error) {
	return scanSettlement(ctx, tx.QueryRowContext(ctx, `
		SELECT
			ledger_id,
			payment_id,
			provider_id,
			interface_id,
			request_digest,
			recovery_key_hash,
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
		WHERE payment_id = ?
		LIMIT 1
		FOR UPDATE
	`, paymentID))
}

func getSettlement(ctx context.Context, db *sql.DB, paymentID string) (SettlementLedgerEntry, error) {
	return scanSettlement(ctx, db.QueryRowContext(ctx, `
		SELECT
			ledger_id,
			payment_id,
			provider_id,
			interface_id,
			request_digest,
			recovery_key_hash,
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
		WHERE payment_id = ?
		LIMIT 1
	`, paymentID))
}

type settlementScanner interface {
	Scan(dest ...any) error
}

func scanSettlement(_ context.Context, row settlementScanner) (SettlementLedgerEntry, error) {
	var entry SettlementLedgerEntry
	err := row.Scan(
		&entry.LedgerID,
		&entry.PaymentID,
		&entry.ProviderID,
		&entry.InterfaceID,
		&entry.RequestDigest,
		&entry.RecoveryKeyHash,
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
	)
	return entry, err
}
