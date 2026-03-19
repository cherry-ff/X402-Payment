package reconcile

import (
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/captain/x402-payment/internal/audit"
)

func TestServiceListUnknown(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	service := NewService(db, audit.NewMySQLSink(nil))
	now := time.Now().UTC()

	mock.ExpectQuery(regexp.QuoteMeta(`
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
		AND provider_id = ?
		ORDER BY requested_at DESC
	`)).
		WithArgs("prov_1").
		WillReturnRows(sqlmock.NewRows([]string{
			"ledger_id", "payment_id", "provider_id", "interface_id", "request_digest",
			"settlement_status", "fulfillment_status", "payer", "pay_to", "amount", "asset",
			"network", "facilitator_url", "tx_hash", "requested_at", "resolved_at", "error_detail",
		}).AddRow(
			"led_1", "pay_1", "prov_1", "weather.v1.current", "req_1",
			"unknown", "succeeded", "0xpayer", "0xpayto", "1000", "usdc",
			"eip155:84532", "http://facilitator", "", now, now, "timeout",
		))

	items, err := service.ListUnknown(t.Context(), "prov_1")
	if err != nil {
		t.Fatalf("ListUnknown: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(items))
	}
	if items[0].PaymentID != "pay_1" {
		t.Fatalf("expected payment pay_1, got %q", items[0].PaymentID)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestServiceResolveUnknownToSettled(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	service := NewService(db, audit.NewMySQLSink(nil))
	now := time.Now().UTC()

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`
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
	`)).
		WithArgs("pay_1").
		WillReturnRows(sqlmock.NewRows([]string{
			"ledger_id", "payment_id", "provider_id", "interface_id", "request_digest",
			"settlement_status", "fulfillment_status", "payer", "pay_to", "amount", "asset",
			"network", "facilitator_url", "tx_hash", "requested_at", "resolved_at", "error_detail",
		}).AddRow(
			"led_1", "pay_1", "prov_1", "weather.v1.current", "req_1",
			"unknown", "succeeded", "0xpayer", "0xpayto", "1000", "usdc",
			"eip155:84532", "http://facilitator", "", now, now, "timeout",
		))
	mock.ExpectExec(regexp.QuoteMeta(`
		UPDATE settlement_ledger_entries
		SET settlement_status = ?, tx_hash = ?, resolved_at = ?, error_detail = ?
		WHERE payment_id = ? AND settlement_status = 'unknown'
	`)).
		WithArgs("settled", "0xtxhash", sqlmock.AnyArg(), "", "pay_1").
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta(`
		UPDATE invocation_records
		SET settlement_status = ?, tx_hash = ?, error_code = ?, error_detail = ?, updated_at = ?
		WHERE payment_id = ? AND settlement_status = 'unknown'
	`)).
		WithArgs("settled", "0xtxhash", "", "", sqlmock.AnyArg(), "pay_1").
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	entry, err := service.Resolve(t.Context(), "pay_1", "settled", "0xtxhash", "")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if entry.SettlementStatus != "settled" {
		t.Fatalf("expected settled status, got %q", entry.SettlementStatus)
	}
	if entry.TxHash != "0xtxhash" {
		t.Fatalf("expected tx hash to be updated, got %q", entry.TxHash)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestServiceListProviderManagedPending(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	service := NewService(db, audit.NewMySQLSink(nil))
	now := time.Now().UTC()

	mock.ExpectQuery(regexp.QuoteMeta(`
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
	`)).
		WithArgs(25).
		WillReturnRows(sqlmock.NewRows([]string{
			"ledger_id", "payment_id", "provider_id", "interface_id", "request_digest", "provider_operation_id",
			"settlement_status", "fulfillment_status", "payer", "pay_to", "amount", "asset",
			"network", "facilitator_url", "tx_hash", "requested_at", "resolved_at", "error_detail",
		}).AddRow(
			"led_1", "pay_1", "prov_1", "checkout.v1.charge", "req_1", "op_1",
			"settled", "unknown", "0xpayer", "0xpayto", "1000", "usdc",
			"eip155:84532", "http://facilitator", "0xtx", now, now, "provider timeout",
		))

	items, err := service.ListProviderManagedPending(t.Context(), 25)
	if err != nil {
		t.Fatalf("ListProviderManagedPending: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(items))
	}
	if items[0].ProviderOperationID != "op_1" {
		t.Fatalf("expected provider operation id op_1, got %q", items[0].ProviderOperationID)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestServiceExpirePending(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	service := NewService(db, audit.NewMySQLSink(nil))
	now := time.Now().UTC()
	cutoff := now.Add(-time.Minute)

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`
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
	`)).
		WithArgs(cutoff, 10).
		WillReturnRows(sqlmock.NewRows([]string{
			"ledger_id", "payment_id", "provider_id", "interface_id", "request_digest",
			"settlement_status", "fulfillment_status", "payer", "pay_to", "amount", "asset",
			"network", "facilitator_url", "tx_hash", "requested_at", "resolved_at", "error_detail",
		}).AddRow(
			"led_1", "pay_1", "prov_1", "weather.v1.current", "req_1",
			"pending", "not_started", "0xpayer", "0xpayto", "1000", "usdc",
			"eip155:84532", "http://facilitator", "", now.Add(-2*time.Minute), time.Time{}, "",
		))
	mock.ExpectExec(regexp.QuoteMeta(`
			UPDATE settlement_ledger_entries
			SET settlement_status = 'not_started', fulfillment_status = 'failed', resolved_at = ?, error_detail = ?
			WHERE payment_id = ? AND settlement_status = 'pending'
		`)).
		WithArgs(sqlmock.AnyArg(), pendingReservationExpiredDetail, "pay_1").
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta(`
			UPDATE invocation_records
			SET settlement_status = 'not_started', fulfillment_status = 'failed', error_code = ?, error_detail = ?, updated_at = ?
			WHERE payment_id = ? AND settlement_status = 'pending'
		`)).
		WithArgs(pendingReservationExpiredDetail, pendingReservationExpiredDetail, sqlmock.AnyArg(), "pay_1").
		WillReturnResult(sqlmock.NewResult(1, 0))
	mock.ExpectCommit()

	items, err := service.ExpirePending(t.Context(), cutoff, 10)
	if err != nil {
		t.Fatalf("ExpirePending: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 expired pending item, got %d", len(items))
	}
	if items[0].SettlementStatus != "not_started" || items[0].FulfillmentStatus != "failed" {
		t.Fatalf("unexpected expired pending state: %+v", items[0])
	}
	if items[0].ErrorDetail != pendingReservationExpiredDetail {
		t.Fatalf("expected pending expiration detail, got %q", items[0].ErrorDetail)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestNormalizeResolutionInputRejectsSettledWithoutTxHash(t *testing.T) {
	if _, _, _, err := normalizeResolutionInput("settled", "", ""); err != ErrResolutionTxHashRequired {
		t.Fatalf("expected ErrResolutionTxHashRequired, got %v", err)
	}
}
