-- A conversation can hold successive seats. Only live seats exclude one another.
CREATE TABLE IF NOT EXISTS assistant_supervisors (
    seat_id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    conversation_id text NOT NULL CHECK (btrim(conversation_id) <> ''),
    scope text NOT NULL CHECK (scope IN ('direction','space')),
    space_slug text NOT NULL DEFAULT '',
    name text NOT NULL DEFAULT '',
    name_by text NOT NULL DEFAULT '',
    -- opaque: direction project references from the assistant's direction book
    projects_json jsonb NOT NULL DEFAULT '[]',
    notes text NOT NULL DEFAULT '',
    notes_in_effect text NOT NULL DEFAULT '',
    role_in_effect text NOT NULL DEFAULT '',
    machine_id text NOT NULL DEFAULT '',
    -- opaque: optional external direction binding, never a space binding
    outside_json jsonb,
    sort_order int NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    ended_at timestamptz,
    CHECK ((scope='direction' AND space_slug='') OR
           (scope='space' AND btrim(space_slug)<>'' AND machine_id='' AND outside_json IS NULL))
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_assistant_supervisors_active_conversation
    ON assistant_supervisors(conversation_id) WHERE ended_at IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_assistant_supervisors_active_space
    ON assistant_supervisors(space_slug) WHERE scope='space' AND ended_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_assistant_supervisors_active_scope
    ON assistant_supervisors(scope,sort_order) WHERE ended_at IS NULL;

-- The old profile editor (including a rolled-back manager) still submits ordered
-- direction IDs. Apply that command in its own transaction, preserving past terms.
CREATE OR REPLACE FUNCTION assistant_sync_directions(profile jsonb, book jsonb)
RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    leaders jsonb := CASE WHEN jsonb_typeof(profile->'leaders')='array' THEN profile->'leaders' ELSE '[]' END;
BEGIN
    IF jsonb_typeof(book) IS DISTINCT FROM 'object' THEN book := '{}'; END IF;
    UPDATE assistant_supervisors SET ended_at=now(),updated_at=now()
    WHERE scope='direction' AND ended_at IS NULL AND
        (NOT (leaders ? conversation_id) OR conversation_id=profile->>'main');

    INSERT INTO assistant_supervisors(conversation_id,scope,sort_order)
    SELECT id,'direction',min(pos)-1 FROM jsonb_array_elements_text(leaders) WITH ORDINALITY AS a(id,pos)
    WHERE btrim(id)<>'' AND id IS DISTINCT FROM profile->>'main' GROUP BY id
    ON CONFLICT (conversation_id) WHERE ended_at IS NULL DO UPDATE
        SET sort_order=excluded.sort_order,updated_at=now()
        WHERE assistant_supervisors.scope='direction' AND assistant_supervisors.sort_order<>excluded.sort_order;
    IF EXISTS (SELECT FROM assistant_supervisors WHERE scope='space' AND ended_at IS NULL AND leaders ? conversation_id) THEN
        RAISE EXCEPTION 'Conversation already supervises a space' USING ERRCODE='23505';
    END IF;

    INSERT INTO assistant_supervisors(conversation_id,scope,ended_at)
    SELECT key,'direction',(value->>'ended_at')::timestamptz FROM jsonb_each(book)
    WHERE btrim(key)<>'' AND pg_input_is_valid(value->>'ended_at','timestamptz')
      AND NOT EXISTS (SELECT FROM assistant_supervisors WHERE scope='direction' AND conversation_id=key);

    WITH details AS (
        SELECT key AS id,value AS d,
            CASE WHEN o.direction_id IS NULL THEN nullif(value->'outside','null'::jsonb) ELSE jsonb_build_object('machine_id',o.machine_id,'session_id',o.session_id) END AS binding
        FROM jsonb_each(book) LEFT JOIN assistant_outside_directions o ON o.direction_id=key
    )
    UPDATE assistant_supervisors s SET name=coalesce(d->>'name',''), name_by=coalesce(d->>'name_by',''),
        projects_json=coalesce(d->'projects',CASE WHEN d->>'project'<>'' THEN jsonb_build_array(d->>'project') ELSE '[]' END),
        notes=coalesce(d->>'notes',''),notes_in_effect=coalesce(d->>'notes_in_effect',''),
        role_in_effect=coalesce(d->>'role_in_effect',''), machine_id=coalesce(d->>'machine_id',''),
        outside_json=binding,updated_at=now(),
        ended_at=CASE WHEN s.ended_at IS NOT NULL AND pg_input_is_valid(d->>'ended_at','timestamptz')
                      THEN (d->>'ended_at')::timestamptz ELSE s.ended_at END
    FROM details WHERE s.scope='direction' AND s.conversation_id=id
        AND s.seat_id=(SELECT max(seat_id) FROM assistant_supervisors WHERE scope='direction' AND conversation_id=id);
    UPDATE assistant_supervisors s SET outside_json=jsonb_build_object('machine_id',o.machine_id,'session_id',o.session_id)
    FROM assistant_outside_directions o WHERE s.scope='direction' AND s.conversation_id=o.direction_id AND s.outside_json IS NULL;
END $$;

CREATE OR REPLACE FUNCTION assistant_direction_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF pg_trigger_depth()>1 THEN RETURN NEW; END IF;
    IF TG_TABLE_NAME='settings' THEN
        IF TG_OP='UPDATE' AND NEW.key='assistant' AND NEW.value->'leaders' IS NOT DISTINCT FROM OLD.value->'leaders'
            AND NEW.value->'main' IS NOT DISTINCT FROM OLD.value->'main' THEN RETURN NEW; END IF;
    END IF;
    PERFORM pg_advisory_xact_lock(hashtext('assistant_supervisors'));
    PERFORM assistant_sync_directions((SELECT value FROM settings WHERE key='assistant'),
                                     (SELECT value FROM settings WHERE key='assistant.directions'));
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS assistant_direction_change ON settings;
CREATE TRIGGER assistant_direction_change AFTER INSERT OR UPDATE ON settings
    FOR EACH ROW WHEN (NEW.key IN ('assistant','assistant.directions')) EXECUTE FUNCTION assistant_direction_change();
DROP TRIGGER IF EXISTS assistant_binding_change ON assistant_outside_directions;
CREATE TRIGGER assistant_binding_change AFTER INSERT ON assistant_outside_directions
    FOR EACH ROW EXECUTE FUNCTION assistant_direction_change();
SELECT assistant_sync_directions((SELECT value FROM settings WHERE key='assistant'),
                                 (SELECT value FROM settings WHERE key='assistant.directions'));

-- New direction writers project just the live ordered IDs into the legacy
-- profile. Nested writes are already applying a profile command.
CREATE OR REPLACE FUNCTION assistant_project_leaders() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ids jsonb;
BEGIN
    IF (TG_OP='INSERT' AND NEW.scope='space') OR
       (TG_OP='DELETE' AND OLD.scope='space') OR
       (TG_OP='UPDATE' AND OLD.scope='space' AND NEW.scope='space') THEN RETURN NULL; END IF;
    SELECT coalesce(jsonb_agg(conversation_id ORDER BY sort_order,seat_id),'[]')
    INTO ids FROM assistant_supervisors WHERE scope='direction' AND ended_at IS NULL;
    INSERT INTO settings(key,value) VALUES ('assistant',jsonb_build_object('leaders',ids))
    ON CONFLICT (key) DO UPDATE SET value=jsonb_set(settings.value,'{leaders}',ids),updated_at=now()
    WHERE settings.value->'leaders' IS DISTINCT FROM ids;
    RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS assistant_project_leaders ON assistant_supervisors;
CREATE TRIGGER assistant_project_leaders AFTER INSERT OR UPDATE OR DELETE ON assistant_supervisors
    FOR EACH ROW WHEN (pg_trigger_depth()=0) EXECUTE FUNCTION assistant_project_leaders();
