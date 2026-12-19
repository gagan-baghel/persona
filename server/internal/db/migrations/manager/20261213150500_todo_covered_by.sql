-- A supervisor may accept or park a task because the remaining work is already being carried by another open,
-- actively worked task (#31238). covered_by names that covering task; it is a lightweight forward relation (unlike
-- merged_into, which closes the source and transfers its topology). One cover per source for now; the hub validates
-- the target is open and has an active Agent when the switch is on. Empty means "not covered by another task".
ALTER TABLE todos
    ADD COLUMN IF NOT EXISTS covered_by text NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS todos_covered_by_idx ON todos (covered_by) WHERE covered_by <> '';
