-- Legacy UPDATE already owns the profile tuple when its row trigger runs.
-- Direct writers pin that same tuple before the advisory lock and any seat.
-- Fence first creation only on a fresh database. Unrelated settings writes
-- (including writer lease renewal) must never queue behind this projection.
CREATE OR REPLACE FUNCTION assistant_lock_supervisors() RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (SELECT FROM settings WHERE key='assistant') THEN
        LOCK TABLE settings IN SHARE ROW EXCLUSIVE MODE;
    END IF;
    PERFORM 1 FROM settings WHERE key='assistant' FOR UPDATE;
    PERFORM pg_advisory_xact_lock(hashtext('assistant_supervisors'));
END $$;

CREATE OR REPLACE FUNCTION assistant_lock_projection() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF pg_trigger_depth()=1 THEN
        PERFORM assistant_lock_supervisors();
    END IF;
    RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS assistant_lock_projection ON assistant_supervisors;
CREATE TRIGGER assistant_lock_projection BEFORE INSERT OR UPDATE OR DELETE ON assistant_supervisors
    FOR EACH STATEMENT EXECUTE FUNCTION assistant_lock_projection();
DROP TRIGGER IF EXISTS assistant_lock_projection ON assistant_outside_directions;
CREATE TRIGGER assistant_lock_projection BEFORE INSERT OR UPDATE OR DELETE ON assistant_outside_directions
    FOR EACH STATEMENT EXECUTE FUNCTION assistant_lock_projection();

-- These records can change eligibility, including by first insert. Wait
-- for any ongoing assignment before committing the change. Validation
-- reads them without taking a second set of tuple locks.
CREATE OR REPLACE FUNCTION assistant_guard_candidate() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_advisory_xact_lock(hashtext('assistant_supervisor_candidate:' || NEW.key));
    RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS assistant_guard_candidate ON settings;
CREATE TRIGGER assistant_guard_candidate AFTER INSERT OR UPDATE ON settings
    FOR EACH ROW WHEN (NEW.key IN ('assistant.archived','assistant.deleted_conversations','assistant.external_agent_origins','assistant.guests','assistant.origins'))
    EXECUTE FUNCTION assistant_guard_candidate();

ALTER TABLE assistant_supervisors ADD COLUMN IF NOT EXISTS end_reason text NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_assistant_supervisor_terms
    ON assistant_supervisors(conversation_id,seat_id DESC) WHERE scope='direction';

