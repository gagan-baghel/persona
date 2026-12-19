CREATE TABLE assistant_conversation_topic_progress (
    logical_conversation_id text NOT NULL,
    topic_id text NOT NULL,
    board_version bigint NOT NULL CHECK (board_version > 0 AND board_version < 9007199254740991),
    history text NOT NULL DEFAULT '',
    epoch bigint NOT NULL DEFAULT 0 CHECK (epoch >= 0),
    projection_version bigint NOT NULL DEFAULT 0 CHECK (projection_version >= 0),
    latest_fingerprint text NOT NULL CHECK (char_length(latest_fingerprint) = 64),
    last_briefed_fingerprint text NOT NULL DEFAULT '' CHECK (char_length(last_briefed_fingerprint) IN (0, 64)),
    payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object' AND octet_length(payload::text) <= 16384),
    reopened_at timestamptz,
    last_briefed_at timestamptz,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (logical_conversation_id, topic_id),
    FOREIGN KEY (logical_conversation_id, topic_id)
        REFERENCES assistant_conversation_topics(logical_conversation_id, id) ON DELETE CASCADE
);

CREATE INDEX assistant_conversation_topic_progress_unbriefed
    ON assistant_conversation_topic_progress(updated_at DESC, logical_conversation_id, topic_id)
    WHERE latest_fingerprint <> last_briefed_fingerprint;

-- Rolling-upgrade fence: an older manager's owner patch must invalidate pending briefings too.
CREATE FUNCTION assistant_conversation_topic_progress_owner_fence() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM assistant_conversation_topic_progress
    WHERE logical_conversation_id = NEW.logical_conversation_id AND topic_id = NEW.id;
    RETURN NEW;
END;
$$;

CREATE TRIGGER assistant_conversation_topic_progress_owner_fence
AFTER UPDATE OF user_override, deleted_at ON assistant_conversation_topics
FOR EACH ROW
WHEN (NEW.user_override OR NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION assistant_conversation_topic_progress_owner_fence();
