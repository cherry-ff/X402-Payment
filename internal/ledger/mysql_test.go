package ledger

import (
	"encoding/json"
	"net/http"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestMySQLStoreRecordInvocation(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	store := NewMySQLStore(db)
	now := time.Now().UTC()
	record := InvocationRecord{
		InvocationID:       "inv_1",
		PaymentID:          "pay_1",
		ProviderID:         "prov_1",
		InterfaceID:        "weather.v1.current",
		RequestDigest:      "digest_1",
		SettlementStatus:   "settled",
		FulfillmentStatus:  "succeeded",
		UpstreamHTTPStatus: 200,
		BuyerHTTPStatus:    200,
		TxHash:             "0xtx",
		ErrorCode:          "",
		ErrorDetail:        "",
		CreatedAt:          now,
		UpdatedAt:          now,
	}

	mock.ExpectExec(regexp.QuoteMeta(`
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
	`)).
		WithArgs(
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
		).
		WillReturnResult(sqlmock.NewResult(1, 1))

	if err := store.RecordInvocation(t.Context(), record); err != nil {
		t.Fatalf("RecordInvocation: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestMySQLStoreReserveSettlementCreatesNewEntry(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	store := NewMySQLStore(db)
	entry := testSettlementEntry(time.Now().UTC())

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`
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
	`)).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	result, err := store.ReserveSettlement(t.Context(), entry)
	if err != nil {
		t.Fatalf("ReserveSettlement: %v", err)
	}
	if !result.Reserved {
		t.Fatal("expected settlement to be reserved")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestMySQLStoreReserveSettlementReturnsExistingProcessedEntry(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	store := NewMySQLStore(db)
	entry := testSettlementEntry(time.Now().UTC())

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`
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
	`)).
		WillReturnResult(sqlmock.NewResult(1, 0))
	mock.ExpectQuery(regexp.QuoteMeta(`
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
	`)).
		WithArgs(entry.PaymentID).
		WillReturnRows(sqlmock.NewRows([]string{
			"ledger_id", "payment_id", "provider_id", "interface_id", "request_digest", "recovery_key_hash", "provider_operation_id",
			"settlement_status", "fulfillment_status", "payer", "pay_to", "amount", "asset",
			"network", "facilitator_url", "tx_hash", "requested_at", "resolved_at", "error_detail",
		}).AddRow(
			entry.LedgerID, entry.PaymentID, entry.ProviderID, entry.InterfaceID, entry.RequestDigest, entry.RecoveryKeyHash, entry.ProviderOperationID,
			"settled", "succeeded", entry.Payer, entry.PayTo, entry.Amount, entry.Asset,
			entry.Network, entry.FacilitatorURL, "0xtx", entry.RequestedAt, entry.ResolvedAt, "",
		))
	mock.ExpectCommit()

	result, err := store.ReserveSettlement(t.Context(), entry)
	if err != nil {
		t.Fatalf("ReserveSettlement: %v", err)
	}
	if result.Reserved {
		t.Fatal("expected processed settlement to block reserve")
	}
	if result.Existing.SettlementStatus != "settled" {
		t.Fatalf("expected existing settled status, got %q", result.Existing.SettlementStatus)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestMySQLStoreReserveSettlementReopensFailedPreSettlementEntry(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	store := NewMySQLStore(db)
	entry := testSettlementEntry(time.Now().UTC())

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`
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
	`)).
		WillReturnResult(sqlmock.NewResult(1, 0))
	mock.ExpectQuery(regexp.QuoteMeta(`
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
	`)).
		WithArgs(entry.PaymentID).
		WillReturnRows(sqlmock.NewRows([]string{
			"ledger_id", "payment_id", "provider_id", "interface_id", "request_digest", "recovery_key_hash", "provider_operation_id",
			"settlement_status", "fulfillment_status", "payer", "pay_to", "amount", "asset",
			"network", "facilitator_url", "tx_hash", "requested_at", "resolved_at", "error_detail",
		}).AddRow(
			entry.LedgerID, entry.PaymentID, entry.ProviderID, entry.InterfaceID, entry.RequestDigest, entry.RecoveryKeyHash, entry.ProviderOperationID,
			"not_started", "failed", entry.Payer, entry.PayTo, entry.Amount, entry.Asset,
			entry.Network, entry.FacilitatorURL, "", entry.RequestedAt, entry.ResolvedAt, "provider failed",
		))
	mock.ExpectExec(regexp.QuoteMeta(`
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
		`)).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	result, err := store.ReserveSettlement(t.Context(), entry)
	if err != nil {
		t.Fatalf("ReserveSettlement: %v", err)
	}
	if !result.Reserved {
		t.Fatal("expected failed pre-settlement entry to be reservable again")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestMySQLStoreReserveSettlementReclaimsExpiredPendingEntry(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	store := NewMySQLStore(db)
	now := time.Now().UTC()
	entry := testSettlementEntry(now)

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`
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
	`)).
		WillReturnResult(sqlmock.NewResult(1, 0))
	mock.ExpectQuery(regexp.QuoteMeta(`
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
	`)).
		WithArgs(entry.PaymentID).
		WillReturnRows(sqlmock.NewRows([]string{
			"ledger_id", "payment_id", "provider_id", "interface_id", "request_digest", "recovery_key_hash", "provider_operation_id",
			"settlement_status", "fulfillment_status", "payer", "pay_to", "amount", "asset",
			"network", "facilitator_url", "tx_hash", "requested_at", "resolved_at", "error_detail",
		}).AddRow(
			entry.LedgerID, entry.PaymentID, entry.ProviderID, entry.InterfaceID, entry.RequestDigest, entry.RecoveryKeyHash, entry.ProviderOperationID,
			"pending", "not_started", entry.Payer, entry.PayTo, entry.Amount, entry.Asset,
			entry.Network, entry.FacilitatorURL, "", now.Add(-PendingReservationLease-time.Second), now.Add(-PendingReservationLease-time.Second), "",
		))
	mock.ExpectExec(regexp.QuoteMeta(`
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
		`)).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	result, err := store.ReserveSettlement(t.Context(), entry)
	if err != nil {
		t.Fatalf("ReserveSettlement: %v", err)
	}
	if !result.Reserved {
		t.Fatal("expected expired pending settlement to be reservable again")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestMySQLStoreRecordSettlement(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	store := NewMySQLStore(db)
	now := time.Now().UTC()
	entry := SettlementLedgerEntry{
		LedgerID:            "ledger_1",
		PaymentID:           "pay_1",
		ProviderID:          "prov_1",
		InterfaceID:         "weather.v1.current",
		RequestDigest:       "digest_1",
		ProviderOperationID: "op_1",
		SettlementStatus:    "settled",
		FulfillmentStatus:   "succeeded",
		Payer:               "0xpayer",
		PayTo:               "0xpayto",
		Amount:              "1000",
		Asset:               "0xasset",
		Network:             "eip155:84532",
		FacilitatorURL:      "https://example.com/facilitator",
		TxHash:              "0xtx",
		RequestedAt:         now,
		ResolvedAt:          now,
		ErrorDetail:         "",
	}

	mock.ExpectExec(regexp.QuoteMeta(`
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
	`)).
		WithArgs(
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
		).
		WillReturnResult(sqlmock.NewResult(1, 1))

	if err := store.RecordSettlement(t.Context(), entry); err != nil {
		t.Fatalf("RecordSettlement: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestMySQLStoreRecordAndGetPaymentResult(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	store := NewMySQLStore(db)
	now := time.Now().UTC()
	headers := http.Header{
		"Content-Type":      []string{"application/json"},
		"Payment-Response":  []string{"abc"},
		"X-X402-Payment-Id": []string{"pay_1"},
	}
	headersJSON, err := json.Marshal(headers)
	if err != nil {
		t.Fatalf("marshal headers: %v", err)
	}
	result := PaymentResult{
		PaymentID:       "pay_1",
		ProviderID:      "prov_1",
		InterfaceID:     "weather.v1.current",
		RequestDigest:   "digest_1",
		BuyerHTTPStatus: 200,
		ResponseHeaders: headers,
		ResponseBody:    []byte(`{"ok":true}`),
		RetentionClass:  ResultRetentionEphemeral,
		RetainUntil:     ptrTime(now.Add(24 * time.Hour)),
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	mock.ExpectExec(regexp.QuoteMeta(`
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
	`)).
		WithArgs(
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
		).
		WillReturnResult(sqlmock.NewResult(1, 1))

	if err := store.RecordPaymentResult(t.Context(), result); err != nil {
		t.Fatalf("RecordPaymentResult: %v", err)
	}

	mock.ExpectQuery(regexp.QuoteMeta(`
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
	`)).
		WithArgs("pay_1").
		WillReturnRows(sqlmock.NewRows([]string{
			"payment_id", "provider_id", "interface_id", "request_digest", "buyer_http_status",
			"response_headers", "response_body", "retention_class", "retain_until", "created_at", "updated_at",
		}).AddRow(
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
		))

	got, err := store.GetPaymentResult(t.Context(), "pay_1")
	if err != nil {
		t.Fatalf("GetPaymentResult: %v", err)
	}
	if got.ResponseHeaders.Get("Content-Type") != "application/json" {
		t.Fatalf("unexpected content-type: %q", got.ResponseHeaders.Get("Content-Type"))
	}
	if string(got.ResponseBody) != `{"ok":true}` {
		t.Fatalf("unexpected result body: %s", string(got.ResponseBody))
	}
	if got.RetentionClass != ResultRetentionEphemeral {
		t.Fatalf("unexpected retention class: %q", got.RetentionClass)
	}
	if got.RetainUntil == nil || !got.RetainUntil.Equal(*result.RetainUntil) {
		t.Fatalf("unexpected retain_until: %#v", got.RetainUntil)
	}

	mock.ExpectQuery(regexp.QuoteMeta(`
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
	`)).
		WithArgs("pay_1").
		WillReturnRows(sqlmock.NewRows([]string{
			"ledger_id", "payment_id", "provider_id", "interface_id", "request_digest", "recovery_key_hash", "provider_operation_id",
			"settlement_status", "fulfillment_status", "payer", "pay_to", "amount", "asset",
			"network", "facilitator_url", "tx_hash", "requested_at", "resolved_at", "error_detail",
		}).AddRow(
			"ledger_1", "pay_1", "prov_1", "weather.v1.current", "digest_1", "recover_1", "op_1",
			"settled", "succeeded", "0xpayer", "0xpayto", "1000", "0xasset",
			"eip155:84532", "https://example.com/facilitator", "0xtx", now, now, "",
		))

	settlement, err := store.GetSettlement(t.Context(), "pay_1")
	if err != nil {
		t.Fatalf("GetSettlement: %v", err)
	}
	if settlement.SettlementStatus != "settled" {
		t.Fatalf("unexpected settlement status: %q", settlement.SettlementStatus)
	}
	if settlement.RecoveryKeyHash != "recover_1" {
		t.Fatalf("unexpected recovery key hash: %q", settlement.RecoveryKeyHash)
	}
	if settlement.ProviderOperationID != "op_1" {
		t.Fatalf("unexpected provider operation id: %q", settlement.ProviderOperationID)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestMySQLStoreRecordSettlementWithResult(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	store := NewMySQLStore(db)
	now := time.Now().UTC()
	entry := SettlementLedgerEntry{
		LedgerID:            "ledger_1",
		PaymentID:           "pay_1",
		ProviderID:          "prov_1",
		InterfaceID:         "weather.v1.current",
		RequestDigest:       "digest_1",
		RecoveryKeyHash:     "recovery_1",
		ProviderOperationID: "op_1",
		SettlementStatus:    "settled",
		FulfillmentStatus:   "succeeded",
		Payer:               "0xpayer",
		PayTo:               "0xpayto",
		Amount:              "1000",
		Asset:               "0xasset",
		Network:             "eip155:84532",
		FacilitatorURL:      "https://example.com/facilitator",
		TxHash:              "0xtx",
		RequestedAt:         now,
		ResolvedAt:          now,
	}
	headers := http.Header{
		"Content-Type": []string{"application/json"},
	}
	headersJSON, err := json.Marshal(headers)
	if err != nil {
		t.Fatalf("marshal headers: %v", err)
	}
	result := PaymentResult{
		PaymentID:       "pay_1",
		ProviderID:      "prov_1",
		InterfaceID:     "weather.v1.current",
		RequestDigest:   "digest_1",
		BuyerHTTPStatus: 200,
		ResponseHeaders: headers,
		ResponseBody:    []byte(`{"ok":true}`),
		RetentionClass:  ResultRetentionDurable,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`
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
	`)).
		WithArgs(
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
		).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta(`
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
	`)).
		WithArgs(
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
		).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	if err := store.RecordSettlementWithResult(t.Context(), entry, result); err != nil {
		t.Fatalf("RecordSettlementWithResult: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestMySQLStorePurgeExpiredPaymentResults(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	store := NewMySQLStore(db)
	before := time.Now().UTC()

	mock.ExpectExec(regexp.QuoteMeta(`
		DELETE FROM payment_result_cache
		WHERE retain_until IS NOT NULL AND retain_until <= ?
		ORDER BY retain_until ASC
		LIMIT ?
	`)).
		WithArgs(before, 25).
		WillReturnResult(sqlmock.NewResult(0, 3))

	removed, err := store.PurgeExpiredPaymentResults(t.Context(), before, 25)
	if err != nil {
		t.Fatalf("PurgeExpiredPaymentResults: %v", err)
	}
	if removed != 3 {
		t.Fatalf("expected 3 removed rows, got %d", removed)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func testSettlementEntry(now time.Time) SettlementLedgerEntry {
	return SettlementLedgerEntry{
		LedgerID:            "ledger_1",
		PaymentID:           "pay_1",
		ProviderID:          "prov_1",
		InterfaceID:         "weather.v1.current",
		RequestDigest:       "digest_1",
		RecoveryKeyHash:     "recover_1",
		ProviderOperationID: "op_1",
		SettlementStatus:    "pending",
		FulfillmentStatus:   "not_started",
		Payer:               "0xpayer",
		PayTo:               "0xpayto",
		Amount:              "1000",
		Asset:               "0xasset",
		Network:             "eip155:84532",
		FacilitatorURL:      "https://example.com/facilitator",
		TxHash:              "",
		RequestedAt:         now,
		ResolvedAt:          now,
		ErrorDetail:         "",
	}
}

func ptrTime(value time.Time) *time.Time {
	return &value
}
