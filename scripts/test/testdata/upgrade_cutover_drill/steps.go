package db

import (
	"context"
	"errors"
	"os"
)

// Both Open and the stopped candidate use this catalog. Keep the published
// Hub prefix, then exercise a split between two independently committed hops.
func MigrationSteps(track MigrationTrack) []ControlledMigration {
	step := func(from int64, id, ddl, assertion string) ControlledMigration {
		return ControlledMigration{
			Track: track, ID: id, FromGeneration: from, CutoffVersion: 20990101000000,
			Transform: func(ctx context.Context, sql MigrationSQL) error {
				_, err := sql.Exec(ctx, ddl)
				return err
			},
			Assert: func(ctx context.Context, sql MigrationSQL) error {
				var ok bool
				var database string
				if err := sql.QueryRow(ctx, "SELECT current_database(), "+assertion).Scan(&database, &ok); err != nil {
					return err
				}
				if !ok || (from == 2 && os.Getenv("CUTOVER_DRILL_FAIL_DATABASE") == database) {
					return errors.New("drill step assertion failed")
				}
				return nil
			},
		}
	}
	// Pin the bridge prefix. Future production steps may occupy the same generations.
	var steps []ControlledMigration
	switch track {
	case HubMigrationTrack():
		steps = append(steps, RetireWebBundleReviews())
	case ManagerMigrationTrack():
		steps = append(steps, step(1, "prepare-drill-entries",
			"ALTER TABLE upgrade_drill_entries ADD CONSTRAINT nonempty CHECK (body <> '')",
			"EXISTS (SELECT FROM pg_constraint WHERE conrelid='upgrade_drill_entries'::regclass AND conname='nonempty')"))
	default:
		return nil
	}
	return append(steps,
		step(2, "split-drill-entries", `
			INSERT INTO upgrade_drill_headers SELECT id FROM upgrade_drill_entries;
			INSERT INTO upgrade_drill_bodies SELECT id, body FROM upgrade_drill_entries;
			DROP TABLE upgrade_drill_entries`, "to_regclass('upgrade_drill_entries') IS NULL"),
		step(3, "index-drill-bodies", "CREATE INDEX drill_body ON upgrade_drill_bodies (body)",
			"to_regclass('drill_body') IS NOT NULL"))
}
