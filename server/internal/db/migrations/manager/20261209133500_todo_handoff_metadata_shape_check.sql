-- The compact-handoff metadata column is always a JSON object ({TargetTier, Budget, ...}); the
-- introducing migration only set a jsonb default. Add the shape CHECK required by the migration
-- enum/JSON guard (#15397) as a separate expand-only migration so the already-merged migration stays
-- frozen. Existing rows carry the '{}' default or object payloads and satisfy the constraint.
ALTER TABLE todo_context_handoffs
  ADD CONSTRAINT todo_context_handoffs_metadata_object_chk
  CHECK (jsonb_typeof(metadata) = 'object');
