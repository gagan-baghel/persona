-- Storage shape constraints for the personal-to-do hand-off tables added by
-- 20261203122720_personal_todo_details.sql. The migration enum/JSON guard
-- (scripts/ci/migration_enum_check.py, #15397, docs/plans/plan-typed-core.md P9)
-- requires every enum-like text column and every JSON column to carry a CHECK.
-- All values written are closed by construction.

-- pt_handoff_receipts.kind stores PersonalTodoHandoffKind from
-- server/internal/modapi/personal_todos.go: "main" | "conversation" | "agent".
ALTER TABLE pt_handoff_receipts
    ADD CONSTRAINT pt_handoff_receipts_kind_check
    CHECK (kind IN ('main', 'conversation', 'agent'));

-- pt_items.checklist is a JSON array of PersonalTodoStep values: the column
-- defaults to '[]' and server/internal/assistant/modules_personal_todos.go
-- marshals a []modapi.PersonalTodoStep before writing it.
ALTER TABLE pt_items
    ADD CONSTRAINT pt_items_checklist_array_check
    CHECK (jsonb_typeof(checklist) = 'array');

-- pt_items.handoffs is a JSON array of PersonalTodoHandoff receipts: the
-- column defaults to '[]' and server/internal/db/personal_todos.go appends
-- with jsonb array concatenation (jsonb_array_length bounds the history).
ALTER TABLE pt_items
    ADD CONSTRAINT pt_items_handoffs_array_check
    CHECK (jsonb_typeof(handoffs) = 'array');