CREATE OR REPLACE FUNCTION assistant_sync_directions(profile jsonb, book jsonb)
RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    leaders jsonb := CASE WHEN jsonb_typeof(profile->'leaders')='array' THEN profile->'leaders' ELSE '[]' END;
BEGIN
    IF pg_trigger_depth()=0 THEN PERFORM assistant_lock_supervisors(); END IF;
    IF jsonb_typeof(book) IS DISTINCT FROM 'object' THEN book := '{}'; END IF;
    leaders := leaders - coalesce(profile->>'main','') - coalesce(profile->>'background_supervisor','');
    UPDATE assistant_supervisors SET ended_at=clock_timestamp(),updated_at=now()
    WHERE scope='direction' AND ended_at IS NULL AND NOT (leaders ? conversation_id);

    INSERT INTO assistant_supervisors(conversation_id,scope,sort_order)
    SELECT id,'direction',ord FROM (
        SELECT id,min(pos)-1 AS ord FROM jsonb_array_elements_text(leaders) WITH ORDINALITY AS a(id,pos)
        WHERE id !~ '[[:space:]]' AND id<>'' GROUP BY id
    ) wanted WHERE NOT EXISTS (
        SELECT FROM assistant_supervisors s WHERE s.conversation_id=wanted.id AND s.ended_at IS NULL AND s.sort_order=wanted.ord
    )
    ON CONFLICT (conversation_id) WHERE ended_at IS NULL DO UPDATE
        SET sort_order=excluded.sort_order,updated_at=now()
        WHERE assistant_supervisors.scope='direction' AND assistant_supervisors.sort_order<>excluded.sort_order;
    IF EXISTS (SELECT FROM assistant_supervisors WHERE scope='space' AND ended_at IS NULL AND leaders ? conversation_id) THEN
        RAISE EXCEPTION 'Conversation already supervises a space' USING ERRCODE='23505';
    END IF;

    -- A legacy book can retain an inactive entry with no usable end date.
    INSERT INTO assistant_supervisors(conversation_id,scope,ended_at)
    SELECT key,'direction',CASE WHEN pg_input_is_valid(value->>'ended_at','timestamptz')
        THEN (value->>'ended_at')::timestamptz ELSE now() END FROM jsonb_each(book)
    WHERE key<>'' AND key !~ '[[:space:]]' AND key IS DISTINCT FROM profile->>'main'
      AND key IS DISTINCT FROM profile->>'background_supervisor'
      AND NOT EXISTS (SELECT FROM assistant_supervisors WHERE scope='direction' AND conversation_id=key);

    WITH details AS (
        SELECT key AS id, coalesce(value->>'name','') AS label,coalesce(value->>'name_by','') AS author,
            coalesce(nullif(value->'projects','null'::jsonb),
              CASE WHEN NOT (value ? 'projects') AND value->>'project'<>'' THEN jsonb_build_array(value->>'project') ELSE '[]'::jsonb END) AS projects,
            coalesce(value->>'notes','') AS notes, coalesce(value->>'notes_in_effect','') AS effective,
            coalesce(value->>'role_in_effect','') AS role_word,coalesce(value->>'machine_id','') AS machine,
            CASE WHEN pg_input_is_valid(value->>'at','timestamptz') THEN (value->>'at')::timestamptz END AS started,
            CASE WHEN o.direction_id IS NULL THEN nullif(value->'outside','null'::jsonb)
                 ELSE jsonb_build_object('machine_id',o.machine_id,'session_id',o.session_id) END AS binding
        FROM jsonb_each(book) LEFT JOIN assistant_outside_directions o ON o.direction_id=key
    ), desired AS (
        SELECT d.*, live.seat_id,CASE WHEN live.seat_id=first_id THEN coalesce(d.started,live.created_at)
            ELSE live.created_at END AS created
        FROM details d JOIN LATERAL (
            SELECT seat_id,created_at,min(seat_id) OVER () first_id FROM assistant_supervisors
            WHERE scope='direction' AND conversation_id=d.id ORDER BY seat_id DESC LIMIT 1
        ) live ON true
    )
    UPDATE assistant_supervisors s SET name=d.label,name_by=d.author,projects_json=d.projects,
        notes=d.notes,notes_in_effect=d.effective,role_in_effect=d.role_word,machine_id=d.machine,
        outside_json=d.binding,created_at=d.created,updated_at=now()
    FROM desired d WHERE s.seat_id=d.seat_id AND
        (s.name,s.name_by,s.projects_json,s.notes,s.notes_in_effect,s.role_in_effect,s.machine_id,s.outside_json,s.created_at)
        IS DISTINCT FROM (d.label,d.author,d.projects,d.notes,d.effective,d.role_word,d.machine,d.binding,d.created);

    UPDATE assistant_supervisors s SET outside_json=jsonb_build_object('machine_id',o.machine_id,'session_id',o.session_id),updated_at=now()
    FROM assistant_outside_directions o WHERE s.scope='direction' AND s.conversation_id=o.direction_id
      AND NOT (book ? o.direction_id) AND s.ended_at IS NULL
      AND s.outside_json IS DISTINCT FROM jsonb_build_object('machine_id',o.machine_id,'session_id',o.session_id);
END $$;

