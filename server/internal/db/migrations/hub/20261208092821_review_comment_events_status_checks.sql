-- Value checks for the two status columns of review_comment_events (20261205160000_review_center_foundation.sql),
-- the ones scripts/ci/migration_enum_check.py asks of every enum-like text column
-- (docs/plans/plan-typed-core.md, step P9). Each CHECK allows exactly what the code writes.
-- NOT VALID enforces inserts and updates without scanning existing rows.
--
-- from_status and to_status (server/internal/db/review_snapshots.go): '' for a 'reply' event (DB.CreateReviewComment
-- leaves both at the column default), and otherwise a comment's resolution status before and after the change
-- (DB.UpdateReviewCommentResolution), one of assistantwire.ReviewResolutionOpen 'open',
-- ReviewResolutionInProgress 'in_progress', ReviewResolutionResolved 'resolved' and ReviewResolutionWontFix 'wontfix',
-- the values review_comments.resolution_status allows.
ALTER TABLE review_comment_events
    DROP CONSTRAINT IF EXISTS review_comment_events_from_status_check,
    ADD CONSTRAINT review_comment_events_from_status_check
        CHECK (from_status IN ('', 'open', 'in_progress', 'resolved', 'wontfix')) NOT VALID;

ALTER TABLE review_comment_events
    DROP CONSTRAINT IF EXISTS review_comment_events_to_status_check,
    ADD CONSTRAINT review_comment_events_to_status_check
        CHECK (to_status IN ('', 'open', 'in_progress', 'resolved', 'wontfix')) NOT VALID;
