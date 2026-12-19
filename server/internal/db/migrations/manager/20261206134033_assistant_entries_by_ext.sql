-- Widen the legacy assistant_entries publisher CHECK so managed factbook entries can carry the calling
-- extension's authenticated id (a lowercase slug) in body->>'by', while keeping the four historical publisher
-- values. No table, column or index is added; the payload stays in the existing body jsonb.
--
-- The original inline CHECK is unnamed in the source migration and receives an environment-dependent auto name, so
-- the DO block locates it by its definition (the body ->> 'by' expression) and drops it safely. The block is
-- idempotent: a previously added assistant_entries_by_check is left in place and the ADD is skipped.
DO $$
DECLARE
	c RECORD;
BEGIN
	FOR c IN
		SELECT conname, oid
		FROM pg_constraint
		WHERE conrelid = 'assistant_entries'::regclass
		  AND contype = 'c'
		  AND conname <> 'assistant_entries_by_check'
		  AND replace(pg_get_constraintdef(oid), ' ', '') LIKE '%body->>''by''%'
	LOOP
		EXECUTE format('ALTER TABLE assistant_entries DROP CONSTRAINT %I', c.conname);
	END LOOP;

	IF NOT EXISTS (
		SELECT 1
		FROM pg_constraint
		WHERE conrelid = 'assistant_entries'::regclass
		  AND conname = 'assistant_entries_by_check'
	) THEN
		ALTER TABLE assistant_entries
			ADD CONSTRAINT assistant_entries_by_check
			CHECK (
				body->>'by' IN ('user', 'agent', 'enkeep', 'import')
				OR body->>'by' ~ '^[a-z0-9][a-z0-9_-]{0,127}$'
			);
	END IF;
END $$;