CREATE OR REPLACE FUNCTION assistant_direction_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF pg_trigger_depth()>1 THEN RETURN NULL; END IF;
    IF TG_TABLE_NAME='settings' THEN
        IF TG_OP='UPDATE' AND NEW.key='assistant' AND NEW.value->'leaders' IS NOT DISTINCT FROM OLD.value->'leaders'
            AND NEW.value->'main' IS NOT DISTINCT FROM OLD.value->'main'
            AND NEW.value->'background_supervisor' IS NOT DISTINCT FROM OLD.value->'background_supervisor' THEN RETURN NULL; END IF;
    ELSE
        -- The binding table is authoritative, including an explicit removal.
        IF TG_OP='DELETE' OR (TG_OP='UPDATE' AND OLD.direction_id<>NEW.direction_id) THEN
            UPDATE assistant_supervisors SET outside_json=NULL,updated_at=now()
              WHERE scope='direction' AND conversation_id=OLD.direction_id AND ended_at IS NULL AND outside_json IS NOT NULL;
        END IF;
        IF TG_OP<>'DELETE' THEN
            UPDATE assistant_supervisors SET outside_json=jsonb_build_object('machine_id',NEW.machine_id,'session_id',NEW.session_id),updated_at=now()
              WHERE scope='direction' AND conversation_id=NEW.direction_id AND ended_at IS NULL
                AND outside_json IS DISTINCT FROM jsonb_build_object('machine_id',NEW.machine_id,'session_id',NEW.session_id);
        END IF;
        RETURN NULL;
    END IF;
    PERFORM pg_advisory_xact_lock(hashtext('assistant_supervisors'));
    PERFORM assistant_sync_directions((SELECT value FROM settings WHERE key='assistant'),
                                     (SELECT value FROM settings WHERE key='assistant.directions'));
    RETURN NULL;
END $$;
-- A profile CAS can still need the direction book or a companion row.
-- Do not hold the projection lock while acquiring those rows. WHEN is
-- evaluated when queued, so reverse projection cannot enqueue another sync.
DROP TRIGGER IF EXISTS assistant_direction_change ON settings;
CREATE CONSTRAINT TRIGGER assistant_direction_change AFTER INSERT OR UPDATE ON settings
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW
    WHEN (pg_trigger_depth()=0 AND NEW.key IN ('assistant','assistant.directions'))
    EXECUTE FUNCTION assistant_direction_change();

DROP TRIGGER IF EXISTS assistant_binding_change ON assistant_outside_directions;
CREATE TRIGGER assistant_binding_change AFTER INSERT OR UPDATE OR DELETE ON assistant_outside_directions
    FOR EACH ROW EXECUTE FUNCTION assistant_direction_change();

CREATE OR REPLACE FUNCTION assistant_project_leaders() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ids jsonb;
BEGIN
    PERFORM pg_advisory_xact_lock(hashtext('assistant_supervisors'));
    IF pg_trigger_depth()>1 OR (TG_OP='INSERT' AND NEW.scope='space') OR
       (TG_OP='DELETE' AND OLD.scope='space') OR
       (TG_OP='UPDATE' AND OLD.scope='space' AND NEW.scope='space') THEN RETURN NULL; END IF;
    IF TG_OP='UPDATE' AND (OLD.scope,OLD.conversation_id,OLD.sort_order,OLD.ended_at IS NULL)
        IS NOT DISTINCT FROM (NEW.scope,NEW.conversation_id,NEW.sort_order,NEW.ended_at IS NULL) THEN RETURN NULL; END IF;
    SELECT coalesce(jsonb_agg(conversation_id ORDER BY sort_order,seat_id),'[]')
    INTO ids FROM assistant_supervisors WHERE scope='direction' AND ended_at IS NULL;
    -- A real membership change must advance CAS exactly once.
    IF EXISTS (SELECT FROM settings WHERE key='assistant' AND coalesce(nullif(value->'leaders','null'),'[]')=ids)
       OR (ids='[]' AND NOT EXISTS (SELECT FROM settings WHERE key='assistant')) THEN RETURN NULL; END IF;
    INSERT INTO settings(key,value) VALUES ('assistant',jsonb_build_object('leaders',ids))
    ON CONFLICT (key) DO UPDATE SET value=jsonb_set(settings.value,'{leaders}',ids),updated_at=now()
    WHERE settings.value->'leaders' IS DISTINCT FROM ids;
    RETURN NULL;
END $$;

UPDATE assistant_supervisors s SET ended_at=now(),updated_at=now(),end_reason='archived'
FROM assistant_tracks t WHERE t.slug=s.space_slug AND s.scope='space' AND t.archived_at IS NOT NULL AND s.ended_at IS NULL;
SELECT assistant_sync_directions((SELECT value FROM settings WHERE key='assistant'),
                                 (SELECT value FROM settings WHERE key='assistant.directions'));
