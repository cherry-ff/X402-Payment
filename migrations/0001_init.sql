CREATE TABLE providers (
    provider_id VARCHAR(64) PRIMARY KEY,
    owner_id VARCHAR(64) NOT NULL,
    display_name VARCHAR(255) NOT NULL,
    status VARCHAR(32) NOT NULL,
    default_network VARCHAR(64) NOT NULL,
    default_asset VARCHAR(64) NOT NULL,
    default_pay_to VARCHAR(255) NOT NULL,
    allowed_pay_to_addresses TEXT NOT NULL,
    payout_mode VARCHAR(32) NOT NULL,
    metadata TEXT NOT NULL,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE provider_api_keys (
    provider_id VARCHAR(64) NOT NULL,
    api_key_hash CHAR(64) NOT NULL,
    created_at DATETIME(6) NOT NULL,
    PRIMARY KEY (provider_id),
    UNIQUE KEY uk_provider_api_keys_hash (api_key_hash),
    CONSTRAINT fk_provider_api_keys_provider
        FOREIGN KEY (provider_id) REFERENCES providers (provider_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE paid_interface_manifests (
    provider_id VARCHAR(64) NOT NULL,
    interface_id VARCHAR(128) NOT NULL,
    version VARCHAR(32) NOT NULL,
    title VARCHAR(255) NOT NULL,
    description TEXT NOT NULL,
    public_method VARCHAR(16) NOT NULL,
    public_path VARCHAR(255) NOT NULL,
    upstream_mode VARCHAR(32) NOT NULL,
    upstream_target VARCHAR(1024) NOT NULL,
    price VARCHAR(78) NOT NULL,
    network VARCHAR(64) NOT NULL,
    asset VARCHAR(64) NOT NULL,
    pay_to VARCHAR(255) NOT NULL,
    scheme VARCHAR(32) NOT NULL,
    payment_identifier_required TINYINT(1) NOT NULL,
    interface_type VARCHAR(32) NOT NULL,
    execution_mode VARCHAR(32) NOT NULL,
    auth_mode VARCHAR(32) NOT NULL,
    timeout_ms INT NOT NULL,
    request_schema TEXT NOT NULL,
    response_schema TEXT NOT NULL,
    status VARCHAR(32) NOT NULL,
    extensions TEXT NOT NULL,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    PRIMARY KEY (provider_id, interface_id, version),
    CONSTRAINT fk_manifests_provider
        FOREIGN KEY (provider_id) REFERENCES providers (provider_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE published_routes (
    route_id VARCHAR(255) PRIMARY KEY,
    provider_id VARCHAR(64) NOT NULL,
    interface_id VARCHAR(128) NOT NULL,
    version VARCHAR(32) NOT NULL,
    method VARCHAR(16) NOT NULL,
    path_pattern VARCHAR(255) NOT NULL,
    route_config TEXT NOT NULL,
    adapter_type VARCHAR(64) NOT NULL,
    execution_policy VARCHAR(64) NOT NULL,
    price VARCHAR(78) NOT NULL,
    network VARCHAR(64) NOT NULL,
    asset VARCHAR(64) NOT NULL,
    pay_to VARCHAR(255) NOT NULL,
    upstream_target VARCHAR(1024) NOT NULL,
    compiled_at DATETIME(6) NOT NULL,
    UNIQUE KEY uk_published_routes_method_path (method, path_pattern),
    CONSTRAINT fk_published_routes_manifest
        FOREIGN KEY (provider_id, interface_id, version)
        REFERENCES paid_interface_manifests (provider_id, interface_id, version)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE invocation_records (
    invocation_id VARCHAR(128) PRIMARY KEY,
    payment_id VARCHAR(128) NOT NULL,
    provider_id VARCHAR(64) NOT NULL,
    interface_id VARCHAR(128) NOT NULL,
    request_digest VARCHAR(128) NOT NULL,
    settlement_status VARCHAR(32) NOT NULL,
    fulfillment_status VARCHAR(32) NOT NULL,
    upstream_http_status INT NOT NULL,
    buyer_http_status INT NOT NULL,
    tx_hash VARCHAR(255) NOT NULL,
    error_code VARCHAR(64) NOT NULL,
    error_detail TEXT NOT NULL,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    KEY idx_invocations_payment_id (payment_id),
    KEY idx_invocations_provider_interface (provider_id, interface_id),
    KEY idx_invocations_request_digest (request_digest)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE settlement_ledger_entries (
    ledger_id VARCHAR(255) PRIMARY KEY,
    payment_id VARCHAR(128) NOT NULL,
    provider_id VARCHAR(64) NOT NULL,
    interface_id VARCHAR(128) NOT NULL,
    request_digest VARCHAR(128) NOT NULL,
    settlement_status VARCHAR(32) NOT NULL,
    fulfillment_status VARCHAR(32) NOT NULL,
    payer VARCHAR(255) NOT NULL,
    pay_to VARCHAR(255) NOT NULL,
    amount VARCHAR(78) NOT NULL,
    asset VARCHAR(64) NOT NULL,
    network VARCHAR(64) NOT NULL,
    facilitator_url VARCHAR(1024) NOT NULL,
    tx_hash VARCHAR(255) NOT NULL,
    requested_at DATETIME(6) NOT NULL,
    resolved_at DATETIME(6) NOT NULL,
    error_detail TEXT NOT NULL,
    UNIQUE KEY uk_settlement_ledger_payment_id (payment_id),
    KEY idx_settlement_provider_interface (provider_id, interface_id),
    KEY idx_settlement_request_digest (request_digest)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE audit_events (
    audit_event_id BIGINT AUTO_INCREMENT PRIMARY KEY,
    provider_id VARCHAR(64) NOT NULL,
    interface_id VARCHAR(128) NOT NULL,
    payment_id VARCHAR(128) NOT NULL,
    event_type VARCHAR(64) NOT NULL,
    payload TEXT NOT NULL,
    created_at DATETIME(6) NOT NULL,
    KEY idx_audit_provider_interface (provider_id, interface_id),
    KEY idx_audit_payment_id (payment_id),
    KEY idx_audit_event_type (event_type)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
