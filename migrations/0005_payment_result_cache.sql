CREATE TABLE payment_result_cache (
    payment_id VARCHAR(128) PRIMARY KEY,
    provider_id VARCHAR(64) NOT NULL,
    interface_id VARCHAR(128) NOT NULL,
    request_digest VARCHAR(128) NOT NULL,
    buyer_http_status INT NOT NULL,
    response_headers TEXT NOT NULL,
    response_body MEDIUMBLOB NOT NULL,
    created_at DATETIME(6) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    KEY idx_payment_result_provider_interface (provider_id, interface_id),
    KEY idx_payment_result_request_digest (request_digest)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
