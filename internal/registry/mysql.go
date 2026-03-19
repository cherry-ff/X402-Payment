package registry

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/captain/x402-payment/internal/audit"
	mysqlDriver "github.com/go-sql-driver/mysql"
)

type MySQLRouteIndex struct {
	db *sql.DB
}

type execContexter interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func NewMySQLRouteIndex(db *sql.DB) *MySQLRouteIndex {
	return &MySQLRouteIndex{db: db}
}

func (i *MySQLRouteIndex) Add(ctx context.Context, route PublishedRoute) error {
	if i == nil || i.db == nil {
		return nil
	}
	return insertPublishedRoute(ctx, i.db, route)
}

func (i *MySQLRouteIndex) Remove(ctx context.Context, providerID, interfaceID string) error {
	if i == nil || i.db == nil {
		return nil
	}
	result, err := i.db.ExecContext(ctx, `
		DELETE FROM published_routes
		WHERE provider_id = ? AND interface_id = ?
	`, providerID, interfaceID)
	if err != nil {
		return err
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return ErrRouteNotFound
	}
	return nil
}

func (i *MySQLRouteIndex) RemoveProvider(ctx context.Context, providerID string) error {
	if i == nil || i.db == nil {
		return nil
	}
	result, err := i.db.ExecContext(ctx, `
		DELETE FROM published_routes
		WHERE provider_id = ?
	`, providerID)
	if err != nil {
		return err
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return ErrRouteNotFound
	}
	return nil
}

func insertPublishedRoute(ctx context.Context, db execContexter, route PublishedRoute) error {
	_, err := db.ExecContext(ctx, `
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
	`,
		route.RouteID,
		route.ProviderID,
		route.InterfaceID,
		route.Version,
		route.Method,
		route.PathPattern,
		route.RouteConfig,
		route.AdapterType,
		route.ExecutionPolicy,
		route.Price,
		route.Network,
		route.Asset,
		route.PayTo,
		route.UpstreamTarget,
		route.TimeoutMS,
		route.CompiledAt,
	)
	return err
}

func (i *MySQLRouteIndex) Match(ctx context.Context, method, path string) (PublishedRoute, error) {
	if i == nil || i.db == nil {
		return PublishedRoute{}, ErrRouteNotFound
	}

	var route PublishedRoute
	err := i.db.QueryRowContext(ctx, `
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
	`, strings.ToUpper(strings.TrimSpace(method)), strings.TrimSpace(path)).Scan(
		&route.RouteID,
		&route.ProviderID,
		&route.InterfaceID,
		&route.Version,
		&route.Method,
		&route.PathPattern,
		&route.RouteConfig,
		&route.AdapterType,
		&route.ExecutionPolicy,
		&route.Price,
		&route.Network,
		&route.Asset,
		&route.PayTo,
		&route.UpstreamTarget,
		&route.TimeoutMS,
		&route.CompiledAt,
	)
	if err == sql.ErrNoRows {
		return PublishedRoute{}, ErrRouteNotFound
	}
	if err != nil {
		return PublishedRoute{}, err
	}
	return route, nil
}

func (i *MySQLRouteIndex) GetByProviderInterface(ctx context.Context, providerID, interfaceID string) (PublishedRoute, error) {
	if i == nil || i.db == nil {
		return PublishedRoute{}, ErrRouteNotFound
	}

	var route PublishedRoute
	err := i.db.QueryRowContext(ctx, `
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
		WHERE provider_id = ? AND interface_id = ?
		ORDER BY compiled_at DESC, route_id DESC
		LIMIT 1
	`, providerID, interfaceID).Scan(
		&route.RouteID,
		&route.ProviderID,
		&route.InterfaceID,
		&route.Version,
		&route.Method,
		&route.PathPattern,
		&route.RouteConfig,
		&route.AdapterType,
		&route.ExecutionPolicy,
		&route.Price,
		&route.Network,
		&route.Asset,
		&route.PayTo,
		&route.UpstreamTarget,
		&route.TimeoutMS,
		&route.CompiledAt,
	)
	if err == sql.ErrNoRows {
		return PublishedRoute{}, ErrRouteNotFound
	}
	if err != nil {
		return PublishedRoute{}, err
	}
	return route, nil
}

func (i *MySQLRouteIndex) ListByProvider(ctx context.Context, providerID string) ([]PublishedRoute, error) {
	if i == nil || i.db == nil {
		return nil, nil
	}

	rows, err := i.db.QueryContext(ctx, `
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
	`, providerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]PublishedRoute, 0)
	for rows.Next() {
		var route PublishedRoute
		if err := rows.Scan(
			&route.RouteID,
			&route.ProviderID,
			&route.InterfaceID,
			&route.Version,
			&route.Method,
			&route.PathPattern,
			&route.RouteConfig,
			&route.AdapterType,
			&route.ExecutionPolicy,
			&route.Price,
			&route.Network,
			&route.Asset,
			&route.PayTo,
			&route.UpstreamTarget,
			&route.TimeoutMS,
			&route.CompiledAt,
		); err != nil {
			return nil, err
		}
		items = append(items, route)
	}
	return items, rows.Err()
}

type MySQLService struct {
	db        *sql.DB
	publisher *Publisher
	auditSink audit.AuditSink
}

func NewMySQLService(db *sql.DB, publisher *Publisher, auditSink audit.AuditSink) *MySQLService {
	return &MySQLService{
		db:        db,
		publisher: publisher,
		auditSink: auditSink,
	}
}

