CREATE TABLE extension_write_receipts (
    request_id text PRIMARY KEY,
    binding_revision bigint NOT NULL,
    expires_at timestamptz NOT NULL,
    result jsonb CHECK (jsonb_typeof(result) = 'object')
);

CREATE INDEX extension_write_receipts_expiry ON extension_write_receipts (expires_at);
