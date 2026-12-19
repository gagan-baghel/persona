package db

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// The published step ends at the last ordinary file. These two test steps instead
// leave one real migration between hops and another after the last receipt.
func bootstrapProbes() []ControlledMigration {
	probe := func(from, cutoff int64, id, ddl string) ControlledMigration {
		return ControlledMigration{
			Track: HubMigrationTrack(), ID: id, FromGeneration: from, CutoffVersion: cutoff,
			Transform: func(ctx context.Context, sql MigrationSQL) error {
				_, err := sql.Exec(ctx, ddl)
				return err
			},
			Assert: func(ctx context.Context, sql MigrationSQL) error {
				var ready bool
				err := sql.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL
					AND (SELECT max(version) FROM schema_migrations WHERE part='hub') = $2
					AND (SELECT count(*) FROM schema_migrations WHERE part='upgrade:hub') = $3`,
					id, cutoff, from-1).Scan(&ready)
				if err == nil && !ready {
					return errors.New("expected the new index, exactly its SQL prefix and only earlier receipts")
				}
				return err
			},
		}
	}
	return []ControlledMigration{
		probe(1, 20261213053001, "probe_notify", "CREATE INDEX probe_notify ON notify_occurrences (accepted_at)"),
		probe(2, 20261213181023, "probe_consent", "CREATE INDEX probe_consent ON web_bundle_consents (revoked_at)"),
	}
}

func bootstrapOptions(target int64, steps []ControlledMigration) []OpenOption {
	window := GenerationRange{target, target}
	policy := CompatibilityPolicy{Track: HubMigrationTrack(), Read: window, Write: window}
	opts := []OpenOption{WithMigrationCompatibility(policy)}
	if steps != nil {
		opts = append(opts, func(c *openConfig) {
			c.stepCatalog = func(MigrationTrack) []ControlledMigration { return steps }
		})
	}
	return opts
}

func TestBootstrapMatchesControlledUpgrade(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target int64
		probes []ControlledMigration
	}{
		{"retire reviews", 2, nil},
		{"two hops and ordinary tail", 3, bootstrapProbes()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			track := HubMigrationTrack()
			steps := tc.probes
			if steps == nil {
				steps = []ControlledMigration{RetireWebBundleReviews()}
			}
			opts := bootstrapOptions(tc.target, tc.probes)
			open := func(url string) *DB {
				t.Helper()
				d, err := Open(ctx, url, HubSet, opts...)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(d.Close)
				return d
			}

			// Start with only the numbered migrations. Each real upgrade transaction
			// fills in its prerequisites, then Open completes any remaining SQL.
			oldURL := freshDatabase(t)
			old, err := Attach(ctx, oldURL, HubSet)
			if err != nil {
				t.Fatal(err)
			}
			defer old.Close()
			if err := old.migrateFrom(ctx, numberedMigrations(t)); err != nil {
				t.Fatal(err)
			}
			var want []MigrationReceipt
			for _, step := range steps {
				receipt, err := ApplyControlledMigration(ctx, old, step, nil)
				if err != nil {
					t.Fatal(err)
				}
				want = append(want, receipt)
			}
			upgraded := open(oldURL)
			url := freshDatabase(t)
			fresh := open(url)
			ledger, err := ReadMigrationLedger(ctx, fresh)
			if err != nil {
				t.Fatal(err)
			}
			if got := ledger.Receipts(track); !slices.Equal(got, want) || ledger.Generation(track) != tc.target {
				t.Fatalf("fresh receipts = %+v, upgraded = %+v", got, want)
			}
			if !ledger.HasMigration(track, "20261213201708_web_bundle_page_default.sql") ||
				!slices.Equal(records(t, upgraded), records(t, fresh)) {
				t.Fatal("missing final ordinary migration or different migration history")
			}
			initial := startupDatabaseSnapshot(t, fresh)
			expected := startupDatabaseSnapshot(t, upgraded)
			if initial.schema != expected.schema {
				i := 0
				for i < min(len(initial.schema), len(expected.schema)) && initial.schema[i] == expected.schema[i] {
					i++
				}
				start := max(0, i-80)
				t.Fatalf("schema differs at byte %d: fresh %.240s, upgraded %.240s", i, initial.schema[start:], expected.schema[start:])
			}
			if tc.probes == nil {
				for _, d := range []*DB{fresh, upgraded} {
					if err := ReadSnapshot(ctx, d, func(tx pgx.Tx) error {
						return checkWebBundleReviewRetirement(ctx, MigrationSQL{tx: tx})
					}); err != nil {
						t.Fatal(err)
					}
				}
			}
			fresh.Close()
			reopened := open(url)
			if after := startupDatabaseSnapshot(t, reopened); after != initial {
				t.Fatalf("reopening changed schema=%t, ledger including applied_at=%t",
					after.schema != initial.schema, after.ledger != initial.ledger)
			}
		})
	}
}

func TestBootstrapFailureLeavesFreshDatabase(t *testing.T) {
	for _, tc := range []struct{ stage, want string }{
		{"short catalog", "missing step from generation 2"},
		{"gap", "starts at generation 3, want 2"},
		{"prefix", "20261213181023_web_bundle_consent.sql"},
		{"transform", "transform: injected"},
		{"assert", "assert: injected"},
		{"tail", "20261213201708_web_bundle_page_default.sql"},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			ctx := t.Context()
			url := freshDatabase(t)
			observer, err := Attach(ctx, url, HubSet)
			if err != nil {
				t.Fatal(err)
			}
			defer observer.Close()
			before := startupDatabaseSnapshot(t, observer)
			steps := bootstrapProbes()
			// Break the next ordinary file only after the current step has succeeded.
			afterAssert := func(step *ControlledMigration, ddl string) {
				check := step.Assert
				step.Assert = func(ctx context.Context, sql MigrationSQL) error {
					if err := check(ctx, sql); err != nil {
						return err
					}
					_, err := sql.Exec(ctx, ddl)
					return err
				}
			}
			fail := func(context.Context, MigrationSQL) error { return errors.New("injected") }
			switch tc.stage {
			case "short catalog":
				steps = steps[:1]
			case "gap":
				steps[1].FromGeneration++
			case "prefix":
				afterAssert(&steps[0], "CREATE TABLE web_bundle_consents (id int)")
			case "transform":
				steps[1].Transform = fail
			case "assert":
				steps[1].Assert = fail
			case "tail":
				afterAssert(&steps[1], "ALTER TABLE web_bundle_pages DROP COLUMN contents")
			}
			d, err := Open(ctx, url, HubSet, bootstrapOptions(3, steps)...)
			if err == nil {
				d.Close()
				t.Fatal("bootstrap unexpectedly succeeded")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
			ledger, err := ReadMigrationLedger(ctx, observer)
			if err != nil || !ledger.Fresh() || startupDatabaseSnapshot(t, observer) != before {
				t.Fatalf("failed bootstrap changed an empty database, fresh=%t, error=%v", ledger.Fresh(), err)
			}
			retry, err := Open(ctx, url, HubSet, bootstrapOptions(3, bootstrapProbes())...)
			if err != nil {
				t.Fatal(err)
			}
			defer retry.Close()
			ledger, err = ReadMigrationLedger(ctx, retry)
			if err != nil || ledger.Generation(HubMigrationTrack()) != 3 {
				t.Fatalf("retry failed to reach generation 3: %v", err)
			}
		})
	}
}

func TestOpenPreservesLegacyBootstrap(t *testing.T) {
	ctx := t.Context()
	url := migratedDatabase(t, HubSet)
	legacy, err := Attach(ctx, url, HubSet)
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	// Older installers ran all ordinary SQL and recorded only a synthetic floor.
	if _, err := legacy.pool.Exec(ctx, `INSERT INTO schema_migrations (part, version, name)
		VALUES ('upgrade:hub', -2, 'upgrade:fresh-install')`); err != nil {
		t.Fatal(err)
	}
	before := startupDatabaseSnapshot(t, legacy)
	d, err := Open(ctx, url, HubSet, bootstrapOptions(2, nil)...)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if startupDatabaseSnapshot(t, d) != before {
		t.Fatal("Open changed a legacy installation or replaced its synthetic receipt")
	}
}
