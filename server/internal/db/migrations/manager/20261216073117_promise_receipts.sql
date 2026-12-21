-- The scope is also a digest. No transcript, task title or conversation ID belongs here.
CREATE TABLE promise_receipts (
    scope_hash text NOT NULL CHECK (scope_hash ~ '^[0-9a-f]{64}$'),
    fingerprint text NOT NULL CHECK (fingerprint ~ '^[0-9a-f]{64}$'),
    created_at timestamptz NOT NULL DEFAULT now(),
    pending integer NOT NULL CHECK (pending = 1),
    action_summary text NOT NULL DEFAULT ''
        CHECK (char_length(action_summary) <= 60 AND action_summary IN ('', 'follow-up', 'daily check', 'weekly check', 'recurring check')),
    PRIMARY KEY (scope_hash, fingerprint)
);
CREATE INDEX promise_receipts_expiry ON promise_receipts(created_at);
