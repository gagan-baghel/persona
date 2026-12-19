-- Rule suggestion evidence reads decisions still in effect by creation time; keep id as the tie-breaker the query's
-- ORDER BY uses.
CREATE INDEX IF NOT EXISTS todo_decisions_created
    ON todo_decisions (created_at, id);
