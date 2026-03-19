ALTER TABLE payment_result_cache
    ADD COLUMN retention_class VARCHAR(32) NOT NULL DEFAULT 'ephemeral' AFTER response_body,
    ADD COLUMN retain_until DATETIME(6) NULL AFTER retention_class,
    ADD KEY idx_payment_result_retain_until (retain_until);
