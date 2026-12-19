-- Rule suggestion evidence reads recent plans by creation time and state; lead with created_at so the time window
-- does not scan every plan.
CREATE INDEX IF NOT EXISTS task_plans_created_state
    ON task_plans (created_at, state);
