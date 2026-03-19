package registry

import (
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/captain/x402-payment/internal/audit"
	"github.com/captain/x402-payment/internal/ledger"
)

func TestMySQLRouteIndexMatch(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	index := NewMySQLRouteIndex(db)
	now := time.Now().UTC()
	mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT
			route_id,
			provider_id,
			interface_id,
			version,
			method,
			path_pattern,
			route_config,
			adapter_type,
			execution_policy,
			price,
			network,
			asset,
			pay_to,
			upstream_target,
			timeout_ms,
			compiled_at
		FROM published_routes
		WHERE method = ? AND path_pattern = ?
		LIMIT 1
	`)).
		WithArgs("GET", "/relay/providers/weather/v1/current").
		WillReturnRows(sqlmock.NewRows([]string{
			"route_id", "provider_id", "interface_id", "version", "method", "path_pattern",
			"route_config", "adapter_type", "execution_policy", "price", "network", "asset",
			"pay_to", "upstream_target", "timeout_ms", "compiled_at",
		}).AddRow(
			"prov_1:weather.v1.current:v1",
			"prov_1",
			"weather.v1.current",
			"v1",
			"GET",
			"/relay/providers/weather/v1/current",
			"{}",
			"http_proxy",
			"proxy_after_verify",
			"1000",
			"eip155:84532",
			"0xasset",
			"0xpayto",
			"https://api.example.com/weather",
			8000,
			now,
		))

	route, err := index.Match(t.Context(), "GET", "/relay/providers/weather/v1/current")
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	if route.RouteID == "" {
		t.Fatal("expected route id")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestMySQLRouteIndexListByProvider(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	index := NewMySQLRouteIndex(db)
	now := time.Now().UTC()
	mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT
			route_id,
			provider_id,
			interface_id,
			version,
			method,
			path_pattern,
			route_config,
			adapter_type,
			execution_policy,
			price,
			network,
			asset,
			pay_to,
			upstream_target,
			timeout_ms,
			compiled_at
		FROM published_routes
		WHERE provider_id = ?
		ORDER BY compiled_at DESC, route_id DESC
	`)).
		WithArgs("prov_1").
		WillReturnRows(sqlmock.NewRows([]string{
			"route_id", "provider_id", "interface_id", "version", "method", "path_pattern",
			"route_config", "adapter_type", "execution_policy", "price", "network", "asset",
			"pay_to", "upstream_target", "timeout_ms", "compiled_at",
		}).AddRow(
			"prov_1:weather.v1.current:v1",
			"prov_1",
			"weather.v1.current",
			"v1",
			"GET",
			"/relay/providers/weather/v1/current",
			"{}",
			"http_proxy",
			"proxy_after_verify",
			"1000",
			"eip155:84532",
			"0xasset",
			"0xpayto",
			"https://api.example.com/weather",
			8000,
			now,
		))

	routes, err := index.ListByProvider(t.Context(), "prov_1")
	if err != nil {
		t.Fatalf("ListByProvider: %v", err)
	}
	if len(routes) != 1 {
		t.Fatalf("expected 1 route, got %d", len(routes))
	}
	if routes[0].TimeoutMS != 8000 {
		t.Fatalf("expected timeout_ms 8000, got %d", routes[0].TimeoutMS)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestMySQLRouteIndexRemove(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	index := NewMySQLRouteIndex(db)
	mock.ExpectExec(regexp.QuoteMeta(`
		DELETE FROM published_routes
		WHERE provider_id = ? AND interface_id = ?
	`)).
		WithArgs("prov_1", "weather.v1.current").
		WillReturnResult(sqlmock.NewResult(1, 1))

	if err := index.Remove(t.Context(), "prov_1", "weather.v1.current"); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestMySQLServiceCreateProviderAndAuthenticate(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	service := NewMySQLService(db, nil, audit.NewMySQLSink(nil))
	input := Provider{
		DisplayName:           "Weather Inc",
		DefaultPayTo:          "0x1111111111111111111111111111111111111111",
		AllowedPayToAddresses: []string{"0x1111111111111111111111111111111111111111"},
	}

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`
		INSERT INTO providers (
			provider_id,
			owner_id,
			display_name,
			status,
			default_network,
			default_asset,
			default_pay_to,
			allowed_pay_to_addresses,
			payout_mode,
			metadata,
			created_at,
			updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)).WillReturnResult(sqlmock.NewResult(1, 1))

	mock.ExpectExec(regexp.QuoteMeta(`
		INSERT INTO provider_api_keys (
			key_id,
			provider_id,
			label,
			api_key_hash,
			scopes,
			created_at,
			revoked_reason
		) VALUES (?, ?, ?, ?, ?, ?, ?)
	`)).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	provider, apiKey, err := service.CreateProvider(t.Context(), input)
	if err != nil {
		t.Fatalf("CreateProvider: %v", err)
	}
	if provider.ProviderID == "" || apiKey == "" {
		t.Fatal("expected provider id and api key")
	}

	mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT key_id, provider_id, scopes
		FROM provider_api_keys
		WHERE api_key_hash = ? AND revoked_at IS NULL
		LIMIT 1
	`)).
		WithArgs(hashAPIKey(apiKey)).
		WillReturnRows(sqlmock.NewRows([]string{"key_id", "provider_id", "scopes"}).AddRow("pk_1", provider.ProviderID, `["write"]`))

	mock.ExpectExec(regexp.QuoteMeta(`
		UPDATE provider_api_keys
		SET last_used_at = ?
		WHERE key_id = ? AND revoked_at IS NULL
	`)).
		WithArgs(sqlmock.AnyArg(), "pk_1").
		WillReturnResult(sqlmock.NewResult(1, 1))

	authenticated, err := service.AuthenticateProviderKey(t.Context(), apiKey)
	if err != nil {
		t.Fatalf("AuthenticateProviderKey: %v", err)
	}
	if authenticated.ProviderID != provider.ProviderID {
		t.Fatalf("expected provider %q, got %q", provider.ProviderID, authenticated.ProviderID)
	}
	if authenticated.KeyID != "pk_1" {
		t.Fatalf("expected key id pk_1, got %q", authenticated.KeyID)
	}
	if len(authenticated.Scopes) != 1 || authenticated.Scopes[0] != string(APIKeyScopeWrite) {
		t.Fatalf("expected write scope, got %#v", authenticated.Scopes)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestMySQLServiceCreateListAndRevokeAPIKey(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	service := NewMySQLService(db, nil, audit.NewMySQLSink(nil))
	now := time.Now().UTC()
	expectProviderLookup(mock, now)

	mock.ExpectExec(regexp.QuoteMeta(`
		INSERT INTO provider_api_keys (
			key_id,
			provider_id,
			label,
			api_key_hash,
			scopes,
			created_at,
			revoked_reason
		) VALUES (?, ?, ?, ?, ?, ?, ?)
	`)).WillReturnResult(sqlmock.NewResult(1, 1))

	createdKey, rawKey, err := service.CreateAPIKey(t.Context(), "prov_1", CreateAPIKeyInput{
		Label:  "observer",
		Scopes: []string{"read"},
	})
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	if createdKey.KeyID == "" || rawKey == "" {
		t.Fatal("expected key metadata and raw key")
	}

	expectProviderLookup(mock, now)
	mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT
			key_id,
			provider_id,
			label,
			scopes,
			created_at,
			last_used_at,
			revoked_at,
			revoked_reason
		FROM provider_api_keys
		WHERE provider_id = ?
		ORDER BY created_at DESC, key_id DESC
	`)).
		WithArgs("prov_1").
		WillReturnRows(sqlmock.NewRows([]string{
			"key_id", "provider_id", "label", "scopes", "created_at", "last_used_at", "revoked_at", "revoked_reason",
		}).AddRow(
			createdKey.KeyID, "prov_1", "observer", `["read"]`, now, nil, nil, "",
		).AddRow(
			"pk_default", "prov_1", "default", `["write"]`, now.Add(-time.Minute), nil, nil, "",
		))

	items, err := service.ListAPIKeys(t.Context(), "prov_1")
	if err != nil {
		t.Fatalf("ListAPIKeys: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 api keys, got %d", len(items))
	}

	expectProviderLookup(mock, now)
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT
			key_id,
			provider_id,
			label,
			scopes,
			created_at,
			last_used_at,
			revoked_at,
			revoked_reason
		FROM provider_api_keys
		WHERE provider_id = ?
		FOR UPDATE
	`)).
		WithArgs("prov_1").
		WillReturnRows(sqlmock.NewRows([]string{
			"key_id", "provider_id", "label", "scopes", "created_at", "last_used_at", "revoked_at", "revoked_reason",
		}).AddRow(
			"pk_default", "prov_1", "default", `["write"]`, now.Add(-time.Minute), nil, nil, "",
		).AddRow(
			createdKey.KeyID, "prov_1", "observer", `["read"]`, now, nil, nil, "",
		))
	mock.ExpectExec(regexp.QuoteMeta(`
		UPDATE provider_api_keys
		SET revoked_at = ?, revoked_reason = ?
		WHERE key_id = ? AND provider_id = ? AND revoked_at IS NULL
	`)).
		WithArgs(sqlmock.AnyArg(), "manual_revocation", createdKey.KeyID, "prov_1").
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	if err := service.RevokeAPIKey(t.Context(), "prov_1", createdKey.KeyID, ""); err != nil {
		t.Fatalf("RevokeAPIKey: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestMySQLServiceUpdateProviderStatusSuspendsRoutes(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	service := NewMySQLService(db, nil, audit.NewMySQLSink(nil))
	now := time.Now().UTC()

	mock.ExpectBegin()
	expectProviderLookupForUpdate(mock, now)
	mock.ExpectExec(regexp.QuoteMeta(`
		UPDATE providers
		SET status = ?, updated_at = ?
		WHERE provider_id = ?
	`)).
		WithArgs(ProviderStatusSuspended, sqlmock.AnyArg(), "prov_1").
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta(`
		DELETE FROM published_routes
		WHERE provider_id = ?
	`)).
		WithArgs("prov_1").
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta(`
			UPDATE paid_interface_manifests
			SET status = ?, updated_at = ?
			WHERE provider_id = ? AND status = ?
		`)).
		WithArgs(ManifestStatusSuspended, sqlmock.AnyArg(), "prov_1", ManifestStatusPublished).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	provider, err := service.UpdateProviderStatus(t.Context(), "prov_1", ProviderStatusSuspended)
	if err != nil {
		t.Fatalf("UpdateProviderStatus: %v", err)
	}
	if provider.Status != ProviderStatusSuspended {
		t.Fatalf("expected suspended status, got %q", provider.Status)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestMySQLServicePublishManifest(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	index := NewMySQLRouteIndex(db)
	publisher := NewPublisher(NewValidator("eip155:84532"), index)
	service := NewMySQLService(db, publisher, audit.NewMySQLSink(nil))
	now := time.Now().UTC()

	mock.ExpectBegin()
	expectProviderLookupForUpdate(mock, now)
	mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT
			interface_id,
			provider_id,
			version,
			title,
			description,
			public_method,
			public_path,
			upstream_mode,
			upstream_target,
			price,
			network,
			asset,
			pay_to,
			scheme,
			payment_identifier_required,
			interface_type,
			execution_mode,
			auth_mode,
			timeout_ms,
			request_schema,
			response_schema,
			status,
			extensions,
			created_at,
			updated_at
		FROM paid_interface_manifests
		WHERE provider_id = ? AND interface_id = ?
		ORDER BY updated_at DESC
		LIMIT 1
		FOR UPDATE
	`)).
		WithArgs("prov_1", "weather.v1.current").
		WillReturnRows(sqlmock.NewRows([]string{
			"interface_id", "provider_id", "version", "title", "description", "public_method", "public_path",
			"upstream_mode", "upstream_target", "price", "network", "asset", "pay_to", "scheme",
			"payment_identifier_required", "interface_type", "execution_mode", "auth_mode", "timeout_ms",
			"request_schema", "response_schema", "status", "extensions", "created_at", "updated_at",
		}).AddRow(
			"weather.v1.current", "prov_1", "v1", "Current Weather", "Returns current weather", "GET",
			"/relay/providers/weather/v1/current", "http", "https://api.example.com/weather", "1000",
			"eip155:84532", "0x036CbD53842c5426634e7929541eC2318f3dCF7e", "0x1111111111111111111111111111111111111111", "exact",
			true, "read_only", "proxy_after_verify", "none", 8000, "{}", "{}", "draft", "{}", now, now,
		))
	mock.ExpectExec(regexp.QuoteMeta(`
		DELETE FROM published_routes
		WHERE provider_id = ? AND interface_id = ?
	`)).
		WithArgs("prov_1", "weather.v1.current").
		WillReturnResult(sqlmock.NewResult(1, 0))
	mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT
			route_id,
			provider_id,
			interface_id,
			version,
			method,
			path_pattern,
			route_config,
			adapter_type,
			execution_policy,
			price,
			network,
			asset,
			pay_to,
			upstream_target,
			timeout_ms,
			compiled_at
		FROM published_routes
		WHERE method = ? AND path_pattern = ?
		LIMIT 1
		FOR UPDATE
	`)).
		WithArgs("GET", "/relay/providers/weather/v1/current").
		WillReturnRows(sqlmock.NewRows([]string{
			"route_id", "provider_id", "interface_id", "version", "method", "path_pattern",
			"route_config", "adapter_type", "execution_policy", "price", "network", "asset",
			"pay_to", "upstream_target", "timeout_ms", "compiled_at",
		}))
	mock.ExpectExec(regexp.QuoteMeta(`
		INSERT INTO published_routes (
			route_id,
			provider_id,
			interface_id,
			version,
			method,
			path_pattern,
			route_config,
			adapter_type,
			execution_policy,
			price,
			network,
			asset,
			pay_to,
			upstream_target,
			timeout_ms,
			compiled_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta(`
		UPDATE paid_interface_manifests
		SET status = ?, updated_at = ?
		WHERE provider_id = ? AND interface_id = ? AND version = ?
	`)).
		WithArgs(ManifestStatusPublished, sqlmock.AnyArg(), "prov_1", "weather.v1.current", "v1").
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	route, err := service.PublishManifest(t.Context(), "prov_1", "weather.v1.current")
	if err != nil {
		t.Fatalf("PublishManifest: %v", err)
	}
	if route.RouteID == "" {
		t.Fatal("expected route id")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestMySQLServiceUnpublishManifest(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	service := NewMySQLService(db, nil, audit.NewMySQLSink(nil))
	now := time.Now().UTC()

	expectProviderLookup(mock, now)
	mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT
			interface_id,
			provider_id,
			version,
			title,
			description,
			public_method,
			public_path,
			upstream_mode,
			upstream_target,
			price,
			network,
			asset,
			pay_to,
			scheme,
			payment_identifier_required,
			interface_type,
			execution_mode,
			auth_mode,
			timeout_ms,
			request_schema,
			response_schema,
			status,
			extensions,
			created_at,
			updated_at
		FROM paid_interface_manifests
		WHERE provider_id = ? AND interface_id = ?
		ORDER BY updated_at DESC
		LIMIT 1
	`)).
		WithArgs("prov_1", "weather.v1.current").
		WillReturnRows(sqlmock.NewRows([]string{
			"interface_id", "provider_id", "version", "title", "description", "public_method", "public_path",
			"upstream_mode", "upstream_target", "price", "network", "asset", "pay_to", "scheme",
			"payment_identifier_required", "interface_type", "execution_mode", "auth_mode", "timeout_ms",
			"request_schema", "response_schema", "status", "extensions", "created_at", "updated_at",
		}).AddRow(
			"weather.v1.current", "prov_1", "v1", "Current Weather", "Returns current weather", "GET",
			"/relay/providers/weather/v1/current", "http", "https://api.example.com/weather", "1000",
			"eip155:84532", "0x036CbD53842c5426634e7929541eC2318f3dCF7e", "0x1111111111111111111111111111111111111111", "exact",
			true, "read_only", "proxy_after_verify", "none", 8000, "{}", "{}", "published", "{}", now, now,
		))

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(`
		DELETE FROM published_routes
		WHERE provider_id = ? AND interface_id = ?
	`)).
		WithArgs("prov_1", "weather.v1.current").
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(regexp.QuoteMeta(`
		UPDATE paid_interface_manifests
		SET status = ?, updated_at = ?
		WHERE provider_id = ? AND interface_id = ? AND version = ?
	`)).
		WithArgs(ManifestStatusSuspended, sqlmock.AnyArg(), "prov_1", "weather.v1.current", "v1").
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()

	if err := service.UnpublishManifest(t.Context(), "prov_1", "weather.v1.current"); err != nil {
		t.Fatalf("UnpublishManifest: %v", err)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestMySQLServiceListProviderLedgerAndAudit(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	service := NewMySQLService(db, nil, audit.NewMySQLSink(nil))
	now := time.Now().UTC()

	expectProviderLookup(mock, now)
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
		WHERE provider_id = ?
		ORDER BY requested_at DESC, ledger_id DESC
	`)).
		WithArgs("prov_1").
		WillReturnRows(sqlmock.NewRows([]string{
			"ledger_id", "payment_id", "provider_id", "interface_id", "request_digest", "provider_operation_id",
			"settlement_status", "fulfillment_status", "payer", "pay_to", "amount", "asset",
			"network", "facilitator_url", "tx_hash", "requested_at", "resolved_at", "error_detail",
		}).AddRow(
			"ledger_1", "pay_1", "prov_1", "weather.v1.current", "digest_1", "op_pay_1",
			"settled", "succeeded", "0xpayer", "0xpayto", "1000", "0xasset",
			"eip155:84532", "https://facilitator.example", "0xtx", now, now, "",
		))
	mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT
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
		FROM invocation_records
		WHERE provider_id = ?
		ORDER BY created_at DESC
	`)).
		WithArgs("prov_1").
		WillReturnRows(sqlmock.NewRows([]string{
			"invocation_id", "payment_id", "provider_id", "interface_id", "request_digest",
			"settlement_status", "fulfillment_status", "upstream_http_status", "buyer_http_status",
			"tx_hash", "error_code", "error_detail", "created_at", "updated_at",
		}).AddRow(
			"inv_1", "pay_1", "prov_1", "weather.v1.current", "digest_1",
			"settled", "succeeded", 200, 200, "0xtx", "", "", now, now,
		))
	retainUntil := now.Add(24 * time.Hour)
	mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT
			payment_id,
			provider_id,
			interface_id,
			request_digest,
			buyer_http_status,
			retention_class,
			retain_until,
			created_at,
			updated_at
		FROM payment_result_cache
		WHERE provider_id = ?
		ORDER BY updated_at DESC
	`)).
		WithArgs("prov_1").
		WillReturnRows(sqlmock.NewRows([]string{
			"payment_id", "provider_id", "interface_id", "request_digest", "buyer_http_status",
			"retention_class", "retain_until", "created_at", "updated_at",
		}).AddRow(
			"pay_1", "prov_1", "weather.v1.current", "digest_1", 200,
			"ephemeral", retainUntil, now, now,
		))

	ledgerResult, err := service.ListProviderLedger(t.Context(), "prov_1", LedgerQuery{})
	if err != nil {
		t.Fatalf("ListProviderLedger: %v", err)
	}
	ledgerMap, ok := ledgerResult.(map[string]any)
	if !ok || ledgerMap["provider_id"] != "prov_1" {
		t.Fatalf("unexpected ledger result: %#v", ledgerResult)
	}
	if results, ok := ledgerMap["results"].([]PaymentResultView); !ok || len(results) != 1 || results[0].RetentionClass != "ephemeral" {
		t.Fatalf("unexpected ledger results: %#v", ledgerMap["results"])
	}

	expectProviderLookup(mock, now)
	mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT
			audit_event_id,
			event_type,
			provider_id,
			interface_id,
			payment_id,
			payload,
			created_at
		FROM audit_events
		WHERE provider_id = ?
		ORDER BY created_at DESC, audit_event_id DESC
	`)).
		WithArgs("prov_1").
		WillReturnRows(sqlmock.NewRows([]string{
			"audit_event_id", "event_type", "provider_id", "interface_id", "payment_id", "payload", "created_at",
		}).AddRow(
			7, audit.EventManifestPublished, "prov_1", "weather.v1.current", "pay_1", `{"ok":true}`, now,
		))

	auditResult, err := service.ListProviderAudit(t.Context(), "prov_1", AuditQuery{})
	if err != nil {
		t.Fatalf("ListProviderAudit: %v", err)
	}
	auditMap, ok := auditResult.(map[string]any)
	if !ok || auditMap["provider_id"] != "prov_1" {
		t.Fatalf("unexpected audit result: %#v", auditResult)
	}
	if events, ok := auditMap["events"].([]audit.Event); !ok || len(events) != 1 || events[0].EventID != 7 {
		t.Fatalf("unexpected audit events: %#v", auditMap["events"])
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestMySQLServiceListProviderLedgerWithCursor(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	service := NewMySQLService(db, nil, audit.NewMySQLSink(nil))
	now := time.Now().UTC()
	cursor := EncodeSettlementCursor(ledger.SettlementLedgerEntry{
		LedgerID:    "ledger_2",
		RequestedAt: now,
	})

	expectProviderLookup(mock, now)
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
		WHERE provider_id = ?
		AND (requested_at < ? OR (requested_at = ? AND ledger_id < ?))
		ORDER BY requested_at DESC, ledger_id DESC
		LIMIT ?
	`)).
		WithArgs("prov_1", now, now, "ledger_2", 2).
		WillReturnRows(sqlmock.NewRows([]string{
			"ledger_id", "payment_id", "provider_id", "interface_id", "request_digest", "provider_operation_id",
			"settlement_status", "fulfillment_status", "payer", "pay_to", "amount", "asset",
			"network", "facilitator_url", "tx_hash", "requested_at", "resolved_at", "error_detail",
		}).AddRow(
			"ledger_1", "pay_1", "prov_1", "weather.v1.current", "digest_1", "op_pay_1",
			"settled", "succeeded", "0xpayer", "0xpayto", "1000", "0xasset",
			"eip155:84532", "https://facilitator.example", "0xtx", now.Add(-time.Second), now.Add(-time.Second), "",
		))
	mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT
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
		FROM invocation_records
		WHERE provider_id = ?
		AND payment_id IN (?)
		ORDER BY created_at DESC
		LIMIT ?
	`)).
		WithArgs("prov_1", "pay_1", 2).
		WillReturnRows(sqlmock.NewRows([]string{
			"invocation_id", "payment_id", "provider_id", "interface_id", "request_digest",
			"settlement_status", "fulfillment_status", "upstream_http_status", "buyer_http_status",
			"tx_hash", "error_code", "error_detail", "created_at", "updated_at",
		}).AddRow(
			"inv_1", "pay_1", "prov_1", "weather.v1.current", "digest_1",
			"settled", "succeeded", 200, 200, "0xtx", "", "", now.Add(-time.Second), now.Add(-time.Second),
		))
	mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT
			payment_id,
			provider_id,
			interface_id,
			request_digest,
			buyer_http_status,
			retention_class,
			retain_until,
			created_at,
			updated_at
		FROM payment_result_cache
		WHERE provider_id = ?
		AND payment_id IN (?)
		ORDER BY updated_at DESC
		LIMIT ?
	`)).
		WithArgs("prov_1", "pay_1", 2).
		WillReturnRows(sqlmock.NewRows([]string{
			"payment_id", "provider_id", "interface_id", "request_digest", "buyer_http_status",
			"retention_class", "retain_until", "created_at", "updated_at",
		}).AddRow(
			"pay_1", "prov_1", "weather.v1.current", "digest_1", 200,
			"ephemeral", nil, now.Add(-time.Second), now.Add(-time.Second),
		))

	result, err := service.ListProviderLedger(t.Context(), "prov_1", LedgerQuery{
		Limit:  2,
		Cursor: cursor,
	})
	if err != nil {
		t.Fatalf("ListProviderLedger: %v", err)
	}
	body, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("unexpected result: %#v", result)
	}
	if settlements, ok := body["settlements"].([]SettlementView); !ok || len(settlements) != 1 || settlements[0].PaymentID != "pay_1" {
		t.Fatalf("unexpected settlements: %#v", body["settlements"])
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestMySQLServiceGetProviderPayment(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	service := NewMySQLService(db, nil, audit.NewMySQLSink(nil))
	now := time.Now().UTC()

	expectProviderLookup(mock, now)
	mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT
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
		FROM invocation_records
		WHERE provider_id = ? AND payment_id = ?
		ORDER BY created_at DESC
	`)).
		WithArgs("prov_1", "pay_1").
		WillReturnRows(sqlmock.NewRows([]string{
			"invocation_id", "payment_id", "provider_id", "interface_id", "request_digest",
			"settlement_status", "fulfillment_status", "upstream_http_status", "buyer_http_status",
			"tx_hash", "error_code", "error_detail", "created_at", "updated_at",
		}).AddRow(
			"inv_1", "pay_1", "prov_1", "weather.v1.current", "digest_1",
			"settled", "succeeded", 200, 200, "0xtx", "", "", now, now,
		))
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
		WHERE provider_id = ? AND payment_id = ?
		ORDER BY requested_at DESC
	`)).
		WithArgs("prov_1", "pay_1").
		WillReturnRows(sqlmock.NewRows([]string{
			"ledger_id", "payment_id", "provider_id", "interface_id", "request_digest", "provider_operation_id",
			"settlement_status", "fulfillment_status", "payer", "pay_to", "amount", "asset",
			"network", "facilitator_url", "tx_hash", "requested_at", "resolved_at", "error_detail",
		}).AddRow(
			"ledger_1", "pay_1", "prov_1", "weather.v1.current", "digest_1", "op_pay_1",
			"settled", "succeeded", "0xpayer", "0xpayto", "1000", "0xasset",
			"eip155:84532", "https://facilitator.example", "0xtx", now, now, "",
		))
	mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT
			payment_id,
			provider_id,
			interface_id,
			request_digest,
			buyer_http_status,
			retention_class,
			retain_until,
			created_at,
			updated_at
		FROM payment_result_cache
		WHERE provider_id = ? AND payment_id = ?
		ORDER BY updated_at DESC
	`)).
		WithArgs("prov_1", "pay_1").
		WillReturnRows(sqlmock.NewRows([]string{
			"payment_id", "provider_id", "interface_id", "request_digest", "buyer_http_status",
			"retention_class", "retain_until", "created_at", "updated_at",
		}).AddRow(
			"pay_1", "prov_1", "weather.v1.current", "digest_1", 200,
			"durable", nil, now, now,
		))

	result, err := service.GetProviderPayment(t.Context(), "prov_1", "pay_1")
	if err != nil {
		t.Fatalf("GetProviderPayment: %v", err)
	}
	body, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("unexpected result type: %#v", result)
	}
	if body["payment_id"] != "pay_1" {
		t.Fatalf("expected payment_id pay_1, got %#v", body["payment_id"])
	}
	if results, ok := body["results"].([]PaymentResultView); !ok || len(results) != 1 || results[0].RetentionClass != "durable" {
		t.Fatalf("unexpected payment results: %#v", body["results"])
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func TestMySQLServiceGetProviderAndListPublishedRoutes(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	index := NewMySQLRouteIndex(db)
	service := NewMySQLService(db, NewPublisher(NewValidator("eip155:84532"), index), audit.NewMySQLSink(nil))
	now := time.Now().UTC()

	expectProviderLookup(mock, now)

	provider, err := service.GetProvider(t.Context(), "prov_1")
	if err != nil {
		t.Fatalf("GetProvider: %v", err)
	}
	if provider.ProviderID != "prov_1" {
		t.Fatalf("expected provider prov_1, got %q", provider.ProviderID)
	}

	expectProviderLookup(mock, now)
	mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT
			route_id,
			provider_id,
			interface_id,
			version,
			method,
			path_pattern,
			route_config,
			adapter_type,
			execution_policy,
			price,
			network,
			asset,
			pay_to,
			upstream_target,
			timeout_ms,
			compiled_at
		FROM published_routes
		WHERE provider_id = ?
		ORDER BY compiled_at DESC, route_id DESC
	`)).
		WithArgs("prov_1").
		WillReturnRows(sqlmock.NewRows([]string{
			"route_id", "provider_id", "interface_id", "version", "method", "path_pattern",
			"route_config", "adapter_type", "execution_policy", "price", "network", "asset",
			"pay_to", "upstream_target", "timeout_ms", "compiled_at",
		}).AddRow(
			"prov_1:weather.v1.current:v1",
			"prov_1",
			"weather.v1.current",
			"v1",
			"GET",
			"/relay/providers/weather/v1/current",
			"{}",
			"http_proxy",
			"proxy_after_verify",
			"1000",
			"eip155:84532",
			"0xasset",
			"0xpayto",
			"https://api.example.com/weather",
			8000,
			now,
		))

	routes, err := service.ListPublishedRoutes(t.Context(), "prov_1")
	if err != nil {
		t.Fatalf("ListPublishedRoutes: %v", err)
	}
	if len(routes) != 1 {
		t.Fatalf("expected 1 route, got %d", len(routes))
	}
	if routes[0].RouteID == "" {
		t.Fatal("expected route id")
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("ExpectationsWereMet: %v", err)
	}
}

func expectProviderLookup(mock sqlmock.Sqlmock, now time.Time) {
	mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT
			provider_id,
			owner_id,
			display_name,
			status,
			default_network,
			default_asset,
			default_pay_to,
			allowed_pay_to_addresses,
			payout_mode,
			metadata,
			created_at,
			updated_at
		FROM providers
		WHERE provider_id = ?
		LIMIT 1
	`)).
		WithArgs("prov_1").
		WillReturnRows(sqlmock.NewRows([]string{
			"provider_id", "owner_id", "display_name", "status", "default_network", "default_asset",
			"default_pay_to", "allowed_pay_to_addresses", "payout_mode", "metadata", "created_at", "updated_at",
		}).AddRow(
			"prov_1", "owner_1", "Weather Inc", "active", "eip155:84532", "usdc",
			"0x1111111111111111111111111111111111111111", `["0x1111111111111111111111111111111111111111"]`, "direct", "{}", now, now,
		))
}

func expectProviderLookupForUpdate(mock sqlmock.Sqlmock, now time.Time) {
	mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT
			provider_id,
			owner_id,
			display_name,
			status,
			default_network,
			default_asset,
			default_pay_to,
			allowed_pay_to_addresses,
			payout_mode,
			metadata,
			created_at,
			updated_at
		FROM providers
		WHERE provider_id = ?
		LIMIT 1
		FOR UPDATE
	`)).
		WithArgs("prov_1").
		WillReturnRows(sqlmock.NewRows([]string{
			"provider_id", "owner_id", "display_name", "status", "default_network", "default_asset",
			"default_pay_to", "allowed_pay_to_addresses", "payout_mode", "metadata", "created_at", "updated_at",
		}).AddRow(
			"prov_1", "owner_1", "Weather Inc", "active", "eip155:84532", "usdc",
			"0x1111111111111111111111111111111111111111", `["0x1111111111111111111111111111111111111111"]`, "direct", "{}", now, now,
		))
}