func (s *MySQLService) CreateProvider(ctx context.Context, input Provider) (Provider, string, error) {
	if s == nil || s.db == nil {
		return Provider{}, "", fmt.Errorf("mysql service is not configured")
	}
	if err := validateProviderInput(input); err != nil {
		return Provider{}, "", err
	}

	now := time.Now().UTC()
	provider := normalizeProviderInput(input, now)
	addressesJSON, err := marshalStringList(provider.AllowedPayToAddresses)
	if err != nil {
		return Provider{}, "", err
	}
	key, apiKey, err := newProviderAPIKey(provider.ProviderID, "default", []string{string(APIKeyScopeWrite)}, now)
	if err != nil {
		return Provider{}, "", err
	}
	scopesJSON, err := marshalStringList(key.Scopes)
	if err != nil {
		return Provider{}, "", err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Provider{}, "", err
	}
	defer func() {
		if tx != nil {
			_ = tx.Rollback()
		}
	}()

	if _, err := tx.ExecContext(ctx, `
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
	`,
		provider.ProviderID,
		provider.OwnerID,
		provider.DisplayName,
		provider.Status,
		provider.DefaultNetwork,
		provider.DefaultAsset,
		provider.DefaultPayTo,
		addressesJSON,
		provider.PayoutMode,
		provider.Metadata,
		provider.CreatedAt,
		provider.UpdatedAt,
	); err != nil {
		return Provider{}, "", err
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO provider_api_keys (
			key_id,
			provider_id,
			label,
			api_key_hash,
			scopes,
			created_at,
			revoked_reason
		) VALUES (?, ?, ?, ?, ?, ?, ?)
	`,
		key.KeyID,
		provider.ProviderID,
		key.Label,
		hashAPIKey(apiKey),
		scopesJSON,
		now,
		"",
	); err != nil {
		return Provider{}, "", err
	}
	if err := tx.Commit(); err != nil {
		return Provider{}, "", err
	}
	tx = nil

	s.appendAudit(ctx, audit.Event{
		Type:       audit.EventProviderRegistered,
		ProviderID: provider.ProviderID,
		Payload:    fmt.Sprintf(`{"display_name":%q}`, provider.DisplayName),
		CreatedAt:  now,
	})
	s.appendAudit(ctx, audit.Event{
		Type:       audit.EventProviderAPIKeyCreated,
		ProviderID: provider.ProviderID,
		Payload:    fmt.Sprintf(`{"key_id":%q,"label":%q}`, key.KeyID, key.Label),
		CreatedAt:  now,
	})
	return provider, apiKey, nil
}

func (s *MySQLService) GetProvider(ctx context.Context, providerID string) (Provider, error) {
	if s == nil || s.db == nil {
		return Provider{}, fmt.Errorf("mysql service is not configured")
	}
	return s.getProvider(ctx, providerID)
}

func (s *MySQLService) ListProviders(ctx context.Context, query ProviderQuery) ([]Provider, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("mysql service is not configured")
	}

	statement := `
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
	`
	args := []any{}
	addWhereClause := func(fragment string, values ...any) {
		if len(args) == 0 {
			statement += "\n\t\tWHERE " + fragment
		} else {
			statement += "\n\t\tAND " + fragment
		}
		args = append(args, values...)
	}
	if status := strings.ToLower(strings.TrimSpace(query.Status)); status != "" {
		if _, err := normalizeProviderStatus(ProviderStatus(status)); err != nil {
			return nil, err
		}
		addWhereClause("status = ?", status)
	}
	if query.CreatedAfter != nil {
		addWhereClause("created_at >= ?", *query.CreatedAfter)
	}
	if query.CreatedBefore != nil {
		addWhereClause("created_at <= ?", *query.CreatedBefore)
	}
	if strings.TrimSpace(query.Cursor) != "" {
		cursorCreatedAt, cursorProviderID, err := DecodeProviderCursor(query.Cursor)
		if err != nil {
			return nil, err
		}
		addWhereClause("(created_at < ? OR (created_at = ? AND provider_id < ?))", cursorCreatedAt, cursorCreatedAt, cursorProviderID)
	}
	statement += "\n\t\tORDER BY created_at DESC, provider_id DESC"
	if query.Limit > 0 {
		statement += "\n\t\tLIMIT ?"
		args = append(args, query.Limit)
	}

	rows, err := s.db.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]Provider, 0)
	for rows.Next() {
		var (
			provider         Provider
			allowedAddresses string
		)
		if err := rows.Scan(
			&provider.ProviderID,
			&provider.OwnerID,
			&provider.DisplayName,
			&provider.Status,
			&provider.DefaultNetwork,
			&provider.DefaultAsset,
			&provider.DefaultPayTo,
			&allowedAddresses,
			&provider.PayoutMode,
			&provider.Metadata,
			&provider.CreatedAt,
			&provider.UpdatedAt,
		); err != nil {
			return nil, err
		}
		provider.AllowedPayToAddresses, err = unmarshalStringList(allowedAddresses)
		if err != nil {
			return nil, err
		}
		items = append(items, provider)
	}
	return items, rows.Err()
}

func (s *MySQLService) AdminMetrics(ctx context.Context) (AdminMetrics, error) {
	if s == nil || s.db == nil {
		return AdminMetrics{}, fmt.Errorf("mysql service is not configured")
	}

	metrics := AdminMetrics{
		GeneratedAt: time.Now().UTC(),
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT status, COUNT(*)
		FROM providers
		GROUP BY status
	`)
	if err != nil {
		return AdminMetrics{}, err
	}
	for rows.Next() {
		var (
			status string
			count  int
		)
		if err := rows.Scan(&status, &count); err != nil {
			_ = rows.Close()
			return AdminMetrics{}, err
		}
		metrics.Providers.Total += count
		switch ProviderStatus(status) {
		case ProviderStatusActive:
			metrics.Providers.Active += count
		case ProviderStatusSuspended:
			metrics.Providers.Suspended += count
		case ProviderStatusDisabled:
			metrics.Providers.Disabled += count
		case ProviderStatusDraft:
			metrics.Providers.Draft += count
		}
	}
	if err := rows.Close(); err != nil {
		return AdminMetrics{}, err
	}

	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM settlement_ledger_entries
		WHERE settlement_status = 'pending'
	`).Scan(&metrics.Settlements.PendingReservations); err != nil {
		return AdminMetrics{}, err
	}
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM settlement_ledger_entries
		WHERE settlement_status = 'unknown'
	`).Scan(&metrics.Settlements.UnknownSettlements); err != nil {
		return AdminMetrics{}, err
	}
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM settlement_ledger_entries
		WHERE settlement_status = 'settled' AND fulfillment_status = 'unknown'
	`).Scan(&metrics.Settlements.ProviderManagedPendingResult); err != nil {
		return AdminMetrics{}, err
	}

	return metrics, nil
}

func (s *MySQLService) UpdateProviderStatus(ctx context.Context, providerID string, status ProviderStatus) (Provider, error) {
	if s == nil || s.db == nil {
		return Provider{}, fmt.Errorf("mysql service is not configured")
	}

	normalizedStatus, err := normalizeProviderStatus(status)
	if err != nil {
		return Provider{}, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Provider{}, err
	}
	defer func() {
		if tx != nil {
			_ = tx.Rollback()
		}
	}()

	provider, err := s.getProviderForUpdate(ctx, tx, providerID)
	if err != nil {
		return Provider{}, err
	}

	updatedAt := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `
		UPDATE providers
		SET status = ?, updated_at = ?
		WHERE provider_id = ?
	`, normalizedStatus, updatedAt, providerID); err != nil {
		return Provider{}, err
	}

	if normalizedStatus != ProviderStatusActive {
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM published_routes
			WHERE provider_id = ?
		`, providerID); err != nil {
			return Provider{}, err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE paid_interface_manifests
			SET status = ?, updated_at = ?
			WHERE provider_id = ? AND status = ?
		`, ManifestStatusSuspended, updatedAt, providerID, ManifestStatusPublished); err != nil {
			return Provider{}, err
		}
	}

	if err := tx.Commit(); err != nil {
		return Provider{}, err
	}
	tx = nil

	provider.Status = normalizedStatus
	provider.UpdatedAt = updatedAt
	s.appendAudit(ctx, audit.Event{
		Type:       audit.EventProviderStatusUpdated,
		ProviderID: providerID,
		Payload:    fmt.Sprintf(`{"status":%q}`, normalizedStatus),
		CreatedAt:  updatedAt,
	})
	return provider, nil
}

func (s *MySQLService) ListAPIKeys(ctx context.Context, providerID string) ([]ProviderAPIKey, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("mysql service is not configured")
	}
	if _, err := s.getProvider(ctx, providerID); err != nil {
		return nil, err
	}

	rows, err := s.db.QueryContext(ctx, `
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
	`, providerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]ProviderAPIKey, 0)
	for rows.Next() {
		item, err := scanProviderAPIKey(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *MySQLService) CreateAPIKey(ctx context.Context, providerID string, input CreateAPIKeyInput) (ProviderAPIKey, string, error) {
	if s == nil || s.db == nil {
		return ProviderAPIKey{}, "", fmt.Errorf("mysql service is not configured")
	}
	provider, err := s.getProvider(ctx, providerID)
	if err != nil {
		return ProviderAPIKey{}, "", err
	}
	if err := requireActiveProvider(provider); err != nil {
		return ProviderAPIKey{}, "", err
	}

	now := time.Now().UTC()
	key, rawKey, err := newProviderAPIKey(providerID, input.Label, input.Scopes, now)
	if err != nil {
		return ProviderAPIKey{}, "", err
	}
	if err := s.insertAPIKey(ctx, s.db, key, rawKey); err != nil {
		return ProviderAPIKey{}, "", err
	}
	s.appendAudit(ctx, audit.Event{
		Type:       audit.EventProviderAPIKeyCreated,
		ProviderID: providerID,
		Payload:    fmt.Sprintf(`{"key_id":%q,"label":%q}`, key.KeyID, key.Label),
		CreatedAt:  now,
	})
	return key, rawKey, nil
}

func (s *MySQLService) RotateAPIKey(ctx context.Context, providerID, currentKeyID string) (ProviderAPIKey, string, error) {
	if s == nil || s.db == nil {
		return ProviderAPIKey{}, "", fmt.Errorf("mysql service is not configured")
	}
	provider, err := s.getProvider(ctx, providerID)
	if err != nil {
		return ProviderAPIKey{}, "", err
	}
	if err := requireActiveProvider(provider); err != nil {
		return ProviderAPIKey{}, "", err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ProviderAPIKey{}, "", err
	}
	defer func() {
		if tx != nil {
			_ = tx.Rollback()
		}
	}()

	current, err := s.getProviderAPIKeyForUpdate(ctx, tx, providerID, currentKeyID)
	if err != nil {
		return ProviderAPIKey{}, "", err
	}
	if current.RevokedAt != nil {
		return ProviderAPIKey{}, "", ErrAPIKeyAlreadyRevoked
	}

	now := time.Now().UTC()
	key, rawKey, err := newProviderAPIKey(providerID, current.Label, current.Scopes, now)
	if err != nil {
		return ProviderAPIKey{}, "", err
	}
	if err := s.insertAPIKey(ctx, tx, key, rawKey); err != nil {
		return ProviderAPIKey{}, "", err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE provider_api_keys
		SET revoked_at = ?, revoked_reason = ?
		WHERE key_id = ? AND provider_id = ? AND revoked_at IS NULL
	`, now, "rotated", currentKeyID, providerID); err != nil {
		return ProviderAPIKey{}, "", err
	}
	if err := tx.Commit(); err != nil {
		return ProviderAPIKey{}, "", err
	}
	tx = nil

	s.appendAudit(ctx, audit.Event{
		Type:       audit.EventProviderAPIKeyCreated,
		ProviderID: providerID,
		Payload:    fmt.Sprintf(`{"key_id":%q,"label":%q}`, key.KeyID, key.Label),
		CreatedAt:  now,
	})
	s.appendAudit(ctx, audit.Event{
		Type:       audit.EventProviderAPIKeyRevoked,
		ProviderID: providerID,
		Payload:    fmt.Sprintf(`{"key_id":%q,"reason":"rotated"}`, currentKeyID),
		CreatedAt:  now,
	})
	s.appendAudit(ctx, audit.Event{
		Type:       audit.EventProviderAPIKeyRotated,
		ProviderID: providerID,
		Payload:    fmt.Sprintf(`{"old_key_id":%q,"new_key_id":%q}`, currentKeyID, key.KeyID),
		CreatedAt:  now,
	})
	return key, rawKey, nil
}

