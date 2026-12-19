ALTER TABLE web_bundle_grants DROP COLUMN IF EXISTS receipt_id;

DROP TRIGGER IF EXISTS web_bundle_reviews_immutable ON web_bundle_reviews;
DROP FUNCTION IF EXISTS reject_web_bundle_review_edit();
DROP TABLE IF EXISTS web_bundle_reviews;

ALTER TABLE web_bundle_pages DROP COLUMN IF EXISTS contents, DROP COLUMN IF EXISTS review_job;
