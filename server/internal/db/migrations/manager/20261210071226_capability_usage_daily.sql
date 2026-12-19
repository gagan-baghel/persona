CREATE TABLE capability_usage_daily (
    manager_id        text        NOT NULL,
    day               date        NOT NULL,
    kind              text        NOT NULL CHECK (kind IN ('tool', 'mcp_server', 'skill', 'cli_tool')),
    name              text        NOT NULL,
    scene             text        NOT NULL,
    calls_total       bigint      NOT NULL,
    calls_direct      bigint      NOT NULL,
    calls_folded      bigint      NOT NULL,
    calls_error       bigint      NOT NULL,
    total_duration_ms bigint      NOT NULL,
    last_used_at      timestamptz NOT NULL,
    PRIMARY KEY (manager_id, day, kind, name, scene)
);
