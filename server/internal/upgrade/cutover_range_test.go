package upgrade_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/operations/backup"
	"github.com/nwverse/persona/server/internal/update"
	"github.com/nwverse/persona/server/internal/upgrade"
)

func TestCutoverRange(t *testing.T) {
	base := os.Getenv(dbtest.Env)
	if base == "" || (runtime.GOOS != "linux" && runtime.GOOS != "darwin") {
		t.Skip("controlled recovery requires a disposable PostgreSQL cluster on Linux or macOS")
	}
	if err := backup.CheckControlledClients(); err != nil {
		t.Skip(err)
	}
	for _, tc := range []struct {
		name                                    string
		to                                      int64
		omitTo, wrongTo, tailError, staleLedger bool
		failAt                                  int64
	}{
		{name: "legacy single hop", to: 2, omitTo: true},
		{name: "old writer drops destination", to: 3, omitTo: true},
		{name: "wrong destination within write window", to: 3, wrongTo: true},
		{name: "receipt changed during backup", to: 3, staleLedger: true},
		{name: "first step", to: 3, failAt: 2},
		{name: "middle step", to: 4, failAt: 3},
		{name: "ordinary tail", to: 3, tailError: true, failAt: 3},
		{name: "one recovery set", to: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			url, drop, err := dbtest.Own(ctx, base)
			if err != nil {
				t.Fatal(err)
			}
			defer drop()
			if url == base {
				t.Skip("requires an isolated database")
			}
			track := db.ManagerMigrationTrack()
			d, err := db.Open(ctx, url, db.ManagerSet)
			if err != nil {
				t.Fatal(err)
			}
			// Withhold one real ordinary migration. Leaving its tables in place
			// injects a DDL failure only when the final transaction runs the tail.
			err = d.Transaction(ctx, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, `ALTER TABLE schema_migrations ADD COLUMN test_xid bigint DEFAULT txid_current();
					CREATE TABLE cutover_rows (generation int PRIMARY KEY, test_xid bigint DEFAULT txid_current());
					INSERT INTO cutover_rows VALUES (1);
					DELETE FROM schema_migrations WHERE part='manager' AND version=20261214014854`)
				if err == nil && !tc.tailError {
					_, err = tx.Exec(ctx, "DROP TABLE extension_secrets, extension_retained_secrets")
				}
				return err
			})
			if err != nil {
				d.Close()
				t.Fatal(err)
			}
			ledger, err := db.ReadMigrationLedger(ctx, d)
			var plan upgrade.CutoverPlan
			if err == nil {
				err = plan.Select(ctx, d, ledger, track, tc.to-1)
			}
			d.Close()
			if err != nil || plan.StartupGeneration(track, 1) != tc.to {
				t.Fatalf("select 1 to %d: %v", tc.to, err)
			}
			target, err := backup.ControlledTarget(track.String(), url)
			if err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			program := cutoverPreimage(t, home, "persona-manager")
			state := upgrade.InstallStateAt(home)
			candidate := upgrade.NewCandidateID()
			destination := state.BackupPath(candidate, time.Now())
			intent, err := upgrade.NewSwitchIntent(candidate, destination, plan.Parts(), []string{program.Prev})
			if err != nil {
				t.Fatal(err)
			}
			id, err := state.Begin(intent.WithCutover(plan, 2))
			if err != nil {
				t.Fatal(err)
			}
			rewriteCutoverDestination(t, state.DiagnosticPath(), tc.to, tc.omitTo, tc.wrongTo)
			if err := state.MarkQuiesced(id); err != nil {
				t.Fatal(err)
			}
			var calls []int64
			deadline, _ := ctx.Deadline()
			registry := rangeRegistry(t, deadline, tc.to, tc.failAt, tc.tailError, &calls)
			compatibility := func(track db.MigrationTrack) db.CompatibilityPolicy {
				window := db.GenerationRange{Min: 1, Max: 5}
				return db.CompatibilityPolicy{Track: track, Read: window, Write: window}
			}
			archive := backup.NewControlledBackup(home, "old", "new", nil, i18n.En)
			var progress []int
			var logs strings.Builder
			onProgress := func(p int) {
				progress = append(progress, p)
				if tc.staleLedger && p == 100 {
					conn, err := pgx.Connect(ctx, url)
					if err != nil {
						t.Fatal(err)
					}
					defer conn.Close(ctx)
					if _, err := conn.Exec(ctx, `INSERT INTO schema_migrations (version, name, part)
						VALUES (-2, 'upgrade:wrong-step', 'upgrade:manager')`); err != nil {
						t.Fatal(err)
					}
				}
			}
			fences := 0
			execute := func() error {
				return state.ExecuteCutover(ctx, id, registry, cutoverRelease(0, tc.to-1), compatibility, []backup.Target{target},
					archive, []update.Swapped{program}, onProgress, func() {
						fences++
						status, err := state.Inspect()
						if err != nil || status.Phase() != upgrade.MayCommit() || !slices.Equal(progress, []int{90, 100}) {
							t.Fatalf("fence before complete backup: %v %v %v", progress, status.Phase(), err)
						}
					}, func(format string, args ...any) { fmt.Fprintf(&logs, format, args...) })
			}
			runErr := execute()
			status, err := state.Inspect()
			if err != nil {
				t.Fatal(err)
			}
			if tc.staleLedger || tc.wrongTo || tc.omitTo && tc.to > 2 {
				wantErr := upgrade.ErrInstallTransition
				var wantProgress []int
				if tc.staleLedger {
					wantErr, wantProgress = db.ErrMigrationPrerequisite, []int{90, 100}
				}
				if !errors.Is(runErr, wantErr) || status.Phase() != upgrade.Quiesced() || fences != 0 || len(calls) != 0 || !slices.Equal(progress, wantProgress) {
					t.Fatalf("stale plan accepted: %v %v %v", runErr, status.Phase(), calls)
				}
				if err := state.RollbackPrograms(id.String(), func() error { return nil }); err != nil {
					t.Fatal(err)
				}
				return
			}
			want := tc.to
			if tc.failAt != 0 {
				want = tc.failAt - 1
				if runErr == nil || status.Phase() != upgrade.CommitUnknown() || !status.BlocksRollback() {
					t.Fatalf("failure at %d: %v %v", tc.failAt, runErr, status.Phase())
				}
				if tc.tailError && !strings.Contains(runErr.Error(), "20261214014854_extension_secrets.sql") {
					t.Fatalf("missed ordinary SQL failure: %v", runErr)
				}
				assertCutoverFailure(t, state, fmt.Sprintf("manager/step-%d", tc.failAt), destination, program.Prev)
				if err := execute(); !errors.Is(err, upgrade.ErrInstallTransition) {
					t.Fatalf("resumed after commit uncertainty: %v", err)
				}
			} else if runErr != nil || status.Phase() != upgrade.Committed() {
				t.Fatalf("cutover failed: %v %v", runErr, status.Phase())
			}
			last := max(want, tc.failAt)
			if fences != 1 || int64(len(calls)) != last-1 || !slices.Equal(progress, []int{90, 100}) {
				t.Fatalf("fences=%d calls=%v progress=%v", fences, calls, progress)
			}
			for i, generation := range calls {
				if generation != int64(i+2) || !strings.Contains(logs.String(), fmt.Sprintf("manager/step-%d ", generation)) {
					t.Fatalf("wrong step order or logs: %v %s", calls, logs.String())
				}
			}
			checkCutoverRows(t, ctx, url, want, tc.failAt == 0)
			if tc.to == 3 && (tc.failAt == 0 || tc.tailError) {
				restoreCutoverRange(t, ctx, base, destination, program)
				checkCutoverRows(t, ctx, url, 1, false)
			}
		})
	}
}

