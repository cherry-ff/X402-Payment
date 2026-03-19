ALTER TABLE settlement_ledger_entries
    ADD COLUMN provider_operation_id VARCHAR(128) NOT NULL DEFAULT '' AFTER recovery_key_hash;
