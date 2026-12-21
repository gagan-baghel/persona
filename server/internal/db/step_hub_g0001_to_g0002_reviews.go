package db

import (
	"context"
	_ "embed"
	"errors"
)

//go:embed migrations/hub/controlled/20261213201709_retire_web_bundle_reviews.sql
var retireWebBundleReviewsSQL string

func RetireWebBundleReviews() ControlledMigration {
	return ControlledMigration{
		Track:          HubMigrationTrack(),
		ID:             "retire-web-bundle-reviews",
		FromGeneration: 1,
		CutoffVersion:  20261213201708,
		Transform:      retireWebBundleReviews,
		Assert:         checkWebBundleReviewRetirement,
	}
}

func retireWebBundleReviews(ctx context.Context, sql MigrationSQL) error {
	_, err := sql.Exec(ctx, retireWebBundleReviewsSQL)
	return err
}

func checkWebBundleReviewRetirement(ctx context.Context, sql MigrationSQL) error {
	var retired bool
	err := sql.QueryRow(ctx, `SELECT to_regclass('web_bundle_reviews') IS NULL
		AND to_regprocedure('reject_web_bundle_review_edit()') IS NULL
		AND NOT EXISTS (SELECT FROM pg_attribute WHERE NOT attisdropped AND
			((attrelid='web_bundle_grants'::regclass AND attname='receipt_id') OR
			 (attrelid='web_bundle_pages'::regclass AND attname IN ('contents','review_job'))))`).Scan(&retired)
	if err != nil {
		return err
	}
	if !retired {
		return errors.New("Web bundle review storage still exists")
	}
	return nil
}