func rangeRegistry(t *testing.T, deadline time.Time, to, failAt int64, tailError bool, calls *[]int64) upgrade.Registry {
	t.Helper()
	track := db.ManagerMigrationTrack()
	var registry upgrade.Registry

	// A dormant future unit and a wide write window cannot choose the destination.
	for generation := int64(2); generation <= 5; generation++ {
		step := db.ControlledMigration{
			Track: track, ID: fmt.Sprintf("step-%d", generation), FromGeneration: generation - 1, CutoffVersion: 20261213160457,
			Transform: func(ctx context.Context, sql db.MigrationSQL) error {
				if got, ok := ctx.Deadline(); !ok || !got.Equal(deadline) {
					return errors.New("step lost the shared deadline")
				}
				*calls = append(*calls, generation)
				_, err := sql.Exec(ctx, "INSERT INTO cutover_rows VALUES ($1)", generation)
				return err
			},
			Assert: func(ctx context.Context, sql db.MigrationSQL) error {
				if failAt == generation && !tailError {
					return errors.New("injected assertion failure")
				}
				var tail bool
				if err := sql.QueryRow(ctx, "SELECT to_regclass('extension_secrets') IS NOT NULL").Scan(&tail); err != nil {
					return err
				}
				if !tailError && tail != (generation == to) {
					return errors.New("ordinary SQL ran at the wrong step")
				}
				return nil
			},
		}
		if err := registry.RegisterMigration(upgrade.NewMigrationUnit(step, true)); err != nil {
			t.Fatal(err)
		}
	}
	return registry
}