func (s *MySQLService) RevokeAPIKey(ctx context.Context, providerID, keyID, reason string) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("mysql service is not configured")
	}
	provider, err := s.getProvider(ctx, providerID)
	if err != nil {
		return err
	}
	if err := requireActiveProvider(provider); err != nil {
		return err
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

	keys, err := s.listProviderAPIKeysForUpdate(ctx, tx, providerID)
	if err != nil {
		return err
	}
	target, activeWriteKeys, err := findRevocableAPIKey(keys, keyID)
	if err != nil {
		return err
	}
	if scopesAllow(target.Scopes, APIKeyScopeWrite) && activeWriteKeys <= 1 {
		return ErrCannotRevokeLastWriteKey
	}

	now := time.Now().UTC()
	revokedReason := strings.TrimSpace(reason)
	if revokedReason == "" {
		revokedReason = "manual_revocation"
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE provider_api_keys
		SET revoked_at = ?, revoked_reason = ?
		WHERE key_id = ? AND provider_id = ? AND revoked_at IS NULL
	`, now, revokedReason, keyID, providerID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	tx = nil

	s.appendAudit(ctx, audit.Event{
		Type:       audit.EventProviderAPIKeyRevoked,
		ProviderID: providerID,
		Payload:    fmt.Sprintf(`{"key_id":%q,"reason":%q}`, keyID, revokedReason),
		CreatedAt:  now,
	})
	return nil
}

func (s *MySQLService) UpdatePayToAddresses(ctx context.Context, providerID string, addresses []string) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("mysql service is not configured")
	}

	provider, err := s.getProvider(ctx, providerID)
	if err != nil {
		return err
	}
	if err := requireActiveProvider(provider); err != nil {
		return err
	}
	if !contains(addresses, provider.DefaultPayTo) {
		return ErrDefaultPayToNotAllowed
	}
	addressesJSON, err := marshalStringList(addresses)
	if err != nil {
		return err
	}
	updatedAt := time.Now().UTC()
	if _, err := s.db.ExecContext(ctx, `
		UPDATE providers
		SET allowed_pay_to_addresses = ?, updated_at = ?
		WHERE provider_id = ?
	`, addressesJSON, updatedAt, providerID); err != nil {
		return err
	}

	s.appendAudit(ctx, audit.Event{
		Type:       audit.EventPayToAddressesUpdated,
		ProviderID: providerID,
		Payload:    fmt.Sprintf(`{"address_count":%d}`, len(addresses)),
		CreatedAt:  updatedAt,
	})
	return nil
}

func (s *MySQLService) SubmitManifest(ctx context.Context, manifest PaidInterfaceManifest) (PaidInterfaceManifest, error) {
	if s == nil || s.db == nil {
		return PaidInterfaceManifest{}, fmt.Errorf("mysql service is not configured")
	}

	if provider, err := s.getProvider(ctx, manifest.ProviderID); err != nil {
		return PaidInterfaceManifest{}, err
	} else if provider.Status != ProviderStatusActive {
		return PaidInterfaceManifest{}, ErrProviderNotActive
	}

	now := time.Now().UTC()
	if strings.TrimSpace(manifest.Version) == "" {
		manifest.Version = "v1"
	}
	if manifest.Status == "" {
		manifest.Status = ManifestStatusDraft
	}
	manifest.CreatedAt = now
	manifest.UpdatedAt = now

	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO paid_interface_manifests (
			provider_id,
			interface_id,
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
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
			title = VALUES(title),
			description = VALUES(description),
			public_method = VALUES(public_method),
			public_path = VALUES(public_path),
			upstream_mode = VALUES(upstream_mode),
			upstream_target = VALUES(upstream_target),
			price = VALUES(price),
			network = VALUES(network),
			asset = VALUES(asset),
			pay_to = VALUES(pay_to),
			scheme = VALUES(scheme),
			payment_identifier_required = VALUES(payment_identifier_required),
			interface_type = VALUES(interface_type),
			execution_mode = VALUES(execution_mode),
			auth_mode = VALUES(auth_mode),
			timeout_ms = VALUES(timeout_ms),
			request_schema = VALUES(request_schema),
			response_schema = VALUES(response_schema),
			status = VALUES(status),
			extensions = VALUES(extensions),
			updated_at = VALUES(updated_at)
	`,
		manifest.ProviderID,
		manifest.InterfaceID,
		manifest.Version,
		manifest.Title,
		manifest.Description,
		manifest.PublicMethod,
		manifest.PublicPath,
		manifest.UpstreamMode,
		manifest.UpstreamTarget,
		manifest.Price,
		manifest.Network,
		manifest.Asset,
		manifest.PayTo,
		manifest.Scheme,
		manifest.PaymentIdentifierRequired,
		manifest.InterfaceType,
		manifest.ExecutionMode,
		manifest.AuthMode,
		manifest.TimeoutMS,
		manifest.RequestSchema,
		manifest.ResponseSchema,
		manifest.Status,
		manifest.Extensions,
		manifest.CreatedAt,
		manifest.UpdatedAt,
	); err != nil {
		return PaidInterfaceManifest{}, err
	}

	s.appendAudit(ctx, audit.Event{
		Type:        audit.EventManifestSubmitted,
		ProviderID:  manifest.ProviderID,
		InterfaceID: manifest.InterfaceID,
		Payload:     fmt.Sprintf(`{"version":%q}`, manifest.Version),
		CreatedAt:   now,
	})
	return manifest, nil
}

