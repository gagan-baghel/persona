-- L0 NodeGraph tables: open-vocabulary vertices (nodes), directed permission/epoch-carrying edges (connections),
-- and a durable, idempotent, lease-fenced signal delivery queue (nodegraph_signals).

CREATE TABLE IF NOT EXISTS nodes (
    node_id    TEXT        PRIMARY KEY,
    kind       TEXT        NOT NULL CHECK (kind ~ '^[a-z][a-z0-9_.-]{0,63}$'),
    scope      TEXT        NOT NULL DEFAULT '',
    entity_id  TEXT        NOT NULL,
    state      TEXT        NOT NULL DEFAULT 'active' CHECK (state ~ '^[a-z][a-z0-9_.-]{0,63}$'),
    labels     JSONB       NOT NULL DEFAULT '{}'::jsonb,
    meta       JSONB,
    revision   BIGINT      NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_nodes_kind_scope ON nodes (kind, scope);
CREATE INDEX IF NOT EXISTS idx_nodes_labels_gin ON nodes USING gin (labels);

COMMENT ON COLUMN nodes.meta IS 'opaque: the payload of the node''s owner; the graph stores it without reading it';

CREATE TABLE IF NOT EXISTS connections (
    id          TEXT        PRIMARY KEY,
    src_node_id TEXT        NOT NULL REFERENCES nodes(node_id) ON DELETE CASCADE,
    dst_node_id TEXT        NOT NULL REFERENCES nodes(node_id) ON DELETE CASCADE,
    kind        TEXT        NOT NULL CHECK (kind ~ '^[a-z][a-z0-9_.-]{0,63}$'),
    perms       TEXT[]      NOT NULL DEFAULT '{}'::text[],
    source      TEXT        NOT NULL DEFAULT 'runtime' CHECK (source ~ '^[a-z][a-z0-9_.-]{0,63}$'),
    locked      BOOLEAN     NOT NULL DEFAULT FALSE,
    meta        JSONB       NOT NULL DEFAULT '{}'::jsonb,
    revision    BIGINT      NOT NULL DEFAULT 1,
    epoch       BIGINT      NOT NULL DEFAULT 0,
    expires_at  TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (src_node_id, dst_node_id, kind)
);

CREATE INDEX IF NOT EXISTS idx_connections_src_kind ON connections (src_node_id, kind);
CREATE INDEX IF NOT EXISTS idx_connections_dst_kind ON connections (dst_node_id, kind);
CREATE INDEX IF NOT EXISTS idx_connections_expires_at ON connections (expires_at) WHERE expires_at IS NOT NULL;

CREATE TABLE IF NOT EXISTS nodegraph_signals (
    id              TEXT        PRIMARY KEY,
    kind            TEXT        NOT NULL CHECK (kind ~ '^[a-z][a-z0-9_.-]{0,63}$'),
    src_node_id     TEXT,
    dst_node_id     TEXT        NOT NULL,
    deliver_at      TIMESTAMPTZ NOT NULL,
    idempotency_key TEXT        NOT NULL UNIQUE,
    correlation_id  TEXT        NOT NULL DEFAULT '',
    authority       JSONB       NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(authority) = 'object'),
    epoch           BIGINT      NOT NULL DEFAULT 0,
    lease_edge_id   TEXT,
    state           TEXT        NOT NULL DEFAULT 'pending'
                                CHECK (state IN ('pending', 'leased', 'delivered', 'fenced', 'dead', 'cancelled')),
    payload         JSONB,
    attempts        INT         NOT NULL DEFAULT 0,
    max_attempts    INT         NOT NULL DEFAULT 0,
    generation      BIGINT      NOT NULL DEFAULT 0,
    lease_owner     TEXT        NOT NULL DEFAULT '',
    lease_until     TIMESTAMPTZ,
    last_error      TEXT        NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    delivered_at    TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_nodegraph_signals_due
    ON nodegraph_signals (kind, deliver_at, id)
    WHERE state IN ('pending', 'leased');

CREATE INDEX IF NOT EXISTS idx_nodegraph_signals_dst_state
    ON nodegraph_signals (dst_node_id, state);

COMMENT ON COLUMN nodegraph_signals.payload IS 'opaque: the payload of the signal''s sender; the queue delivers it without reading it';
