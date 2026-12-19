-- Decision evidence bytes are private to one task. Pending imports have ask_key='' and no
-- position uniqueness; a review commits copies with the exact ask timestamp and screenshot slot.
CREATE TABLE decision_images (
    todo_id     text NOT NULL REFERENCES todos(id) ON DELETE CASCADE,
    evidence_id text NOT NULL,
    ask_key     text NOT NULL DEFAULT '',
    position    integer NOT NULL DEFAULT 0,
    mime        text NOT NULL,
    name        text NOT NULL DEFAULT '',
    data        bytea NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (todo_id, evidence_id),
    CHECK (position >= 0),
    CHECK (octet_length(data) > 0)
);

CREATE UNIQUE INDEX decision_images_ask_position
    ON decision_images (todo_id, ask_key, position)
    WHERE ask_key <> '';

CREATE INDEX decision_images_pending_created
    ON decision_images (created_at)
    WHERE ask_key = '';
