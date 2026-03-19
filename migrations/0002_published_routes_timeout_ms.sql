ALTER TABLE published_routes
    ADD COLUMN timeout_ms INT NOT NULL DEFAULT 8000 AFTER upstream_target;
