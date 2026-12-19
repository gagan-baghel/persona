ALTER TABLE capability_usage_daily
    ADD COLUMN calls_discovered bigint NOT NULL DEFAULT 0;
