-- assistant_turn_queue.input/result always hold JSON objects marshaled from the
-- typed interactiveTurnInput / interactiveTurnResult structs
-- (server/internal/assistant/interactive_turn.go); pin the shape so the
-- migration enum/JSON guard (#15397) holds. Both columns are NULL for pending
-- or cleared turns, so the CHECKs allow NULL. The original table migration
-- 20261204013404 already reached the base branch and is frozen by
-- scripts/ci/migration_freeze.py; the shape constraints are added here instead.
ALTER TABLE assistant_turn_queue
    ADD CONSTRAINT assistant_turn_queue_input_object
        CHECK (input IS NULL OR jsonb_typeof(input) = 'object'),
    ADD CONSTRAINT assistant_turn_queue_result_object
        CHECK (result IS NULL OR jsonb_typeof(result) = 'object');
