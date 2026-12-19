-- Monotonic per-key revision on manager settings so compare-and-set works across all JSON shapes
-- (arrays such as assistant.tasks and assistant.runs, maps such as assistant.brief_fallbacks,
-- and objects such as assistant.relay) without changing the stored JSON format for older builds.
-- Additive: an older binary ignores this column and its writes still advance revision via the trigger.
ALTER TABLE settings ADD COLUMN IF NOT EXISTS revision bigint NOT NULL DEFAULT 1;

CREATE OR REPLACE FUNCTION settings_bump_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.revision IS NULL OR NEW.revision < 1 THEN
            NEW.revision := 1;
        END IF;
    ELSE
        NEW.revision := OLD.revision + 1;
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS settings_bump_revision ON settings;
CREATE TRIGGER settings_bump_revision
    BEFORE INSERT OR UPDATE ON settings
    FOR EACH ROW EXECUTE FUNCTION settings_bump_revision();
