ALTER TABLE todo_appointments
    ADD COLUMN IF NOT EXISTS title text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS due_at timestamptz,
    ADD COLUMN IF NOT EXISTS done_at timestamptz,
    ADD COLUMN IF NOT EXISTS updated_at timestamptz;

UPDATE todo_appointments SET title = t.title, due_at = t.due_at, done_at = t.done_at, updated_at = t.updated_at
FROM todos t
WHERE todo_appointments.updated_at IS NULL AND todo_appointments.todo_id = t.id
    AND t.item_type = 'personal' AND t.origin = '';

UPDATE todo_appointments SET updated_at = installed_at WHERE updated_at IS NULL;

CREATE INDEX IF NOT EXISTS todo_appointments_active_due ON todo_appointments(due_at)
    WHERE done_at IS NULL AND due_at IS NOT NULL;
