-- Waiting for a person is not running a turn. Current managers serialize every
-- create/state transition with lockA2ATarget; this non-unique index keeps those
-- checks efficient without rejecting N-1 writes during a rolling upgrade.
DROP INDEX a2a_tasks_active_target;
CREATE INDEX a2a_tasks_active_target ON a2a_tasks (target_machine, target_session)
    WHERE state IN ('submitted', 'working');
