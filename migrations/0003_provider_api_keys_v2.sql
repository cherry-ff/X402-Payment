ALTER TABLE provider_api_keys
    ADD COLUMN key_id VARCHAR(64) NULL FIRST,
    ADD COLUMN label VARCHAR(255) NOT NULL DEFAULT 'default' AFTER provider_id,
    ADD COLUMN scopes TEXT NOT NULL AFTER api_key_hash,
    ADD COLUMN last_used_at DATETIME(6) NULL AFTER created_at,
    ADD COLUMN revoked_at DATETIME(6) NULL AFTER last_used_at,
    ADD COLUMN revoked_reason VARCHAR(255) NOT NULL DEFAULT '' AFTER revoked_at;

UPDATE provider_api_keys
SET key_id = CONCAT(provider_id, ':default'),
    scopes = '["write"]'
WHERE key_id IS NULL;

ALTER TABLE provider_api_keys
    DROP PRIMARY KEY;

ALTER TABLE provider_api_keys
    MODIFY COLUMN key_id VARCHAR(64) NOT NULL FIRST;

ALTER TABLE provider_api_keys
    ADD PRIMARY KEY (key_id),
    ADD KEY idx_provider_api_keys_provider_created (provider_id, created_at),
    ADD KEY idx_provider_api_keys_provider_revoked (provider_id, revoked_at);
