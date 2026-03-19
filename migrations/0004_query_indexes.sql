ALTER TABLE providers
    ADD KEY idx_providers_status_created_at (status, created_at),
    ADD KEY idx_providers_created_at (created_at);

ALTER TABLE invocation_records
    ADD KEY idx_invocations_provider_created_at (provider_id, created_at),
    ADD KEY idx_invocations_provider_payment_created_at (provider_id, payment_id, created_at);

ALTER TABLE settlement_ledger_entries
    ADD KEY idx_settlement_provider_requested_at (provider_id, requested_at),
    ADD KEY idx_settlement_provider_status_requested_at (provider_id, settlement_status, requested_at);

ALTER TABLE audit_events
    ADD KEY idx_audit_provider_created_at (provider_id, created_at, audit_event_id),
    ADD KEY idx_audit_provider_event_created_at (provider_id, event_type, created_at, audit_event_id);