func (s *MySQLService) ListManifests(ctx context.Context, providerID string) ([]PaidInterfaceManifest, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("mysql service is not configured")
	}
	if _, err := s.getProvider(ctx, providerID); err != nil {
		return nil, err
	}

	rows, err := s.db.QueryContext(ctx, `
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
		WHERE provider_id = ?
		ORDER BY updated_at DESC
	`, providerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	manifests := make([]PaidInterfaceManifest, 0)
	for rows.Next() {
		var manifest PaidInterfaceManifest
		var paymentIdentifierRequired bool
		if err := rows.Scan(
			&manifest.InterfaceID,
			&manifest.ProviderID,
			&manifest.Version,
			&manifest.Title,
			&manifest.Description,
			&manifest.PublicMethod,
			&manifest.PublicPath,
			&manifest.UpstreamMode,
			&manifest.UpstreamTarget,
			&manifest.Price,
			&manifest.Network,
			&manifest.Asset,
			&manifest.PayTo,
			&manifest.Scheme,
			&paymentIdentifierRequired,
			&manifest.InterfaceType,
			&manifest.ExecutionMode,
			&manifest.AuthMode,
			&manifest.TimeoutMS,
			&manifest.RequestSchema,
			&manifest.ResponseSchema,
			&manifest.Status,
			&manifest.Extensions,
			&manifest.CreatedAt,
			&manifest.UpdatedAt,
		); err != nil {
			return nil, err
		}
		manifest.PaymentIdentifierRequired = paymentIdentifierRequired
		manifests = append(manifests, manifest)
	}
	return manifests, rows.Err()
}

