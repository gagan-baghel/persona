-- Contracts belong to task roots. A handoff is attached to the receiving step.
CREATE TABLE matter_contracts (
    todo_id text PRIMARY KEY REFERENCES todos(id) ON DELETE CASCADE,
    owner_due_at timestamptz,
    self_contained boolean NOT NULL DEFAULT false,
    park_streak int NOT NULL DEFAULT 0 CHECK (park_streak >= 0),
    invariant_state text NOT NULL DEFAULT 'ok'
        CHECK (invariant_state IN ('ok', 'violation', 'escalated', 'closed')),
    slip_log jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(slip_log) = 'array'),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE matter_handoffs (
    todo_id text PRIMARY KEY REFERENCES todos(id) ON DELETE CASCADE,
    from_conversation text NOT NULL DEFAULT '',
    to_conversation text NOT NULL DEFAULT '',
    acked_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS todos_matter_children ON todos(part_of) WHERE part_of <> '';

-- A brief estimate, task_scope or a plan's automatic due date may have
-- replaced the original deadline. Preserve the observation without inferring intent.
INSERT INTO matter_contracts (todo_id, self_contained, owner_due_at, slip_log)
SELECT t.id, NOT EXISTS (SELECT 1 FROM todos c WHERE c.part_of = t.id),
       CASE WHEN b.todo_id IS NULL AND t.plan_id = '' THEN t.due_at END,
       CASE WHEN (b.todo_id IS NOT NULL OR t.plan_id <> '') AND t.due_at IS NOT NULL
            THEN jsonb_build_array(jsonb_build_object(
                'source', CASE WHEN b.todo_id IS NOT NULL THEN 'legacy_brief' ELSE 'legacy_plan' END,
                'observed_due_at', t.due_at))
            ELSE '[]'::jsonb END
FROM todos t
LEFT JOIN task_brief_todos b ON b.todo_id = t.id
WHERE t.done_at IS NULL AND t.part_of = '' AND t.kind <> 'concern'
  AND NOT starts_with(t.id, 'todo_ask_') AND NOT starts_with(t.id, 'todo_od_')
  AND t.item_type IS DISTINCT FROM 'personal'
  AND (t.item_type = 'task' OR t.origin <> '' OR t.plan_id <> '' OR t.kind = 'task'
       OR cardinality(t.after_ids) > 0 OR t.waiting_kind <> '' OR b.todo_id IS NOT NULL
       OR EXISTS (SELECT 1 FROM todo_agents a WHERE a.todo_id = t.id)
       OR EXISTS (SELECT 1 FROM todo_supervision s WHERE s.todo_id = t.id
                  AND (s.supervisor <> '' OR s.done_when <> '[]'::jsonb))
       OR EXISTS (SELECT 1 FROM todo_repository_sets r WHERE r.todo_id = t.id AND r.repositories <> '[]'::jsonb))
ON CONFLICT (todo_id) DO NOTHING;
