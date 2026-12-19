-- Material receipts are keyed by canonical source URL and projected by the personal-todo tools
-- (server/internal/modapi/personal_todos.go). The domain enforces the object shape on this new column
-- without a direct table CHECK, which would restrict N-1 writes before the column ships.
CREATE DOMAIN personal_todo_material_receipts AS jsonb
    CONSTRAINT pt_items_material_receipts_object CHECK (jsonb_typeof(VALUE) = 'object');

ALTER TABLE pt_items
    ADD COLUMN material_receipts personal_todo_material_receipts NOT NULL DEFAULT '{}'::jsonb;
