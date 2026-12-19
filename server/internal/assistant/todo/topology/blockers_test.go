package topology_test

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant/todo/statestore"
	"github.com/nwverse/persona/server/internal/assistant/todo/topology"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

func openTopology(t *testing.T, ids ...string) *db.DB {
	t.Helper()
	url := os.Getenv(dbtest.Env)
	if url == "" {
		t.Skip(dbtest.Env + " not set")
	}
	d, err := db.Open(t.Context(), url, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	d.UseTodoState(statestore.Machine{})
	for _, id := range ids {
		at := time.Now().UTC()
		if err := d.CreateTodo(t.Context(), db.TodoRow{ID: id, Title: id, CreatedAt: at, UpdatedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func bindEdge(t *testing.T, d *db.DB, id, owner, kind, target string, at time.Time) db.TodoBlockerRow {
	t.Helper()
	ctx := t.Context()
	var stored *db.TodoBlockerRow
	if err := topology.Transact(ctx, d, at, func(w topology.Write) error {
		ids := []string{owner}
		if kind == topology.TodoDone {
			ids = append(ids, target)
		}
		if _, err := w.Lock(ctx, ids); err != nil {
			return err
		}
		var err error
		stored, err = w.Bind(ctx, db.TodoBlockerRow{ID: id, TodoID: owner, Kind: kind, TargetRef: target, ConditionJSON: "{}"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return *stored
}

// legacyPRUpsert is the pre-topology external_pr writer, including its primary-key-only arbiter.
func legacyPRUpsert(ctx context.Context, d *db.DB, id, owner, target string, at time.Time) (string, error) {
	return legacyPRUpsertState(ctx, d, id, owner, target, "active", at)
}

func legacyPRUpsertState(ctx context.Context, d *db.DB, id, owner, target, state string, at time.Time) (string, error) {
	var storedID string
	err := d.QueryRow(ctx, `/* pre-topology external_pr upsert */ INSERT INTO todo_blockers (
		id, todo_id, kind, target_ref, condition_json, state, attempts, created_at, updated_at, resolved_at
	) VALUES ($1, $2, 'external_pr', $3, '{}', $4, 0, $5, $5, NULL)
	ON CONFLICT (id) DO UPDATE SET
		todo_id = EXCLUDED.todo_id,
		kind = EXCLUDED.kind,
		target_ref = EXCLUDED.target_ref,
		condition_json = EXCLUDED.condition_json,
		state = EXCLUDED.state,
		attempts = EXCLUDED.attempts,
		updated_at = EXCLUDED.updated_at,
		resolved_at = EXCLUDED.resolved_at,
		wake_pending = false
	RETURNING id`, id, owner, target, state, at).Scan(&storedID)
	return storedID, err
}

// legacyPRFinish is the pre-topology FinishTodoBlockerWithWake statement.
func legacyPRFinish(ctx context.Context, d *db.DB, id string, at time.Time) error {
	var storedID string
	return d.QueryRow(ctx, `UPDATE todo_blockers
		SET state = 'resolved', updated_at = $2, resolved_at = $2, wake_pending = true
		WHERE id = $1 AND state = 'active' AND ($3::timestamptz IS NULL OR updated_at = $3)
		RETURNING id`, id, at, nil).Scan(&storedID)
}

func requireSingleLiveEdge(t *testing.T, d *db.DB, owner, id string) {
	t.Helper()
	var count int
	if err := d.QueryRow(t.Context(), `SELECT count(*) FROM todo_blockers
		WHERE todo_id = $1 AND state <> 'cancelled'`, owner).Scan(&count); err != nil || count != 1 {
		t.Fatalf("live logical edges = %d, %v", count, err)
	}
	var storedID string
	if err := d.QueryRow(t.Context(), `SELECT id FROM todo_blockers WHERE todo_id = $1 AND state <> 'cancelled'`, owner).
		Scan(&storedID); err != nil || storedID != id {
		t.Fatalf("live logical edge ID = %q, want %q (%v)", storedID, id, err)
	}
	// This is the pre-topology ListTodoReadinessBlockers predicate.
	if err := d.QueryRow(t.Context(), `SELECT count(*) FROM todo_blockers
		WHERE todo_id = $1 AND kind <> 'merge_train' AND (state = 'active' OR kind = 'external_pr')`, owner).
		Scan(&count); err != nil || count != 1 {
		t.Fatalf("old reader sees %d edges, %v", count, err)
	}
}

func requirePendingWake(t *testing.T, d *db.DB, id string) {
	t.Helper()
	wakes, err := d.PendingTodoBlockerWakes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, wake := range wakes {
		if wake.ID == id && wake.WakePending && wake.State == db.TodoBlockerStateSatisfied {
			return
		}
	}
	t.Fatalf("pending wake for %s is missing: %+v", id, wakes)
}

func TestBlockerPostgresMixedWriterLogicalPRIdentity(t *testing.T) {
	t.Run("legacy then current preserves resolution and wake", func(t *testing.T) {
		ctx := t.Context()
		owner := "mixed legacy then current"
		d := openTopology(t, owner)
		at := time.Now().UTC().Truncate(time.Microsecond)
		legacyID, err := legacyPRUpsert(ctx, d, "legacy-old-first", owner,
			"https://github.com/Example/App/pull/120/", at)
		if err != nil {
			t.Fatalf("legacy insert: %v", err)
		}
		if err := legacyPRFinish(ctx, d, legacyID, at.Add(time.Minute)); err != nil {
			t.Fatalf("legacy wake completion: %v", err)
		}

		// Current ON CONFLICT must infer the canonical logical-target index, adopt
		// the external_pr row and leave its completed state and wake untouched.
		current := bindEdge(t, d, "current-after-legacy", owner, topology.PRMerged,
			"HTTPS://GITHUB.COM/example/app/pull/120", at.Add(2*time.Minute))
		if current.ID != legacyID || current.State != db.TodoBlockerStateSatisfied ||
			!current.WakePending || current.ObservedAt == nil {
			t.Fatalf("current upsert against legacy row = %+v", current)
		}
		requireSingleLiveEdge(t, d, owner, legacyID)
		requirePendingWake(t, d, legacyID)
		var kind, state string
		var wake bool
		if err := d.QueryRow(ctx, `SELECT kind, state, wake_pending FROM todo_blockers WHERE id = $1`, legacyID).
			Scan(&kind, &state, &wake); err != nil {
			t.Fatal(err)
		}
		if kind != "external_pr" || state != "resolved" || !wake {
			t.Fatalf("current upsert changed the old reader's receipt: kind=%q state=%q wake=%t", kind, state, wake)
		}
		if err := d.AckTodoBlockerWake(ctx, current); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("current then legacy preserves one settleable edge", func(t *testing.T) {
		ctx := t.Context()
		owner := "mixed current then legacy"
		d := openTopology(t, owner)
		at := time.Now().UTC().Truncate(time.Microsecond)
		current := bindEdge(t, d, "current-before-legacy", owner, topology.PRMerged,
			"https://github.com/example/app/pull/121", at)
		legacyID, err := legacyPRUpsert(ctx, d, "legacy-after-current", owner,
			"HTTPS://GITHUB.COM/Example/App/pull/121/", at.Add(time.Minute))
		if err != nil {
			t.Fatalf("legacy upsert against current row: %v", err)
		}
		if legacyID != current.ID {
			t.Fatalf("legacy upsert ID = %q, want current row %q", legacyID, current.ID)
		}
		requireSingleLiveEdge(t, d, owner, current.ID)

		rows, err := d.ListTodoBlockersByTodo(ctx, owner)
		if err != nil || len(rows) != 1 || rows[0].Kind != topology.PRMerged || rows[0].State != db.TodoBlockerStateActive {
			t.Fatalf("current reader after legacy upsert = %+v, %v", rows, err)
		}
		var saved *db.TodoBlockerRow
		if err := topology.Transact(ctx, d, at.Add(2*time.Minute), func(w topology.Write) error {
			var err error
			saved, err = w.Observe(ctx, rows[0], at.Add(2*time.Minute), nil)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if saved == nil || saved.State != db.TodoBlockerStateSatisfied || !saved.WakePending {
			t.Fatalf("mixed-writer edge did not settle: %+v", saved)
		}
		requireSingleLiveEdge(t, d, owner, current.ID)
		requirePendingWake(t, d, current.ID)
		if err := d.AckTodoBlockerWake(ctx, *saved); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("concurrent mixed writers serialize the logical target", func(t *testing.T) {
		ctx := t.Context()
		owner := "mixed concurrent"
		d := openTopology(t, owner)
		at := time.Now().UTC().Truncate(time.Microsecond)
		var legacyID, currentID string
		var legacyErr, currentErr error
		var workers sync.WaitGroup
		start := make(chan struct{})
		workers.Go(func() {
			<-start
			legacyID, legacyErr = legacyPRUpsert(ctx, d, "legacy-concurrent", owner,
				"https://github.com/Example/App/pull/122/", at)
		})
		workers.Go(func() {
			<-start
			currentErr = topology.Transact(ctx, d, at, func(w topology.Write) error {
				if _, err := w.Lock(ctx, []string{owner}); err != nil {
					return err
				}
				edge, err := w.Bind(ctx, db.TodoBlockerRow{ID: "current-concurrent", TodoID: owner,
					Kind: topology.PRMerged, TargetRef: "HTTPS://GITHUB.COM/example/app/pull/122", ConditionJSON: "{}"})
				if edge != nil {
					currentID = edge.ID
				}
				return err
			})
		})
		close(start)
		workers.Wait()
		if legacyErr != nil || currentErr != nil {
			t.Fatalf("mixed writes: legacy=%v current=%v", legacyErr, currentErr)
		}
		if legacyID != currentID {
			t.Fatalf("mixed writers returned different IDs: legacy=%q current=%q", legacyID, currentID)
		}
		requireSingleLiveEdge(t, d, owner, legacyID)
	})
}

func TestBlockerPostgresLegacyInsertLocksOwnerBeforeAdvisory(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	owner := "mixed owner lock order"
	d := openTopology(t, owner)
	at := time.Now().UTC().Truncate(time.Microsecond)
	ownerLocked := make(chan struct{})
	releaseCurrent := make(chan struct{})
	currentResult := make(chan error, 1)
	const currentID = "owner-order-current"
	go func() {
		currentResult <- topology.Transact(ctx, d, at, func(w topology.Write) error {
			if _, err := w.Lock(ctx, []string{owner}); err != nil {
				return err
			}
			close(ownerLocked)
			select {
			case <-releaseCurrent:
			case <-ctx.Done():
				return ctx.Err()
			}
			_, err := w.Bind(ctx, db.TodoBlockerRow{ID: currentID, TodoID: owner, Kind: topology.PRMerged,
				TargetRef: "https://github.com/example/app/pull/123", ConditionJSON: "{}"})
			return err
		})
	}()
	select {
	case <-ownerLocked:
	case <-ctx.Done():
		t.Fatal("current writer did not lock the owner")
	}

	type legacyOutcome struct {
		id  string
		err error
	}
	legacyResult := make(chan legacyOutcome, 1)
	go func() {
		id, err := legacyPRUpsert(ctx, d, "owner-order-legacy", owner,
			"HTTPS://GITHUB.COM/Example/App/pull/123/", at.Add(time.Minute))
		legacyResult <- legacyOutcome{id: id, err: err}
	}()

	// Do not release the current writer until the legacy INSERT is genuinely
	// blocked. The old order reaches this barrier holding the advisory lock and
	// deadlocks against the current writer as soon as releaseCurrent closes.
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		var blocked bool
		if err := d.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database()
			  AND query LIKE '%pre-topology external_pr upsert%'
			  AND cardinality(pg_blocking_pids(pid)) > 0)`).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			break
		}
		select {
		case result := <-legacyResult:
			t.Fatalf("legacy writer bypassed the owner lock: %+v", result)
		case err := <-currentResult:
			t.Fatalf("current writer ended before the barrier: %v", err)
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatal("legacy writer did not reach the owner lock")
		}
	}
	close(releaseCurrent)
	select {
	case err := <-currentResult:
		if err != nil {
			t.Fatalf("current writer after legacy lock wait (want no 40P01): %v", err)
		}
	case <-ctx.Done():
		t.Fatal("current writer did not finish")
	}
	select {
	case result := <-legacyResult:
		if result.err != nil {
			t.Fatalf("legacy writer after owner wait (want no 40P01): %v", result.err)
		}
		if result.id != currentID {
			t.Fatalf("legacy writer ID = %q, want %q", result.id, currentID)
		}
	case <-ctx.Done():
		t.Fatal("legacy writer did not finish")
	}
	requireSingleLiveEdge(t, d, owner, currentID)
}

func TestBlockerPostgresLegacyCancelledHistoryDoesNotAdoptLiveID(t *testing.T) {
	ctx := t.Context()
	owner := "mixed cancelled history"
	d := openTopology(t, owner)
	at := time.Now().UTC().Truncate(time.Microsecond)
	live := bindEdge(t, d, "cancelled-history-live", owner, topology.PRMerged,
		"https://github.com/example/app/pull/124", at)
	historyID, err := legacyPRUpsertState(ctx, d, "cancelled-history-row", owner,
		"HTTPS://GITHUB.COM/Example/App/pull/124/", "cancelled", at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if historyID != "cancelled-history-row" {
		t.Fatalf("cancelled history adopted live ID %q", historyID)
	}
	var kind, state string
	var storedID string
	if err := d.QueryRow(ctx, `SELECT id, kind, state FROM todo_blockers
		WHERE todo_id = $1 AND state <> 'cancelled'`, owner).Scan(&storedID, &kind, &state); err != nil {
		t.Fatal(err)
	}
	if storedID != live.ID || kind != topology.PRMerged || state != db.TodoBlockerStateActive {
		t.Fatalf("cancelled history changed live edge: id=%q kind=%q state=%q", storedID, kind, state)
	}
	var count int
	if err := d.QueryRow(ctx, `SELECT count(*) FROM todo_blockers WHERE todo_id = $1`, owner).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("blocker rows = %d, want one live and one cancelled history", count)
	}
}

func TestBlockerPostgresStaleFactAndConcurrentSettlement(t *testing.T) {
	ctx := t.Context()
	d := openTopology(t, "publish")
	at := time.Now().UTC().Truncate(time.Microsecond)
	edge := bindEdge(t, d, "release-check", "publish", topology.PRMerged, "https://github.com/example/app/pull/12", at)
	observe := func(edge db.TodoBlockerRow, observedAt time.Time) *db.TodoBlockerRow {
		var saved *db.TodoBlockerRow
		if err := topology.Transact(ctx, d, at.Add(time.Second), func(w topology.Write) error {
			var err error
			saved, err = w.Observe(ctx, edge, observedAt, nil)
			return err
		}); err != nil {
			t.Error(err)
		}
		return saved
	}
	if saved := observe(edge, at.Add(-time.Microsecond)); saved != nil {
		t.Fatalf("settled from a stale observation: %+v", saved)
	}

	var workers sync.WaitGroup
	var wins atomic.Int32
	start := make(chan struct{})
	for range 12 {
		workers.Go(func() {
			<-start
			if saved := observe(edge, at); saved != nil {
				if saved.State != db.TodoBlockerStateSatisfied || !saved.WakePending || saved.ObservedAt == nil || !saved.ObservedAt.Equal(at) {
					t.Errorf("satisfaction and its wake did not commit together: %+v", saved)
				}
				wins.Add(1)
			}
		})
	}
	close(start)
	workers.Wait()
	if wins.Load() != 1 {
		t.Fatalf("won %d settlements, want one", wins.Load())
	}
	wakes, err := d.PendingTodoBlockerWakes(ctx)
	if err != nil || len(wakes) != 1 || wakes[0].ID != edge.ID || wakes[0].EdgeEpoch != edge.EdgeEpoch {
		t.Fatalf("durable wake = %+v, %v", wakes, err)
	}
	if kept := bindEdge(t, d, "duplicate", edge.TodoID, edge.Kind, edge.TargetRef, at); kept.ID != edge.ID || kept.State != db.TodoBlockerStateSatisfied {
		t.Fatalf("an idempotent write replaced a satisfied binding: %+v", kept)
	}

	manual := bindEdge(t, d, "owner-check", "publish", topology.ManualWait, "Confirm the rollout", at)
	if err := topology.Transact(ctx, d, at, func(w topology.Write) error {
		if _, err := w.Lock(ctx, []string{manual.TodoID}); err != nil {
			return err
		}
		cancelled, err := w.Remove(ctx, manual, true)
		if err == nil && (cancelled == nil || cancelled.State != db.TodoBlockerStateCancelled) {
			t.Errorf("cancel did not settle the edge: %+v", cancelled)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if saved := observe(manual, at); saved != nil {
		t.Fatalf("a late observation overwrote cancellation: %+v", saved)
	}
	if fresh := bindEdge(t, d, "second-check", manual.TodoID, manual.Kind, manual.TargetRef, at); fresh.ID == manual.ID || fresh.State != db.TodoBlockerStateActive {
		t.Fatalf("a new wait reused a cancelled edge: %+v", fresh)
	}
}

func TestBlockerPostgresReopenInvalidatesThePreviousEpoch(t *testing.T) {
	ctx := t.Context()
	d := openTopology(t, "build", "verify", "deploy")
	at := time.Now().UTC().Truncate(time.Microsecond)
	done := true
	basis, err := d.EditTodo(ctx, "build", db.TodoEdit{Done: &done}, at)
	if err != nil {
		t.Fatal(err)
	}
	waiting := bindEdge(t, d, "verify-build", "verify", topology.TodoDone, "build", at)
	started := bindEdge(t, d, "deploy-build", "deploy", topology.TodoDone, "build", at)
	observe := func(edge db.TodoBlockerRow, at time.Time, basis *db.TodoRow) *db.TodoBlockerRow {
		t.Helper()
		var saved *db.TodoBlockerRow
		if err := topology.Transact(ctx, d, at, func(w topology.Write) error {
			var err error
			saved, err = w.Observe(ctx, edge, at, basis)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return saved
	}
	receipt := observe(waiting, at, basis)
	if receipt == nil || observe(started, at, basis) == nil {
		t.Fatal("expected both downstream edges to settle")
	}
	if err := d.StartTodoWork(ctx, "deploy"); err != nil {
		t.Fatal(err)
	}
	open := false
	if err := topology.Transact(ctx, d, at.Add(time.Second), func(w topology.Write) error {
		_, err := w.EditReopening(ctx, "build", db.TodoEdit{Done: &open}, nil)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	edges, err := d.ListTodoBlockersByTodo(ctx, "verify")
	if err != nil || len(edges) != 1 || edges[0].State != db.TodoBlockerStateActive ||
		edges[0].EdgeEpoch != waiting.EdgeEpoch+1 || edges[0].WakePending || edges[0].ObservedAt != nil {
		t.Fatalf("reopened edge = %+v, %v", edges, err)
	}
	if saved := observe(waiting, at.Add(2*time.Second), basis); saved != nil {
		t.Fatalf("stale round re-settled the wait: %+v", saved)
	}
	if saved := observe(edges[0], at.Add(2*time.Second), basis); saved != nil {
		t.Fatalf("stale upstream completion re-settled the wait: %+v", saved)
	}
	retained, err := d.ListTodoBlockersByTodo(ctx, "deploy")
	if err != nil || len(retained) != 1 || retained[0].State != db.TodoBlockerStateSatisfied || retained[0].EdgeEpoch != started.EdgeEpoch {
		t.Fatalf("reopening touched already-started work: %+v, %v", retained, err)
	}
	completedAgain := at.Add(3 * time.Second)
	basis, err = d.EditTodo(ctx, "build", db.TodoEdit{Done: &done}, completedAgain)
	if err != nil || observe(edges[0], completedAgain, basis) == nil {
		t.Fatalf("second completion did not settle the new round: %v", err)
	}
	if err := d.AckTodoBlockerWake(ctx, *receipt); err != nil {
		t.Fatal(err)
	}
	current, err := d.ListTodoBlockersByTodo(ctx, "verify")
	if err != nil || len(current) != 1 || !current[0].WakePending {
		t.Fatalf("an old receipt cleared the new round: %+v, %v", current, err)
	}
}

func TestBlockerPostgresUnavailablePrerequisiteInvalidatesSettlement(t *testing.T) {
	d := openTopology(t)
	ctx := t.Context()
	for _, name := range []string{"delete", "cancel", "start failure"} {
		t.Run(name, func(t *testing.T) {
			at := time.Now().UTC().Truncate(time.Microsecond)
			source, waiting, ready := name+" source", name+" waiting", name+" ready"
			for _, id := range []string{source, waiting, ready} {
				if err := d.CreateTodo(ctx, db.TodoRow{ID: id, Title: id, CreatedAt: at, UpdatedAt: at}); err != nil {
					t.Fatal(err)
				}
			}
			active := bindEdge(t, d, waiting, waiting, topology.TodoDone, source, at)
			var receipt *db.TodoBlockerRow
			if err := topology.Transact(ctx, d, at, func(w topology.Write) error {
				rows, err := w.Lock(ctx, []string{source, ready})
				if err != nil {
					return err
				}
				// The legacy After path can observe a delivery merge on an open prerequisite.
				edge, err := w.Bind(ctx, db.TodoBlockerRow{ID: ready, TodoID: ready, TargetRef: source,
					Kind: topology.TodoDone, ConditionJSON: "{}", LegacyAfter: true})
				if err != nil {
					return err
				}
				receipt, err = w.Observe(ctx, *edge, at, rows[source])
				return err
			}); err != nil || receipt == nil || !receipt.WakePending {
				t.Fatalf("could not settle the earlier delivery: %+v, %v", receipt, err)
			}

			switch name {
			case "delete":
				if err := d.DeleteTodo(ctx, source); err != nil {
					t.Fatal(err)
				}
			case "cancel":
				if _, closed, err := d.ReviewDoneTodo(ctx, source, "Cancelled", false, at.Add(time.Second)); err != nil || !closed {
					t.Fatalf("cancel prerequisite: closed=%v, err=%v", closed, err)
				}
			case "start failure":
				if _, err := d.FailTodo(ctx, source, "Launcher failed", at.Add(time.Second)); err != nil {
					t.Fatal(err)
				}
			}
			edges, err := d.ListTodoBlockersByTodo(ctx, waiting)
			if err != nil || len(edges) != 1 || edges[0].ID != active.ID || edges[0].State != db.TodoBlockerStateActive ||
				edges[0].EdgeEpoch != active.EdgeEpoch || edges[0].TargetRef != source {
				t.Fatalf("unavailable prerequisite lost its active binding: %+v, %v", edges, err)
			}
			edges, err = d.ListTodoBlockersByTodo(ctx, ready)
			if err != nil || len(edges) != 1 || edges[0].ID != receipt.ID || edges[0].State != db.TodoBlockerStateActive ||
				edges[0].EdgeEpoch != receipt.EdgeEpoch+1 || edges[0].WakePending || edges[0].ObservedAt != nil || edges[0].ResolvedAt != nil {
				t.Fatalf("unavailable prerequisite kept the earlier settlement: %+v, %v", edges, err)
			}
			basis, err := d.GetTodo(ctx, source)
			if errors.Is(err, db.ErrTodoNotFound) {
				basis = &db.TodoRow{ID: source}
			} else if err != nil {
				t.Fatal(err)
			}
			if err := topology.Transact(ctx, d, at.Add(2*time.Second), func(w topology.Write) error {
				settled, err := w.Observe(ctx, edges[0], at.Add(2*time.Second), basis)
				if settled != nil {
					t.Errorf("settled an unavailable prerequisite: %+v", settled)
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestBlockerPostgresPrerequisiteHasNoCascadingForeignKey(t *testing.T) {
	d := openTopology(t, "cascade source", "cascade owner")
	ctx := t.Context()
	edge := bindEdge(t, d, "cascade edge", "cascade owner", topology.TodoDone, "cascade source", time.Now())
	if err := d.Transaction(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM todos WHERE id = $1`, edge.TargetRef)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	edges, err := d.ListTodoBlockersByTodo(ctx, edge.TodoID)
	if err != nil || len(edges) != 1 || edges[0].ID != edge.ID || edges[0].State != db.TodoBlockerStateActive {
		t.Fatalf("database deletion lost the prerequisite edge: %+v, %v", edges, err)
	}
}

func TestBlockerPostgresConcurrentGraphChangesCannotCreateCycle(t *testing.T) {
	d := openTopology(t, "a", "b", "c", "d")
	ctx := t.Context()
	at := time.Now().UTC()
	bindEdge(t, d, "ab", "a", topology.TodoDone, "b", at)
	bindEdge(t, d, "cd", "c", topology.TodoDone, "d", at)

	var writers sync.WaitGroup
	start := make(chan struct{})
	var added atomic.Int32
	for _, ends := range [][2]string{{"b", "c"}, {"d", "a"}} {
		writers.Go(func() {
			<-start
			err := topology.TransactGraph(ctx, d, at, func(w topology.Write) error {
				if _, err := w.Lock(ctx, ends[:]); err != nil {
					return err
				}
				_, err := w.Bind(ctx, db.TodoBlockerRow{ID: ends[0] + ends[1], TodoID: ends[0],
					Kind: topology.TodoDone, TargetRef: ends[1], ConditionJSON: "{}"})
				return err
			})
			var conflict topology.Conflict
			switch {
			case err == nil:
				added.Add(1)
			case errors.As(err, &conflict):
			default:
				t.Error(err)
			}
		})
	}
	close(start)
	writers.Wait()
	if added.Load() != 1 {
		t.Fatalf("committed %d edits, want one", added.Load())
	}
}