// Re-encode the handoff like a launcher whose record type predates to_generation.
func rewriteCutoverDestination(t *testing.T, path string, to int64, omit, wrong bool) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]any
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	change := record["cutover"].([]any)[0].(map[string]any)
	if len(change) != 4 || change["to_generation"] != float64(to) {
		t.Fatalf("unexpected handoff: %v", change)
	}
	if omit {
		delete(change, "to_generation")
	} else if wrong {
		change["to_generation"] = 2
	} else {
		return
	}
	raw, err = json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func checkCutoverRows(t *testing.T, ctx context.Context, url string, want int64, tail bool) {
	t.Helper()
	d, err := db.Attach(ctx, url, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ledger, err := db.ReadMigrationLedger(ctx, d)
	if err != nil || ledger.Generation(db.ManagerMigrationTrack()) != want {
		t.Fatalf("expected generation %d: %v %v", want, ledger, err)
	}
	var ok bool
	// txid_current records the outer transaction even in migrateSet's savepoints.
	// xmin alone would distinguish a subtransaction from its parent.
	err = d.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM cutover_rows) = $1 AND
		(SELECT count(DISTINCT r.test_xid) FROM cutover_rows r JOIN schema_migrations m
		 ON m.part='upgrade:manager' AND m.version=-r.generation AND m.test_xid=r.test_xid
		 AND m.name='upgrade:step-'||r.generation) = $1-1 AND
		(SELECT count(*) FROM schema_migrations WHERE part='manager' AND version=20261214014854) = $2::boolean::int AND
		EXISTS (SELECT FROM schema_migrations m JOIN cutover_rows r ON r.generation=$1 AND m.test_xid=r.test_xid
		 WHERE m.part='manager' AND m.version=20261214014854) = $2`, want, tail).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("expected %d rows with independent transactions and tail=%t: %v", want, tail, err)
	}
}

func restoreCutoverRange(t *testing.T, ctx context.Context, base, destination string, program update.Swapped) {
	t.Helper()
	var manifest struct {
		Databases []struct {
			Part    string
			From    int64  `json:"from_generation"`
			To      int64  `json:"to_generation"`
			Park    string `json:"park_command"`
			Restore string `json:"restore_command"`
			Parked  string `json:"parked_database"`
		}
		Previous []string `json:"previous_programs"`
	}
	raw, err := os.ReadFile(filepath.Join(destination, "manifest.json"))
	if err != nil || json.Unmarshal(raw, &manifest) != nil || len(manifest.Databases) != 1 || len(manifest.Previous) != 1 {
		t.Fatalf("invalid recovery manifest: %v", err)
	}
	entry := manifest.Databases[0]
	if entry.From != 1 || entry.To != 3 || entry.Part != "manager" {
		t.Fatal("backup does not describe the complete range")
	}
	for _, command := range []string{entry.Park, entry.Restore} {
		if output, err := exec.CommandContext(ctx, "sh", "-c", command).CombinedOutput(); err != nil {
			t.Fatalf("manifest command: %v %s", err, output)
		}
	}
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	if _, err := admin.Exec(ctx, "DROP DATABASE "+pgx.Identifier{entry.Parked}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(program.Prev); err != nil {
		t.Fatal(err)
	}
	if err := update.Restore(program.Target, manifest.Previous[0]); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(program.Target); err != nil || string(data) != filepath.Base(program.Target) {
		t.Fatalf("restored program: %q %v", data, err)
	}
}
