-- The pre-topology writer completes edges as resolved and binds PR waits as external_pr.
-- Keep those exact values readable by an N-1 build during rollback. Current readers
-- canonicalize them to satisfied/pr_merged at the DB scan boundary.
ALTER TABLE todo_blockers
    DROP CONSTRAINT todo_blockers_kind_check,
    DROP CONSTRAINT todo_blockers_state_check,
    ADD CONSTRAINT todo_blockers_kind_check CHECK (kind IN ('todo_done', 'external_pr', 'pr_merged', 'manual_wait')),
    ADD CONSTRAINT todo_blockers_state_check CHECK (state IN ('active', 'resolved', 'satisfied', 'cancelled'));

-- An N-1 upsert can reactivate a satisfied edge but does not know the completion
-- columns introduced by the topology migration. Match the current reactivation
-- contract instead of weakening todo_blockers_active_receipt_check.
CREATE FUNCTION todo_blockers_legacy_reactivation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.state <> 'active' AND NEW.edge_epoch = OLD.edge_epoch THEN
        NEW.edge_epoch = OLD.edge_epoch + 1;
    END IF;
    NEW.observed_at = NULL;
    NEW.resolved_at = NULL;
    NEW.wake_pending = false;
    RETURN NEW;
END
$$;

CREATE TRIGGER todo_blockers_legacy_reactivation
    BEFORE UPDATE OF state ON todo_blockers
    FOR EACH ROW WHEN (NEW.state = 'active')
    EXECUTE FUNCTION todo_blockers_legacy_reactivation();

-- external_pr was rejected between topology migration and this file, while the
-- historical live index already deduplicated pr_merged with this normalization.
-- The migration transaction's table lock prevents a legacy writer from racing the
-- new index, so no cross-generation live duplicate can already exist.
CREATE UNIQUE INDEX todo_blockers_live_logical_target_idx ON todo_blockers (
    todo_id,
    (CASE WHEN kind IN ('external_pr', 'pr_merged') THEN 'pr_merged' ELSE kind END),
    (CASE WHEN kind IN ('external_pr', 'pr_merged') THEN lower(rtrim(target_ref, '/')) ELSE target_ref END)
) WHERE state <> 'cancelled';

-- Old PR upserts infer only the primary key. Serialize logical PR insertion with
-- current writers, then adopt an existing live edge's ID so ON CONFLICT (id)
-- updates it instead of surfacing the canonical index violation. Current writers
-- infer the canonical index directly and need no ID rewrite.
CREATE FUNCTION todo_blockers_legacy_pr_insert() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    existing_id text;
BEGIN
    IF NEW.kind IN ('external_pr', 'pr_merged') AND NEW.state <> 'cancelled' THEN
        -- Match LockTodoTx's owner-first order. Otherwise this trigger takes the
        -- advisory lock and the INSERT's FK takes FOR KEY SHARE after it, while a
        -- current writer holds FOR UPDATE and waits for this advisory lock.
        PERFORM 1 FROM todos WHERE id = NEW.todo_id FOR KEY SHARE;
        PERFORM pg_advisory_xact_lock(hashtextextended(
            'todo_blockers:' || NEW.todo_id || ':' || lower(rtrim(NEW.target_ref, '/')), 0));
        IF NEW.kind = 'external_pr' THEN
            SELECT id INTO existing_id
            FROM todo_blockers
            WHERE todo_id = NEW.todo_id
              AND kind IN ('external_pr', 'pr_merged')
              AND lower(rtrim(target_ref, '/')) = lower(rtrim(NEW.target_ref, '/'))
              AND state <> 'cancelled'
            ORDER BY created_at, id
            LIMIT 1;
            IF existing_id IS NOT NULL THEN
                NEW.id = existing_id;
            END IF;
        END IF;
    END IF;
    RETURN NEW;
END
$$;

CREATE TRIGGER todo_blockers_legacy_pr_insert
    BEFORE INSERT ON todo_blockers
    FOR EACH ROW EXECUTE FUNCTION todo_blockers_legacy_pr_insert();
