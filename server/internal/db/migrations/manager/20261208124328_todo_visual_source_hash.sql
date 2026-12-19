-- Adaptive canvases compare semantic material rather than the activity clock. Existing rows
-- keep an empty hash until their next automatic visual write; the journey treats that one
-- legacy state as needing a refresh, then stores the current hash.
ALTER TABLE todo_visuals ADD COLUMN IF NOT EXISTS source_hash text NOT NULL DEFAULT '';
ALTER TABLE todo_visuals ADD COLUMN IF NOT EXISTS observation_hash text NOT NULL DEFAULT '';
ALTER TABLE todo_visuals ADD COLUMN IF NOT EXISTS revision bigint NOT NULL DEFAULT 0;
-- source_rev remains the monotonic legacy write floor. observed_rev is the external-freshness
-- bound rendered by this canvas; a hash-certified refresh may lower it after an old activity
-- clock raised source_rev, without lowering the floor used to reject delayed N-1 writes.
ALTER TABLE todo_visuals ADD COLUMN IF NOT EXISTS observed_rev timestamptz NOT NULL DEFAULT 'epoch';
UPDATE todo_visuals SET observed_rev = source_rev WHERE observed_rev = 'epoch';

-- N-1 binaries do not know the new columns. Their UPDATE leaves revision unchanged;
-- treat that as an uncertified write and advance the CAS revision on their behalf.
CREATE OR REPLACE FUNCTION todo_visual_invalidate_legacy_write() RETURNS trigger AS $$
BEGIN
    IF NEW.revision = OLD.revision THEN
        NEW.revision = OLD.revision + 1;
        NEW.source_hash = '';
        NEW.observation_hash = '';
        NEW.observed_rev = NEW.source_rev;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS todo_visual_invalidate_legacy_write ON todo_visuals;
CREATE TRIGGER todo_visual_invalidate_legacy_write
    BEFORE UPDATE ON todo_visuals
    FOR EACH ROW EXECUTE FUNCTION todo_visual_invalidate_legacy_write();

-- Reverse-order rollback for operators (the migration framework applies forward files only):
-- DROP TRIGGER IF EXISTS todo_visual_invalidate_legacy_write ON todo_visuals;
-- DROP FUNCTION IF EXISTS todo_visual_invalidate_legacy_write();
-- ALTER TABLE todo_visuals DROP COLUMN observed_rev;
-- ALTER TABLE todo_visuals DROP COLUMN observation_hash;
-- ALTER TABLE todo_visuals DROP COLUMN revision;
-- ALTER TABLE todo_visuals DROP COLUMN source_hash;
