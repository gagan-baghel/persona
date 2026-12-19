-- Durable deduplication receipts for node mcp.call operations carrying an op_id.
-- Scoped by (machine_id, session_id, op_id) so distinct sessions or machines never collide or read each other's
-- cached tool outputs. Mirrors hub client_ops's recovered_at late-finish grace across manager restarts and slot switches.
-- Expand-only: a new manager table that N-1 managers neither read nor write.
CREATE TABLE IF NOT EXISTS mcp_call_ops (
    machine_id text NOT NULL,
    session_id text NOT NULL,
    op_id text NOT NULL,
    digest text NOT NULL,
    -- Values match db.MCPCallOpPending / MCPCallOpDone / MCPCallOpFailed / MCPCallOpUnknown.
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'done', 'failed', 'unknown')),
    result jsonb CHECK (result IS NULL OR jsonb_typeof(result) = 'object'),
    recovered_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (machine_id, session_id, op_id)
);

CREATE INDEX IF NOT EXISTS mcp_call_ops_created_at_idx ON mcp_call_ops (created_at);
CREATE INDEX IF NOT EXISTS mcp_call_ops_pending_idx ON mcp_call_ops (machine_id, session_id, op_id) WHERE state = 'pending';
