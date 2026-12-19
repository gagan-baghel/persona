-- CreateTaskEstimateRound in server/internal/db/task_estimate_rounds.go inserts the cohort from estimateDispatch
-- in server/internal/assistant/task_estimate_calibration.go. taskStageKind in server/internal/assistant/task_stage_kind.go
-- returns 'code' or 'general'. checkRole in server/internal/assistant/tasks_plan.go accepts 'worker' or roleLeader
-- ('leader', server/internal/assistant/task_leader.go) before enabling EstimateCalibration on new task plans.
-- Legacy plans without roles are ineligible. Admission, acceptance and reconciliation leave the cohort intact.
-- NOT VALID enforces inserts and updates without scanning existing rows.
ALTER TABLE task_estimate_rounds
    DROP CONSTRAINT IF EXISTS task_estimate_rounds_kind_check,
    DROP CONSTRAINT IF EXISTS task_estimate_rounds_role_check,
    ADD CONSTRAINT task_estimate_rounds_kind_check
        CHECK (kind IN ('code', 'general')) NOT VALID,
    ADD CONSTRAINT task_estimate_rounds_role_check
        CHECK (role IN ('worker', 'leader')) NOT VALID;
