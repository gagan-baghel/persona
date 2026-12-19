CREATE TABLE assistant_external_watches (
    id text PRIMARY KEY CHECK (id <> ''),
    title text NOT NULL DEFAULT '',
    external_ref jsonb NOT NULL CHECK (jsonb_typeof(external_ref) = 'object' AND external_ref ? 'provider'),
    pre_filter jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(pre_filter) = 'object'),
    -- Go constants: assistantwire.ExternalWatchActionNotify ("notify"), ExternalWatchActionWake ("wake")
    on_match text NOT NULL CHECK (on_match IN ('notify', 'wake')),
    one_shot boolean NOT NULL DEFAULT false,
    -- Go constants: assistantwire.ExternalWatchActive ("active"), ExternalWatchPaused ("paused"), ExternalWatchCompleted ("completed")
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'paused', 'completed')),
    instruction text NOT NULL DEFAULT '',
    machine_id text NOT NULL DEFAULT '',
    session_id text NOT NULL DEFAULT '',
    new_conversation boolean NOT NULL DEFAULT false,
    space text NOT NULL DEFAULT '',
    trigger_count integer NOT NULL DEFAULT 0 CHECK (trigger_count >= 0),
    last_triggered_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX assistant_external_watches_ref_active
    ON assistant_external_watches (external_ref)
    WHERE status = 'active';
CREATE INDEX assistant_external_watches_status_updated
    ON assistant_external_watches (status, updated_at DESC, id);

CREATE TABLE assistant_external_watch_hits (
    watch_id text NOT NULL REFERENCES assistant_external_watches(id) ON DELETE CASCADE,
    event_key text NOT NULL CHECK (event_key <> ''),
    triggered_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (watch_id, event_key)
);

ALTER TABLE assistant_external_bindings
    DROP CONSTRAINT assistant_external_bindings_target_kind_check,
    ADD CONSTRAINT assistant_external_bindings_target_kind_check
        -- Go constants: assistantwire.ExternalTargetDirection ("direction"), ExternalTargetTodo ("todo"), ExternalTargetWatch ("watch")
        CHECK (target_kind IN ('direction', 'todo', 'watch')),
    ADD COLUMN watch_target text GENERATED ALWAYS AS (CASE WHEN target_kind = 'watch' THEN target_id END) STORED,
    ADD CONSTRAINT assistant_external_binding_watch
        FOREIGN KEY (watch_target) REFERENCES assistant_external_watches(id) ON DELETE CASCADE;

CREATE INDEX assistant_external_bindings_watch
    ON assistant_external_bindings (watch_target)
    WHERE watch_target IS NOT NULL;

ALTER TABLE assistant_external_inbox_events
    ADD COLUMN watch_only boolean NOT NULL DEFAULT false;
