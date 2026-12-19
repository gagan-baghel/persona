CREATE TABLE assistant_space_anchors (
    space_slug TEXT NOT NULL CHECK (space_slug ~ '^[a-z][a-z0-9-]{1,31}$'),
    id TEXT NOT NULL CHECK (id ~ '^[a-z0-9][a-z0-9-]{0,63}$'),
    title TEXT NOT NULL,
    active BOOLEAN NOT NULL DEFAULT FALSE,
    goal TEXT NOT NULL,
    -- opaque: projects, relations, boundaries and open are validated by assistant/spaceanchor before every write.
    payload JSONB NOT NULL,
    revision BIGINT NOT NULL DEFAULT 1 CHECK (revision >= 1),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (space_slug, id)
);

CREATE UNIQUE INDEX idx_assistant_space_anchors_one_active
    ON assistant_space_anchors (space_slug) WHERE active;

CREATE INDEX idx_assistant_space_anchors_space
    ON assistant_space_anchors (space_slug, updated_at DESC);
