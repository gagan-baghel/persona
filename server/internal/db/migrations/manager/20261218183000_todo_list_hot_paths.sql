-- Hot-path read indexes and expand-only projection for task_plans queue queries:
-- task_plans.has_queue (nullable) avoids detoasting historical task_plans.tasks JSONB blobs when scanning for queued
-- plans. Older binaries leave has_queue NULL, which matches WHERE has_queue IS NOT FALSE so reads safely inspect them.

ALTER TABLE task_plans ADD COLUMN IF NOT EXISTS has_queue boolean;

UPDATE task_plans
SET has_queue = COALESCE(jsonb_path_exists(tasks, '$[*].queue ? (@.type() == "object")'), false)
WHERE has_queue IS NULL;

CREATE INDEX IF NOT EXISTS task_plans_has_queue ON task_plans (updated_at, id) WHERE has_queue IS NOT FALSE;
CREATE INDEX IF NOT EXISTS task_plans_state_updated ON task_plans (state, updated_at, id);
