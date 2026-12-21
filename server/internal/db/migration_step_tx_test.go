package db

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func beforeReviewMigrations(t *testing.T) *DB {
	t.Helper()
	ctx := t.Context()
	d, err := Attach(ctx, freshDatabase(t), HubSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if err := d.migrateFrom(ctx, buildOf(t, func(v int64) bool { return v < 20261204124637 }, nil)); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestControlledStepCutoff(t *testing.T) {
	ctx := t.Context()
	d := beforeReviewMigrations(t)
	// Stop one file before the real step's cutoff. Both the unrelated notification
	// table and the consent table at the boundary must exist before the transform.
	m := ControlledMigration{
		Track: HubMigrationTrack(), ID: "probe-prefix", FromGeneration: 1, CutoffVersion: 20261213181023,
		Transform: func(ctx context.Context, sql MigrationSQL) error {
			_, err := sql.Exec(ctx, `INSERT INTO notify_occurrences (manager, installation, occurrence_key)
				SELECT 'test', 'probe', count(*)::text FROM web_bundle_consents`)
			return err
		},
		Assert: func(ctx context.Context, sql MigrationSQL) error {
			var ready bool
			err := sql.QueryRow(ctx, `SELECT EXISTS (SELECT FROM notify_occurrences WHERE occurrence_key='0')
				AND EXISTS (SELECT FROM schema_migrations WHERE version=20261213181023 AND part='hub')
				AND NOT EXISTS (SELECT FROM schema_migrations WHERE version>20261213181023 OR version<0)`).Scan(&ready)
			if err == nil && !ready {
				return errors.New("expected just the ordinary prefix and the transformed row")
			}
			return err
		},
	}
	want := MigrationReceipt{m.Track, m.ID, 2}
	for range 2 {
		if got, err := ApplyControlledMigration(ctx, d, m, nil); err != nil || got != want {
			t.Fatalf("apply = %+v, %v, want %+v", got, err, want)
		}
	}
	ledger, err := ReadMigrationLedger(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := ledger.Receipt(m.Track, m.ID); !ok || got != want || ledger.latestMigration(m.Track) != m.CutoffVersion {
		t.Fatalf("receipt = %+v, latest ordinary migration = %d", got, ledger.latestMigration(m.Track))
	}
}

func TestControlledStepHistoricalRecords(t *testing.T) {
	ctx := t.Context()
	d, err := Attach(ctx, migratedDatabase(t, AllSets), HubSet)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	// The old pairing migration occupies the slot now used by sent messages.
	// Unified rows before the split match by version, later rows by file name.
	// A Manager alias on this shared database must be left for its own track.
	_, err = d.pool.Exec(ctx, `DELETE FROM schema_migrations WHERE version=71 AND part='hub';
		UPDATE schema_migrations SET version=71, name='0071_pair_tokens.sql', applied_at='2000-01-01 UTC' WHERE version=111;
		UPDATE schema_migrations SET part=NULL, name='0031_unified.sql' WHERE version=31;
		UPDATE schema_migrations SET part=NULL WHERE version=20261213053001;
		UPDATE schema_migrations SET version=515, name='0515_workspace_naming.sql' WHERE version=20261118234802`)
	if err != nil {
		t.Fatal(err)
	}
	m := RetireWebBundleReviews()
	m.RequiredMigrations = []string{"0111_pair_tokens.sql", "0031_device_tokens.sql"}
	if _, err := ApplyControlledMigration(ctx, d, m, nil); err != nil {
		t.Fatal(err)
	}
	var preserved bool
	err = d.QueryRow(ctx, `SELECT
		EXISTS (SELECT FROM schema_migrations WHERE version=71 AND name='0071_sent_messages.sql' AND part='hub')
		AND EXISTS (SELECT FROM schema_migrations WHERE version=111 AND name='0111_pair_tokens.sql' AND applied_at='2000-01-01 UTC')
		AND EXISTS (SELECT FROM schema_migrations WHERE version=515 AND name='0515_workspace_naming.sql' AND part='manager')
		AND (SELECT count(*)=2 AND bool_and(part IS NULL) FROM schema_migrations WHERE version IN (31,20261213053001))`).Scan(&preserved)
	if err != nil || !preserved {
		t.Fatalf("historical records lost or replayed: %v", err)
	}
}

func TestControlledStepCommutesWithLaterSQL(t *testing.T) {
	// The current Hub history ends at the cutoff. Exercise a later ordinary write
	// that uses the page default on generation 1 and the retained columns on 2.
	ordinary := withMigrations(t, map[string]string{
		"hub/" + hubProbe: `INSERT INTO web_bundle_pages
			(owner, manager, extension_id, page_id, activation_id, page_revision, snapshot)
			VALUES ('owner', 'manager', 'extension', 'page', 'activation', 'revision', '{}')`,
	})
	run := func(ordinaryFirst bool) ([]string, []string, string) {
		t.Helper()
		ctx := t.Context()
		d := beforeReviewMigrations(t)
		runOrdinary := func() {
			t.Helper()
			if err := d.migrateFrom(ctx, ordinary); err != nil {
				t.Fatal(err)
			}
		}
		if ordinaryFirst {
			runOrdinary()
		}
		m := RetireWebBundleReviews()
		if got, err := ApplyControlledMigration(ctx, d, m, nil); err != nil || got != (MigrationReceipt{m.Track, m.ID, 2}) {
			t.Fatalf("ordinary first=%t: receipt=%+v, error=%v", ordinaryFirst, got, err)
		}
		if !ordinaryFirst {
			runOrdinary()
		}
		var page string
		if err := d.QueryRow(ctx, `SELECT to_jsonb(p)::text FROM web_bundle_pages p WHERE page_id='page'`).Scan(&page); err != nil {
			t.Fatal(err)
		}
		return records(t, d), tablesOf(t, d), page
	}
	rows, tables, page := run(true)
	otherRows, otherTables, otherPage := run(false)
	if !slices.Equal(rows, otherRows) || !slices.Equal(tables, otherTables) || page != otherPage {
		t.Fatalf("same ledger=%t, same tables=%t, pages=%s and %s",
			slices.Equal(rows, otherRows), slices.Equal(tables, otherTables), page, otherPage)
	}
}

func TestControlledStepRollback(t *testing.T) {
	for _, stage := range []string{"transform", "assert"} {
		t.Run(stage, func(t *testing.T) {
			ctx := t.Context()
			d := beforeReviewMigrations(t)
			conn, closeConn, err := d.dialDedicatedConn(ctx, "snapshot")
			if err != nil {
				t.Fatal(err)
			}
			defer closeConn()
			before := startupDatabaseSnapshot(t, conn)
			m := RetireWebBundleReviews()
			fail := errors.New("injected failure after " + stage)
			callback := &m.Transform
			if stage == "assert" {
				callback = &m.Assert
			}
			run := *callback
			*callback = func(ctx context.Context, sql MigrationSQL) error {
				if err := run(ctx, sql); err != nil {
					return err
				}
				return fail
			}
			if receipt, err := ApplyControlledMigration(ctx, d, m, nil); !errors.Is(err, fail) || receipt != (MigrationReceipt{}) {
				t.Fatalf("expected injected failure and no receipt, got %+v, %v", receipt, err)
			}
			if after := startupDatabaseSnapshot(t, conn); after != before {
				t.Fatalf("failed step changed schema=%t, ledger=%t", after.schema != before.schema, after.ledger != before.ledger)
			}
		})
	}
}

func TestFinalControlledStepOwnsStartupSQL(t *testing.T) {
	ctx := t.Context()
	d := beforeReviewMigrations(t)
	policy := CurrentCompatibility(HubMigrationTrack())
	step := ControlledMigration{
		Track: policy.Track, ID: "final-step", FromGeneration: 1, CutoffVersion: 20261213181023,
		Transform: func(ctx context.Context, sql MigrationSQL) error {
			var early bool
			if err := sql.QueryRow(ctx, "SELECT EXISTS (SELECT FROM schema_migrations WHERE version > 20261213181023)").Scan(&early); err != nil {
				return err
			}
			if early {
				return errors.New("ordinary tail ran before the transform")
			}
			return nil
		},
		Assert: func(ctx context.Context, sql MigrationSQL) error {
			var ready bool
			err := sql.QueryRow(ctx, `SELECT EXISTS (SELECT FROM schema_migrations WHERE version=20261213201708 AND part='hub')
				AND NOT EXISTS (SELECT FROM schema_migrations WHERE version < 0)`).Scan(&ready)
			if err == nil && !ready {
				return errors.New("expected the ordinary tail before the final receipt")
			}
			return err
		},
	}
	invalid := policy
	invalid.Write.Max = 1
	if _, err := ApplyControlledMigration(ctx, d, step, &invalid); !errors.Is(err, ErrUnsupportedGeneration) {
		t.Fatalf("final write window: %v", err)
	}
	ledger, err := ReadMigrationLedger(ctx, d)
	if err != nil || ledger.Generation(step.Track) != 1 || ledger.latestMigration(step.Track) >= step.CutoffVersion {
		t.Fatalf("failed final check left changes: %v, %v", ledger.Generation(step.Track), err)
	}
	if _, err := ApplyControlledMigration(ctx, d, step, &policy); err != nil {
		t.Fatal(err)
	}
}
