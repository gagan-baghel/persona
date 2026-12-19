-- Durable deduplication receipts for POST /api/v1/assistant/conversations carrying X-Persona-Op-Id (#23538).
-- Scoped by op_id with caller and payload digest checks; matches hub client_ops retention (30 days) and
-- recovered_at late-finish grace across manager restarts and slot switches.
-- Expand-only: a new manager table that N-1 managers neither read nor write.
CREATE TABLE IF NOT EXISTS assistant_start_ops (
    op_id text PRIMARY KEY,
    caller text NOT NULL DEFAULT '',
    digest text NOT NULL,
    -- Values match db.AssistantStartOpPending / AssistantStartOpDone / AssistantStartOpFailed / AssistantStartOpUnknown.
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'done', 'failed', 'unknown')),
    result jsonb CHECK (result IS NULL OR jsonb_typeof(result) = 'object'),
    recovered_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS assistant_start_ops_created_at_idx ON assistant_start_ops (created_at);
CREATE INDEX IF NOT EXISTS assistant_start_ops_pending_idx ON assistant_start_ops (op_id) WHERE state = 'pending';
