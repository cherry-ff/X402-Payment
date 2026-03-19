ALTER TABLE settlement_ledger_entries
    ADD COLUMN recovery_key_hash VARCHAR(128) NOT NULL DEFAULT '' AFTER request_digest;