func (s *MySQLService) PublishManifest(ctx context.Context, providerID, interfaceID string) (PublishedRoute, error) {
	if s == nil || s.db == nil {
		return PublishedRoute{}, fmt.Errorf("mysql service is not configured")
	}
	if s.publisher == nil {
		return PublishedRoute{}, fmt.Errorf("publisher is not configured")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return PublishedRoute{}, err
	}
	defer func() {
		if tx != nil {
			_ = tx.Rollback()
		}
	}()

	provider, err := s.getProviderForUpdate(ctx, tx, providerID)
	if err != nil {
		return PublishedRoute{}, err
	}
	if err := requireActiveProvider(provider); err != nil {
		return PublishedRoute{}, err
	}
	manifest, err := s.getLatestManifestForUpdate(ctx, tx, providerID, interfaceID)
	if err != nil {
		return PublishedRoute{}, err
	}
	route, err := s.publisher.Compile(ctx, provider, manifest)
	if err != nil {
		return PublishedRoute{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM published_routes
		WHERE provider_id = ? AND interface_id = ?
	`, providerID, interfaceID); err != nil {
		return PublishedRoute{}, err
	}

	existing, err := getPublishedRouteByMethodPathForUpdate(ctx, tx, manifest.PublicMethod, manifest.PublicPath)
	if err != nil && !errors.Is(err, ErrRouteNotFound) {
		return PublishedRoute{}, err
	}
	if err == nil && existing.RouteID != "" && (existing.ProviderID != providerID || existing.InterfaceID != interfaceID) {
		return PublishedRoute{}, ErrRouteConflict
	}

	if err := insertPublishedRoute(ctx, tx, route); err != nil {
		if isDuplicateKeyError(err) {
			return PublishedRoute{}, ErrRouteConflict
		}
		return PublishedRoute{}, err
	}
	updatedAt := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `
		UPDATE paid_interface_manifests
		SET status = ?, updated_at = ?
		WHERE provider_id = ? AND interface_id = ? AND version = ?
	`, ManifestStatusPublished, updatedAt, providerID, interfaceID, manifest.Version); err != nil {
		return PublishedRoute{}, err
	}
	if err := tx.Commit(); err != nil {
		return PublishedRoute{}, err
	}
	tx = nil

	s.appendAudit(ctx, audit.Event{
		Type:        audit.EventManifestPublished,
		ProviderID:  providerID,
		InterfaceID: interfaceID,
		Payload:     fmt.Sprintf(`{"route_id":%q}`, route.RouteID),
		CreatedAt:   updatedAt,
	})
	return route, nil
}

func (s *MySQLService) UnpublishManifest(ctx context.Context, providerID, interfaceID string) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("mysql service is not configured")
	}
	if provider, err := s.getProvider(ctx, providerID); err != nil {
		return err
	} else if err := requireActiveProvider(provider); err != nil {
		return err
	}

	manifest, err := s.getLatestManifest(ctx, providerID, interfaceID)
	if err != nil {
		return err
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

	result, err := tx.ExecContext(ctx, `
		DELETE FROM published_routes
		WHERE provider_id = ? AND interface_id = ?
	`, providerID, interfaceID)
	if err != nil {
		return err
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return ErrRouteNotFound
	}

	updatedAt := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `
		UPDATE paid_interface_manifests
		SET status = ?, updated_at = ?
		WHERE provider_id = ? AND interface_id = ? AND version = ?
	`, ManifestStatusSuspended, updatedAt, providerID, interfaceID, manifest.Version); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	tx = nil

	s.appendAudit(ctx, audit.Event{
		Type:        audit.EventManifestUnpublished,
		ProviderID:  providerID,
		InterfaceID: interfaceID,
		Payload:     `{"status":"suspended"}`,
		CreatedAt:   updatedAt,
	})
	return nil
}

func (s *MySQLService) ListPublishedRoutes(ctx context.Context, providerID string) ([]PublishedRoute, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("mysql service is not configured")
	}
	if _, err := s.getProvider(ctx, providerID); err != nil {
		return nil, err
	}
	if s.publisher == nil || s.publisher.index == nil {
		return []PublishedRoute{}, nil
	}
	return s.publisher.index.ListByProvider(ctx, providerID)
}

func (s *MySQLService) AuthenticateProviderKey(ctx context.Context, rawKey string) (ProviderAuth, error) {
	if s == nil || s.db == nil {
		return ProviderAuth{}, ErrInvalidAPIKey
	}

	var (
		authn      ProviderAuth
		scopesJSON string
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT key_id, provider_id, scopes
		FROM provider_api_keys
		WHERE api_key_hash = ? AND revoked_at IS NULL
		LIMIT 1
	`, hashAPIKey(rawKey)).Scan(&authn.KeyID, &authn.ProviderID, &scopesJSON)
	if err == sql.ErrNoRows {
		return ProviderAuth{}, ErrInvalidAPIKey
	}
	if err != nil {
		return ProviderAuth{}, err
	}
	authn.Scopes, err = unmarshalStringList(scopesJSON)
	if err != nil {
		return ProviderAuth{}, err
	}
	if _, err := s.db.ExecContext(ctx, `
		UPDATE provider_api_keys
		SET last_used_at = ?
		WHERE key_id = ? AND revoked_at IS NULL
	`, time.Now().UTC(), authn.KeyID); err != nil {
		return ProviderAuth{}, err
	}
	return authn, nil
}

func (s *MySQLService) ListProviderLedger(ctx context.Context, providerID string, query LedgerQuery) (any, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("mysql service is not configured")
	}
	if _, err := s.getProvider(ctx, providerID); err != nil {
		return nil, err
	}

	settlements, err := s.listSettlements(ctx, providerID, query)
	if err != nil {
		return nil, err
	}

	restrictToSettlements := settlementQueryNeedsPaymentJoin(query) || strings.TrimSpace(query.Cursor) != ""
	var paymentIDs []string
	if restrictToSettlements {
		paymentIDs = make([]string, 0, len(settlements))
		for _, item := range settlements {
			paymentIDs = append(paymentIDs, item.PaymentID)
		}
	}
	invocations, err := s.listInvocations(ctx, providerID, query, paymentIDs)
	if err != nil {
		return nil, err
	}
	results, err := s.listPaymentResults(ctx, providerID, query, paymentIDs)
	if err != nil {
		return nil, err
	}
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

func (s *MySQLService) GetProviderPayment(ctx context.Context, providerID, paymentID string) (any, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("mysql service is not configured")
	}
	if _, err := s.getProvider(ctx, providerID); err != nil {
		return nil, err
	}

	invocations, err := s.listInvocationsByPayment(ctx, providerID, paymentID)
	if err != nil {
		return nil, err
	}
	settlements, err := s.listSettlementsByPayment(ctx, providerID, paymentID)
	if err != nil {
		return nil, err
	}
	results, err := s.listPaymentResultsByPayment(ctx, providerID, paymentID)
	if err != nil {
		return nil, err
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

func (s *MySQLService) ListProviderAudit(ctx context.Context, providerID string, query AuditQuery) (any, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("mysql service is not configured")
	}
	if _, err := s.getProvider(ctx, providerID); err != nil {
		return nil, err
	}

	statement := `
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
	`
	args := []any{providerID}
	if query.EventType != "" {
		statement += "\n\t\tAND event_type = ?"
		args = append(args, query.EventType)
	}
	if query.InterfaceID != "" {
		statement += "\n\t\tAND interface_id = ?"
		args = append(args, query.InterfaceID)
	}
	if query.PaymentID != "" {
		statement += "\n\t\tAND payment_id = ?"
		args = append(args, query.PaymentID)
	}
	if query.CreatedAfter != nil {
		statement += "\n\t\tAND created_at >= ?"
		args = append(args, *query.CreatedAfter)
	}
	if query.CreatedBefore != nil {
		statement += "\n\t\tAND created_at <= ?"
		args = append(args, *query.CreatedBefore)
	}
	if strings.TrimSpace(query.Cursor) != "" {
		cursorCreatedAt, cursorEventID, err := DecodeAuditCursor(query.Cursor)
		if err != nil {
			return nil, err
		}
		statement += "\n\t\tAND (created_at < ? OR (created_at = ? AND audit_event_id < ?))"
		args = append(args, cursorCreatedAt, cursorCreatedAt, cursorEventID)
	}
	statement += "\n\t\tORDER BY created_at DESC, audit_event_id DESC"
	if query.Limit > 0 {
		statement += "\n\t\tLIMIT ?"
		args = append(args, query.Limit)
	}

	rows, err := s.db.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	events := make([]audit.Event, 0)
	for rows.Next() {
		var event audit.Event
		if err := rows.Scan(
			&event.EventID,
			&event.Type,
			&event.ProviderID,
			&event.InterfaceID,
			&event.PaymentID,
			&event.Payload,
			&event.CreatedAt,
		); err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return map[string]any{
		"provider_id":  providerID,
		"event_type":   query.EventType,
		"interface_id": query.InterfaceID,
		"payment_id":   query.PaymentID,
		"limit":        query.Limit,
		"events":       events,
	}, nil
}

func (s *MySQLService) listInvocations(ctx context.Context, providerID string, query LedgerQuery, paymentIDs []string) ([]InvocationView, error) {
	statement := `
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
	`
	args := []any{providerID}
	if query.InterfaceID != "" {
		statement += "\n\t\tAND interface_id = ?"
		args = append(args, query.InterfaceID)
	}
	if query.PaymentID != "" {
		statement += "\n\t\tAND payment_id = ?"
		args = append(args, query.PaymentID)
	}
	if paymentIDs != nil {
		if len(paymentIDs) == 0 {
			return []InvocationView{}, nil
		}
		statement += "\n\t\tAND payment_id IN (" + placeholders(len(paymentIDs)) + ")"
		for _, paymentID := range paymentIDs {
			args = append(args, paymentID)
		}
	}
	statement += "\n\t\tORDER BY created_at DESC"
	if query.Limit > 0 {
		statement += "\n\t\tLIMIT ?"
		args = append(args, query.Limit)
	}

	rows, err := s.db.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]InvocationView, 0)
	for rows.Next() {
		var item InvocationView
		if err := rows.Scan(
			&item.InvocationID,
			&item.PaymentID,
			&item.ProviderID,
			&item.InterfaceID,
			&item.RequestDigest,
			&item.SettlementStatus,
			&item.FulfillmentStatus,
			&item.UpstreamHTTPStatus,
			&item.BuyerHTTPStatus,
			&item.TxHash,
			&item.ErrorCode,
			&item.ErrorDetail,
			&item.CreatedAt,
			&item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *MySQLService) listInvocationsByPayment(ctx context.Context, providerID, paymentID string) ([]InvocationView, error) {
	rows, err := s.db.QueryContext(ctx, `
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
	`, providerID, paymentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]InvocationView, 0)
	for rows.Next() {
		var item InvocationView
		if err := rows.Scan(
			&item.InvocationID,
			&item.PaymentID,
			&item.ProviderID,
			&item.InterfaceID,
			&item.RequestDigest,
			&item.SettlementStatus,
			&item.FulfillmentStatus,
			&item.UpstreamHTTPStatus,
			&item.BuyerHTTPStatus,
			&item.TxHash,
			&item.ErrorCode,
			&item.ErrorDetail,
			&item.CreatedAt,
			&item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *MySQLService) listPaymentResults(ctx context.Context, providerID string, query LedgerQuery, paymentIDs []string) ([]PaymentResultView, error) {
	statement := `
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
	`
	args := []any{providerID}
	if query.InterfaceID != "" {
		statement += "\n\t\tAND interface_id = ?"
		args = append(args, query.InterfaceID)
	}
	if query.PaymentID != "" {
		statement += "\n\t\tAND payment_id = ?"
		args = append(args, query.PaymentID)
	}
	if paymentIDs != nil {
		if len(paymentIDs) == 0 {
			return []PaymentResultView{}, nil
		}
		statement += "\n\t\tAND payment_id IN (" + placeholders(len(paymentIDs)) + ")"
		for _, paymentID := range paymentIDs {
			args = append(args, paymentID)
		}
	}
	statement += "\n\t\tORDER BY updated_at DESC"
	if query.Limit > 0 {
		statement += "\n\t\tLIMIT ?"
		args = append(args, query.Limit)
	}

	rows, err := s.db.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]PaymentResultView, 0)
	for rows.Next() {
		var item PaymentResultView
		var retainUntil sql.NullTime
		if err := rows.Scan(
			&item.PaymentID,
			&item.ProviderID,
			&item.InterfaceID,
			&item.RequestDigest,
			&item.BuyerHTTPStatus,
			&item.RetentionClass,
			&retainUntil,
			&item.CreatedAt,
			&item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		item.RetainUntil = nullTimePtr(retainUntil)
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *MySQLService) listPaymentResultsByPayment(ctx context.Context, providerID, paymentID string) ([]PaymentResultView, error) {
	rows, err := s.db.QueryContext(ctx, `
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
	`, providerID, paymentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]PaymentResultView, 0)
	for rows.Next() {
		var item PaymentResultView
		var retainUntil sql.NullTime
		if err := rows.Scan(
			&item.PaymentID,
			&item.ProviderID,
			&item.InterfaceID,
			&item.RequestDigest,
			&item.BuyerHTTPStatus,
			&item.RetentionClass,
			&retainUntil,
			&item.CreatedAt,
			&item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		item.RetainUntil = nullTimePtr(retainUntil)
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *MySQLService) listSettlements(ctx context.Context, providerID string, query LedgerQuery) ([]SettlementView, error) {
	statement := `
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
	`
	args := []any{providerID}
	if query.SettlementStatus != "" {
		statement += "\n\t\tAND settlement_status = ?"
		args = append(args, query.SettlementStatus)
	}
	if query.InterfaceID != "" {
		statement += "\n\t\tAND interface_id = ?"
		args = append(args, query.InterfaceID)
	}
	if query.PaymentID != "" {
		statement += "\n\t\tAND payment_id = ?"
		args = append(args, query.PaymentID)
	}
	if query.RequestedAfter != nil {
		statement += "\n\t\tAND requested_at >= ?"
		args = append(args, *query.RequestedAfter)
	}
	if query.RequestedBefore != nil {
		statement += "\n\t\tAND requested_at <= ?"
		args = append(args, *query.RequestedBefore)
	}
	if strings.TrimSpace(query.Cursor) != "" {
		cursorRequestedAt, cursorLedgerID, err := DecodeSettlementCursor(query.Cursor)
		if err != nil {
			return nil, err
		}
		statement += "\n\t\tAND (requested_at < ? OR (requested_at = ? AND ledger_id < ?))"
		args = append(args, cursorRequestedAt, cursorRequestedAt, cursorLedgerID)
	}
	statement += `
		ORDER BY requested_at DESC, ledger_id DESC
	`
	if query.Limit > 0 {
		statement += "\n\t\tLIMIT ?"
		args = append(args, query.Limit)
	}
	rows, err := s.db.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]SettlementView, 0)
	for rows.Next() {
		var item SettlementView
		if err := rows.Scan(
			&item.LedgerID,
			&item.PaymentID,
			&item.ProviderID,
			&item.InterfaceID,
			&item.RequestDigest,
			&item.ProviderOperationID,
			&item.SettlementStatus,
			&item.FulfillmentStatus,
			&item.Payer,
			&item.PayTo,
			&item.Amount,
			&item.Asset,
			&item.Network,
			&item.FacilitatorURL,
			&item.TxHash,
			&item.RequestedAt,
			&item.ResolvedAt,
			&item.ErrorDetail,
		); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *MySQLService) listSettlementsByPayment(ctx context.Context, providerID, paymentID string) ([]SettlementView, error) {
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
		WHERE provider_id = ? AND payment_id = ?
		ORDER BY requested_at DESC
	`, providerID, paymentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]SettlementView, 0)
	for rows.Next() {
		var item SettlementView
		if err := rows.Scan(
			&item.LedgerID,
			&item.PaymentID,
			&item.ProviderID,
			&item.InterfaceID,
			&item.RequestDigest,
			&item.ProviderOperationID,
			&item.SettlementStatus,
			&item.FulfillmentStatus,
			&item.Payer,
			&item.PayTo,
			&item.Amount,
			&item.Asset,
			&item.Network,
			&item.FacilitatorURL,
			&item.TxHash,
			&item.RequestedAt,
			&item.ResolvedAt,
			&item.ErrorDetail,
		); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *MySQLService) getProvider(ctx context.Context, providerID string) (Provider, error) {
	var provider Provider
	var allowedAddresses string
	err := s.db.QueryRowContext(ctx, `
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
	`, providerID).Scan(
		&provider.ProviderID,
		&provider.OwnerID,
		&provider.DisplayName,
		&provider.Status,
		&provider.DefaultNetwork,
		&provider.DefaultAsset,
		&provider.DefaultPayTo,
		&allowedAddresses,
		&provider.PayoutMode,
		&provider.Metadata,
		&provider.CreatedAt,
		&provider.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return Provider{}, ErrProviderNotFound
	}
	if err != nil {
		return Provider{}, err
	}
	provider.AllowedPayToAddresses, err = unmarshalStringList(allowedAddresses)
	if err != nil {
		return Provider{}, err
	}
	return provider, nil
}

func (s *MySQLService) getProviderForUpdate(ctx context.Context, tx *sql.Tx, providerID string) (Provider, error) {
	var provider Provider
	var allowedAddresses string
	err := tx.QueryRowContext(ctx, `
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
	`, providerID).Scan(
		&provider.ProviderID,
		&provider.OwnerID,
		&provider.DisplayName,
		&provider.Status,
		&provider.DefaultNetwork,
		&provider.DefaultAsset,
		&provider.DefaultPayTo,
		&allowedAddresses,
		&provider.PayoutMode,
		&provider.Metadata,
		&provider.CreatedAt,
		&provider.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return Provider{}, ErrProviderNotFound
	}
	if err != nil {
		return Provider{}, err
	}
	provider.AllowedPayToAddresses, err = unmarshalStringList(allowedAddresses)
	if err != nil {
		return Provider{}, err
	}
	return provider, nil
}

func (s *MySQLService) getLatestManifest(ctx context.Context, providerID, interfaceID string) (PaidInterfaceManifest, error) {
	var manifest PaidInterfaceManifest
	var paymentIdentifierRequired bool
	err := s.db.QueryRowContext(ctx, `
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
	`, providerID, interfaceID).Scan(
		&manifest.InterfaceID,
		&manifest.ProviderID,
		&manifest.Version,
		&manifest.Title,
		&manifest.Description,
		&manifest.PublicMethod,
		&manifest.PublicPath,
		&manifest.UpstreamMode,
		&manifest.UpstreamTarget,
		&manifest.Price,
		&manifest.Network,
		&manifest.Asset,
		&manifest.PayTo,
		&manifest.Scheme,
		&paymentIdentifierRequired,
		&manifest.InterfaceType,
		&manifest.ExecutionMode,
		&manifest.AuthMode,
		&manifest.TimeoutMS,
		&manifest.RequestSchema,
		&manifest.ResponseSchema,
		&manifest.Status,
		&manifest.Extensions,
		&manifest.CreatedAt,
		&manifest.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return PaidInterfaceManifest{}, ErrManifestNotFound
	}
	if err != nil {
		return PaidInterfaceManifest{}, err
	}
	manifest.PaymentIdentifierRequired = paymentIdentifierRequired
	return manifest, nil
}

func (s *MySQLService) getLatestManifestForUpdate(ctx context.Context, tx *sql.Tx, providerID, interfaceID string) (PaidInterfaceManifest, error) {
	var manifest PaidInterfaceManifest
	var paymentIdentifierRequired bool
	err := tx.QueryRowContext(ctx, `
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
	`, providerID, interfaceID).Scan(
		&manifest.InterfaceID,
		&manifest.ProviderID,
		&manifest.Version,
		&manifest.Title,
		&manifest.Description,
		&manifest.PublicMethod,
		&manifest.PublicPath,
		&manifest.UpstreamMode,
		&manifest.UpstreamTarget,
		&manifest.Price,
		&manifest.Network,
		&manifest.Asset,
		&manifest.PayTo,
		&manifest.Scheme,
		&paymentIdentifierRequired,
		&manifest.InterfaceType,
		&manifest.ExecutionMode,
		&manifest.AuthMode,
		&manifest.TimeoutMS,
		&manifest.RequestSchema,
		&manifest.ResponseSchema,
		&manifest.Status,
		&manifest.Extensions,
		&manifest.CreatedAt,
		&manifest.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return PaidInterfaceManifest{}, ErrManifestNotFound
	}
	if err != nil {
		return PaidInterfaceManifest{}, err
	}
	manifest.PaymentIdentifierRequired = paymentIdentifierRequired
	return manifest, nil
}

func getPublishedRouteByMethodPathForUpdate(ctx context.Context, tx *sql.Tx, method, path string) (PublishedRoute, error) {
	var route PublishedRoute
	err := tx.QueryRowContext(ctx, `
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
	`, strings.ToUpper(strings.TrimSpace(method)), strings.TrimSpace(path)).Scan(
		&route.RouteID,
		&route.ProviderID,
		&route.InterfaceID,
		&route.Version,
		&route.Method,
		&route.PathPattern,
		&route.RouteConfig,
		&route.AdapterType,
		&route.ExecutionPolicy,
		&route.Price,
		&route.Network,
		&route.Asset,
		&route.PayTo,
		&route.UpstreamTarget,
		&route.TimeoutMS,
		&route.CompiledAt,
	)
	if err == sql.ErrNoRows {
		return PublishedRoute{}, ErrRouteNotFound
	}
	return route, err
}

func (s *MySQLService) appendAudit(ctx context.Context, event audit.Event) {
	if s.auditSink == nil {
		return
	}
	_ = s.auditSink.Append(ctx, event)
}

func isDuplicateKeyError(err error) bool {
	var mysqlErr *mysqlDriver.MySQLError
	return errors.As(err, &mysqlErr) && mysqlErr.Number == 1062
}

func placeholders(count int) string {
	if count <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", count), ",")
}

type providerAPIKeyScanner interface {
	Scan(dest ...any) error
}

func scanProviderAPIKey(scanner providerAPIKeyScanner) (ProviderAPIKey, error) {
	var (
		item       ProviderAPIKey
		scopesJSON string
		lastUsedAt sql.NullTime
		revokedAt  sql.NullTime
	)
	if err := scanner.Scan(
		&item.KeyID,
		&item.ProviderID,
		&item.Label,
		&scopesJSON,
		&item.CreatedAt,
		&lastUsedAt,
		&revokedAt,
		&item.RevokedReason,
	); err != nil {
		return ProviderAPIKey{}, err
	}
	scopes, err := unmarshalStringList(scopesJSON)
	if err != nil {
		return ProviderAPIKey{}, err
	}
	item.Scopes = scopes
	item.LastUsedAt = nullTimePtr(lastUsedAt)
	item.RevokedAt = nullTimePtr(revokedAt)
	return item, nil
}

func (s *MySQLService) insertAPIKey(ctx context.Context, db execContexter, key ProviderAPIKey, rawKey string) error {
	scopesJSON, err := marshalStringList(key.Scopes)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `
		INSERT INTO provider_api_keys (
			key_id,
			provider_id,
			label,
			api_key_hash,
			scopes,
			created_at,
			revoked_reason
		) VALUES (?, ?, ?, ?, ?, ?, ?)
	`,
		key.KeyID,
		key.ProviderID,
		key.Label,
		hashAPIKey(rawKey),
		scopesJSON,
		key.CreatedAt,
		key.RevokedReason,
	)
	return err
}

func (s *MySQLService) getProviderAPIKeyForUpdate(ctx context.Context, tx *sql.Tx, providerID, keyID string) (ProviderAPIKey, error) {
	row := tx.QueryRowContext(ctx, `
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
		WHERE provider_id = ? AND key_id = ?
		LIMIT 1
		FOR UPDATE
	`, providerID, keyID)
	item, err := scanProviderAPIKey(row)
	if err == sql.ErrNoRows {
		return ProviderAPIKey{}, ErrAPIKeyNotFound
	}
	return item, err
}

func (s *MySQLService) listProviderAPIKeysForUpdate(ctx context.Context, tx *sql.Tx, providerID string) ([]ProviderAPIKey, error) {
	rows, err := tx.QueryContext(ctx, `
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
	`, providerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]ProviderAPIKey, 0)
	for rows.Next() {
		item, err := scanProviderAPIKey(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func findRevocableAPIKey(items []ProviderAPIKey, keyID string) (ProviderAPIKey, int, error) {
	activeWriteKeys := 0
	var target ProviderAPIKey
	found := false
	for _, item := range items {
		if item.RevokedAt == nil && scopesAllow(item.Scopes, APIKeyScopeWrite) {
			activeWriteKeys++
		}
		if item.KeyID == keyID {
			target = item
			found = true
		}
	}
	if !found {
		return ProviderAPIKey{}, 0, ErrAPIKeyNotFound
	}
	if target.RevokedAt != nil {
		return ProviderAPIKey{}, 0, ErrAPIKeyAlreadyRevoked
	}
	return target, activeWriteKeys, nil
}

func nullTimePtr(value sql.NullTime) *time.Time {
	if !value.Valid {
		return nil
	}
	t := value.Time.UTC()
	return &t
}

type InvocationView struct {
	InvocationID       string    `json:"invocation_id"`
	PaymentID          string    `json:"payment_id"`
	ProviderID         string    `json:"provider_id"`
	InterfaceID        string    `json:"interface_id"`
	RequestDigest      string    `json:"request_digest"`
	SettlementStatus   string    `json:"settlement_status"`
	FulfillmentStatus  string    `json:"fulfillment_status"`
	UpstreamHTTPStatus int       `json:"upstream_http_status"`
	BuyerHTTPStatus    int       `json:"buyer_http_status"`
	TxHash             string    `json:"tx_hash"`
	ErrorCode          string    `json:"error_code"`
	ErrorDetail        string    `json:"error_detail"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

type SettlementView struct {
	LedgerID            string    `json:"ledger_id"`
	PaymentID           string    `json:"payment_id"`
	ProviderID          string    `json:"provider_id"`
	InterfaceID         string    `json:"interface_id"`
	RequestDigest       string    `json:"request_digest"`
	ProviderOperationID string    `json:"provider_operation_id,omitempty"`
	SettlementStatus    string    `json:"settlement_status"`
	FulfillmentStatus   string    `json:"fulfillment_status"`
	Payer               string    `json:"payer"`
	PayTo               string    `json:"pay_to"`
	Amount              string    `json:"amount"`
	Asset               string    `json:"asset"`
	Network             string    `json:"network"`
	FacilitatorURL      string    `json:"facilitator_url"`
	TxHash              string    `json:"tx_hash"`
	RequestedAt         time.Time `json:"requested_at"`
	ResolvedAt          time.Time `json:"resolved_at"`
	ErrorDetail         string    `json:"error_detail"`
}

func normalizeProviderInput(input Provider, now time.Time) Provider {
	provider := input
	if strings.TrimSpace(provider.ProviderID) == "" {
		provider.ProviderID = "prov_" + randomHex(8)
	}
	if strings.TrimSpace(provider.OwnerID) == "" {
		provider.OwnerID = provider.ProviderID
	}
	if provider.Status == "" {
		provider.Status = ProviderStatusActive
	}
	if provider.PayoutMode == "" {
		provider.PayoutMode = PayoutModeDirect
	}
	if provider.DefaultNetwork == "" {
		provider.DefaultNetwork = "eip155:84532"
	}
	if provider.DefaultAsset == "" {
		provider.DefaultAsset = "usdc"
	}
	if provider.Metadata == "" {
		provider.Metadata = "{}"
	}
	if provider.DefaultPayTo != "" && !contains(provider.AllowedPayToAddresses, provider.DefaultPayTo) {
		provider.AllowedPayToAddresses = append(provider.AllowedPayToAddresses, provider.DefaultPayTo)
	}
	provider.CreatedAt = now
	provider.UpdatedAt = now
	return provider
}

func normalizeProviderStatus(status ProviderStatus) (ProviderStatus, error) {
	switch ProviderStatus(strings.ToLower(strings.TrimSpace(string(status)))) {
	case ProviderStatusActive:
		return ProviderStatusActive, nil
	case ProviderStatusSuspended:
		return ProviderStatusSuspended, nil
	case ProviderStatusDisabled:
		return ProviderStatusDisabled, nil
	default:
		return "", ErrInvalidProviderStatus
	}
}

func marshalStringList(values []string) (string, error) {
	if values == nil {
		values = []string{}
	}
	encoded, err := json.Marshal(values)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func unmarshalStringList(value string) ([]string, error) {
	if strings.TrimSpace(value) == "" {
		return []string{}, nil
	}
	var items []string
	if err := json.Unmarshal([]byte(value), &items); err != nil {
		return nil, err
	}
	return items, nil
}
