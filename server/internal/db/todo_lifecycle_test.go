package db

import (
	"fmt"
	"regexp"
	"sync"
	"testing"
	"time"
)

const todoLifecycleMigrationVersion = 20261204155352

const todoLifecycleMigrationFile = "migrations/manager/20261204155352_todo_item_lifecycle.sql"

func TestTodoItemLifecycleMigrationUpgradeAndBackfill(t *testing.T) {
	ctx := t.Context()
	url := freshDatabase(t)
	d, err := Attach(ctx, url, ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	before := buildOf(t, func(v int64) bool { return v < todoLifecycleMigrationVersion }, nil)
	if err := d.migrateFrom(ctx, before); err != nil {
		t.Fatalf("migrate before lifecycle: %v", err)
	}

	created := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
	if _, err := d.pool.Exec(ctx, `INSERT INTO todos (id, title, created_at, updated_at) VALUES
		('todo_ask_backfill', 'old question', $1, $1),
		('todo_work_backfill', 'old work', $1, $1)`, created); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO todos (id, title, created_at, updated_at, done_at)
		VALUES ('todo_ask_closed_backfill', 'closed question', $1, $1, $1)`, created); err != nil {
		t.Fatal(err)
	}
	beforeMigration := time.Now().UTC()
	if err := d.migrateFrom(ctx, migrations); err != nil {
		t.Fatalf("migrate lifecycle: %v", err)
	}
	afterMigration := time.Now().UTC()

	ask, err := d.GetTodo(ctx, "todo_ask_backfill")
	if err != nil {
		t.Fatal(err)
	}
	if ask.ReviewAt == nil || ask.ReviewAt.Before(beforeMigration.Add(23*time.Hour)) || ask.ReviewAt.After(afterMigration.Add(25*time.Hour)) {
		t.Fatalf("ask backfill review_at = %v", ask.ReviewAt)
	}
	wantExpiry := created.Add(14 * 24 * time.Hour)
	if ask.ExpiresAt == nil || !ask.ExpiresAt.Equal(wantExpiry) {
		t.Fatalf("ask backfill expires_at = %v, want %v", ask.ExpiresAt, wantExpiry)
	}
	work, err := d.GetTodo(ctx, "todo_work_backfill")
	if err != nil {
		t.Fatal(err)
	}
	if work.ReviewAt == nil || work.ExpiresAt != nil {
		t.Fatalf("work backfill = review %v expiry %v", work.ReviewAt, work.ExpiresAt)
	}
	closed, err := d.GetTodo(ctx, "todo_ask_closed_backfill")
	if err != nil {
		t.Fatal(err)
	}
	if closed.ReviewAt != nil || closed.ExpiresAt != nil {
		t.Fatalf("closed row was backfilled: review %v expiry %v", closed.ReviewAt, closed.ExpiresAt)
	}

	var columns, indexes int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
		WHERE table_schema='public' AND table_name='todos'
		  AND column_name IN ('review_at','expires_at','review_interval_sec','lifecycle_state','last_reviewed_at','review_count')`).Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if columns != 6 {
		t.Fatalf("lifecycle columns = %d, want 6", columns)
	}
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM pg_indexes
		WHERE schemaname='public' AND tablename='todos' AND indexname='todos_lifecycle_review_idx'`).Scan(&indexes); err != nil {
		t.Fatal(err)
	}
	if indexes != 1 {
		t.Fatalf("lifecycle review index count = %d", indexes)
	}
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM pg_indexes
		WHERE schemaname='public' AND tablename='todos' AND indexname='todos_lifecycle_expires_idx'`).Scan(&indexes); err != nil {
		t.Fatal(err)
	}
	if indexes != 1 {
		t.Fatalf("lifecycle expires index count = %d", indexes)
	}
	if _, err := d.pool.Exec(ctx, `UPDATE todos SET lifecycle_state='closed' WHERE id='todo_work_backfill'`); err == nil {
		t.Fatal("lifecycle_state accepted a closed value")
	}
	if _, err := d.pool.Exec(ctx, `UPDATE todos SET review_interval_sec=-1 WHERE id='todo_work_backfill'`); err == nil {
		t.Fatal("review_interval_sec accepted a negative value")
	}

	// Running only the idempotent backfill statements again must not move clocks already claimed or customized.
	customReview := created.Add(72 * time.Hour)
	customExpiry := created.Add(30 * 24 * time.Hour)
	if _, err := d.pool.Exec(ctx, `UPDATE todos SET review_at=$1 WHERE id='todo_work_backfill'`, customReview); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `UPDATE todos SET expires_at=$1 WHERE id='todo_ask_backfill'`, customExpiry); err != nil {
		t.Fatal(err)
	}
	sql, err := migrations.ReadFile(todoLifecycleMigrationFile)
	if err != nil {
		t.Fatal(err)
	}
	statements := regexp.MustCompile(`(?s)UPDATE todos.*?;`).FindAll(sql, -1)
	if len(statements) != 2 {
		t.Fatalf("found %d backfill statements, want 2", len(statements))
	}
	for _, statement := range statements {
		if _, err := d.pool.Exec(ctx, string(statement)); err != nil {
			t.Fatalf("rerun backfill: %v\n%s", err, statement)
		}
	}
	work, _ = d.GetTodo(ctx, "todo_work_backfill")
	ask, _ = d.GetTodo(ctx, "todo_ask_backfill")
	if work.ReviewAt == nil || !work.ReviewAt.Equal(customReview) {
		t.Fatalf("rerun moved work review to %v", work.ReviewAt)
	}
	if ask.ExpiresAt == nil || !ask.ExpiresAt.Equal(customExpiry) {
		t.Fatalf("rerun moved ask expiry to %v", ask.ExpiresAt)
	}

	// The runner has no down files; verify the manual reverse-order rollback on this scratch database.
	if _, err := d.pool.Exec(ctx, `DROP INDEX todos_lifecycle_expires_idx`); err != nil {
		t.Fatalf("drop lifecycle expires index: %v", err)
	}
	if _, err := d.pool.Exec(ctx, `DROP INDEX todos_lifecycle_review_idx`); err != nil {
		t.Fatalf("drop lifecycle review index: %v", err)
	}
	if _, err := d.pool.Exec(ctx, `ALTER TABLE todos
		DROP COLUMN review_count, DROP COLUMN last_reviewed_at, DROP COLUMN lifecycle_state,
		DROP COLUMN review_interval_sec, DROP COLUMN expires_at, DROP COLUMN review_at`); err != nil {
		t.Fatalf("drop lifecycle columns: %v", err)
	}
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
		WHERE table_schema='public' AND table_name='todos'
		  AND column_name IN ('review_at','expires_at','review_interval_sec','lifecycle_state','last_reviewed_at','review_count')`).Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if columns != 0 {
		t.Fatalf("rollback left %d lifecycle columns", columns)
	}
}

func TestClaimDueLifecycleTodosCasAndBatch(t *testing.T) {
	ctx := t.Context()
	d := open(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	reviewDue := now.Add(-time.Minute)
	future := now.Add(time.Hour)
	expired := now.Add(-time.Hour)
	lastAfterExpiry := now.Add(-30 * time.Minute)
	rows := []TodoRow{
		{ID: "todo_lc_review", Title: "review due", CreatedAt: now, UpdatedAt: now, ReviewAt: &reviewDue},
		{ID: "todo_ask_lc_expiry", Title: "expiry due", CreatedAt: now, UpdatedAt: now, ReviewAt: &future, ExpiresAt: &expired},
		{ID: "todo_lc_future", Title: "future", CreatedAt: now, UpdatedAt: now, ReviewAt: &future},
		{ID: "todo_lc_observed", Title: "expiry already observed", CreatedAt: now, UpdatedAt: now, ReviewAt: &future, ExpiresAt: &expired, LastReviewedAt: &lastAfterExpiry},
		{ID: "todo_lc_done", Title: "done", CreatedAt: now, UpdatedAt: now, ReviewAt: &reviewDue, DoneAt: &now},
		// A row inserted through a path that bypassed creation defaults (e.g. CreateTodoTx): no clocks at all.
		{ID: "todo_lc_unclocked", Title: "never clocked", CreatedAt: now, UpdatedAt: now},
	}
	for _, row := range rows {
		if err := d.CreateTodo(ctx, row); err != nil {
			t.Fatalf("create %s: %v", row.ID, err)
		}
	}

	claims, err := d.ClaimDueLifecycleTodos(ctx, now, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(claims) != 3 {
		t.Fatalf("claimed %d rows, want review, unobserved expiry and unclocked: %+v", len(claims), claims)
	}
	seen := map[string]bool{}
	for _, claim := range claims {
		seen[claim.ID] = true
		if claim.ReviewAt == nil || !claim.ReviewAt.After(now) {
			t.Fatalf("%s has no lease: %v", claim.ID, claim.ReviewAt)
		}
	}
	if !seen["todo_lc_review"] || !seen["todo_ask_lc_expiry"] || !seen["todo_lc_unclocked"] {
		t.Fatalf("claimed ids = %v", seen)
	}
	for _, claim := range claims {
		if claim.ID == "todo_lc_unclocked" && claim.PreviousReviewAt != nil {
			t.Fatalf("unclocked row should report nil previous review_at, got %v", *claim.PreviousReviewAt)
		}
	}
	again, err := d.ClaimDueLifecycleTodos(ctx, now, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != 0 {
		t.Fatalf("leased rows claimed again: %+v", again)
	}

	for _, claim := range claims {
		next := now.Add(24 * time.Hour)
		updated, err := d.UpdateTodoLifecycle(ctx, claim.ID, *claim.ReviewAt, TodoLifecycleUpdate{
			ReviewAt: next, ExpiresAt: claim.ExpiresAt, ReviewIntervalSec: 86400,
			LifecycleState: ItemLifecycleNeedsRecheck, LastReviewedAt: now,
		})
		if err != nil || !updated {
			t.Fatalf("finish %s: updated=%v err=%v", claim.ID, updated, err)
		}
		stale, err := d.UpdateTodoLifecycle(ctx, claim.ID, *claim.ReviewAt, TodoLifecycleUpdate{
			ReviewAt: next.Add(time.Hour), LifecycleState: ItemLifecycleExpired, LastReviewedAt: now,
		})
		if err != nil {
			t.Fatal(err)
		}
		if stale {
			t.Fatalf("%s accepted a stale lease", claim.ID)
		}
		row, err := d.GetTodo(ctx, claim.ID)
		if err != nil {
			t.Fatal(err)
		}
		if row.ReviewCount != 1 || row.LastReviewedAt == nil || !row.LastReviewedAt.Equal(now) || row.DoneAt != nil {
			t.Fatalf("%s after renewal: %+v", claim.ID, row)
		}
	}
}

func TestClaimDueLifecycleTodosConcurrent(t *testing.T) {
	ctx := t.Context()
	d := open(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	for i := range 12 {
		reviewAt := now.Add(-time.Minute)
		if err := d.CreateTodo(ctx, TodoRow{ID: fmt.Sprintf("todo_lc_concurrent_%02d", i), Title: "due",
			CreatedAt: now, UpdatedAt: now, ReviewAt: &reviewAt}); err != nil {
			t.Fatal(err)
		}
	}
	const workers = 6
	var mu sync.Mutex
	var claimed []string
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rows, err := d.ClaimDueLifecycleTodos(ctx, now, 20)
			if err != nil {
				errs <- err
				return
			}
			mu.Lock()
			for _, row := range rows {
				claimed = append(claimed, row.ID)
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if len(claimed) != 12 {
		t.Fatalf("claimed %d rows, want 12 unique: %v", len(claimed), claimed)
	}
	seen := map[string]bool{}
	for _, id := range claimed {
		if seen[id] {
			t.Fatalf("%s was claimed twice", id)
		}
		seen[id] = true
	}
}

func lcBool(v bool) *bool { return &v }

// TestTodoEditApplyReopenResetsLifecycleClocks pins the reopen contract: a reopened row starts a fresh review round
// with the count and last-review stamp cleared, the observation state back to active and review_at recomputed from the
// edit moment and the row's interval (24h when no interval was stored).
func TestTodoEditApplyReopenResetsLifecycleClocks(t *testing.T) {
	at := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	oldReview := at.Add(-48 * time.Hour)
	oldReviewed := at.Add(-25 * time.Hour)
	doneAt := at.Add(-2 * time.Hour)
	cur := &TodoRow{
		ID: "todo_ask_reopen_apply", Title: "old question", CreatedAt: at.Add(-72 * time.Hour), UpdatedAt: at.Add(-2 * time.Hour),
		DoneAt: &doneAt, ReviewAt: &oldReview, LastReviewedAt: &oldReviewed,
		ReviewIntervalSec: 3600, ReviewCount: 7, LifecycleState: ItemLifecycleExpired,
	}
	TodoEdit{Done: lcBool(false)}.Apply(cur, at)
	if cur.DoneAt != nil {
		t.Fatalf("reopen left DoneAt set: %v", cur.DoneAt)
	}
	if cur.ReviewCount != 0 {
		t.Fatalf("review_count = %d, want 0", cur.ReviewCount)
	}
	if cur.LastReviewedAt != nil {
		t.Fatalf("last_reviewed_at = %v, want nil", cur.LastReviewedAt)
	}
	if cur.LifecycleState != ItemLifecycleActive {
		t.Fatalf("lifecycle_state = %q, want %q", cur.LifecycleState, ItemLifecycleActive)
	}
	wantReview := at.Add(time.Hour) // the stored 3600s interval
	if cur.ReviewAt == nil || !cur.ReviewAt.Equal(wantReview) {
		t.Fatalf("review_at = %v, want %v", cur.ReviewAt, wantReview)
	}

	// A row without an interval falls back to the 24h review cadence.
	noInterval := &TodoRow{ID: "todo_work_reopen_apply", DoneAt: &doneAt, ReviewCount: 3, LifecycleState: ItemLifecycleNeedsRecheck}
	TodoEdit{Done: lcBool(false)}.Apply(noInterval, at)
	if noInterval.ReviewAt == nil || !noInterval.ReviewAt.Equal(at.Add(24*time.Hour)) {
		t.Fatalf("default reopen review_at = %v, want %v", noInterval.ReviewAt, at.Add(24*time.Hour))
	}
	if noInterval.ReviewCount != 0 || noInterval.LastReviewedAt != nil || noInterval.LifecycleState != ItemLifecycleActive {
		t.Fatalf("default-interval reopen reset incomplete: %+v", noInterval)
	}

	// An ordinary edit that does not reopen must not touch the lifecycle clocks.
	ordinary := &TodoRow{ID: "todo_work_edit", DoneAt: nil, ReviewAt: &oldReview, ReviewCount: 2,
		LastReviewedAt: &oldReviewed, LifecycleState: ItemLifecycleNeedsRecheck, ReviewIntervalSec: 86400}
	title := "renamed"
	TodoEdit{Title: &title}.Apply(ordinary, at)
	if ordinary.ReviewCount != 2 || ordinary.LastReviewedAt == nil || !ordinary.LastReviewedAt.Equal(oldReviewed) ||
		ordinary.LifecycleState != ItemLifecycleNeedsRecheck || ordinary.ReviewAt == nil || !ordinary.ReviewAt.Equal(oldReview) {
		t.Fatalf("ordinary edit moved lifecycle clocks: %+v", ordinary)
	}
}

// TestEditTodoReopenPersistsLifecycleReset verifies the reset made by Apply reaches the database through EditTodoTx's
// column list (the in-memory Apply alone would otherwise be lost on the next read).
func TestEditTodoReopenPersistsLifecycleReset(t *testing.T) {
	ctx := t.Context()
	d := open(t)
	at := time.Now().UTC().Truncate(time.Microsecond)
	doneAt := at.Add(-time.Hour)
	oldReview := at.Add(-2 * time.Hour)
	oldReviewed := at.Add(-90 * time.Minute)
	row := TodoRow{
		ID: "todo_ask_reopen_persist", Title: "reopen persistence", CreatedAt: at.Add(-48 * time.Hour), UpdatedAt: doneAt,
		DoneAt: &doneAt, ReviewAt: &oldReview, LastReviewedAt: &oldReviewed,
		ReviewIntervalSec: 86400, ReviewCount: 4, LifecycleState: ItemLifecycleExpired,
	}
	if err := d.CreateTodo(ctx, row); err != nil {
		t.Fatal(err)
	}
	reopened, err := d.EditTodo(ctx, row.ID, TodoEdit{Done: lcBool(false)}, at)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.ReviewCount != 0 || reopened.LastReviewedAt != nil || reopened.LifecycleState != ItemLifecycleActive {
		t.Fatalf("EditTodo returned unreset row: %+v", reopened)
	}
	stored, err := d.GetTodo(ctx, row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.DoneAt != nil {
		t.Fatalf("stored row still done: %v", stored.DoneAt)
	}
	if stored.ReviewCount != 0 {
		t.Fatalf("stored review_count = %d, want 0", stored.ReviewCount)
	}
	if stored.LastReviewedAt != nil {
		t.Fatalf("stored last_reviewed_at = %v, want nil", stored.LastReviewedAt)
	}
	if stored.LifecycleState != ItemLifecycleActive {
		t.Fatalf("stored lifecycle_state = %q", stored.LifecycleState)
	}
	if stored.ReviewAt == nil || !stored.ReviewAt.Equal(at.Add(24*time.Hour)) {
		t.Fatalf("stored review_at = %v, want %v", stored.ReviewAt, at.Add(24*time.Hour))
	}
}

// TestEditTodoReopenClearsPastExpiry is the ma-review state-transition regression: reopening an expired ask whose
// hard-expiry clock is already in the past must clear that expiry, otherwise the sweep's expiry branch re-marks the
// reopened row expired within a minute. A future expiry is preserved.
func TestEditTodoReopenClearsPastExpiry(t *testing.T) {
	ctx := t.Context()
	d := open(t)
	at := time.Now().UTC().Truncate(time.Microsecond)
	doneAt := at.Add(-time.Hour)
	pastExpiry := at.Add(-2 * time.Hour)
	futureExpiry := at.Add(14 * 24 * time.Hour)
	rows := []TodoRow{
		{ID: "todo_ask_reopen_past_exp", Title: "past expiry", CreatedAt: at.Add(-48 * time.Hour), UpdatedAt: doneAt,
			DoneAt: &doneAt, LifecycleState: ItemLifecycleExpired, ExpiresAt: &pastExpiry},
		{ID: "todo_ask_reopen_future_exp", Title: "future expiry", CreatedAt: at.Add(-2 * time.Hour), UpdatedAt: doneAt,
			DoneAt: &doneAt, LifecycleState: ItemLifecycleActive, ExpiresAt: &futureExpiry},
	}
	for _, row := range rows {
		if err := d.CreateTodo(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.EditTodo(ctx, "todo_ask_reopen_past_exp", TodoEdit{Done: lcBool(false)}, at); err != nil {
		t.Fatal(err)
	}
	past, err := d.GetTodo(ctx, "todo_ask_reopen_past_exp")
	if err != nil {
		t.Fatal(err)
	}
	if past.ExpiresAt != nil {
		t.Fatalf("past expires_at survived reopen: %v", *past.ExpiresAt)
	}
	// The reopened row must not be claimable through the expiry branch at the same instant.
	claims, err := d.ClaimDueLifecycleTodos(ctx, at, 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range claims {
		if c.ID == "todo_ask_reopen_past_exp" {
			t.Fatal("reopened past-expiry row was re-claimed via expiry")
		}
	}
	if _, err := d.EditTodo(ctx, "todo_ask_reopen_future_exp", TodoEdit{Done: lcBool(false)}, at); err != nil {
		t.Fatal(err)
	}
	future, err := d.GetTodo(ctx, "todo_ask_reopen_future_exp")
	if err != nil {
		t.Fatal(err)
	}
	if future.ExpiresAt == nil || !future.ExpiresAt.Equal(futureExpiry) {
		t.Fatalf("future expires_at changed on reopen: %+v", future.ExpiresAt)
	}
}

// TestListAgedLifecycleAskTodos covers the briefing projection: only open question-to-dos in the two aged states are
// returned, ordered oldest-review first and capped; work todos, other states and closed rows are excluded.
func TestListAgedLifecycleAskTodos(t *testing.T) {
	ctx := t.Context()
	d := open(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	rows := []TodoRow{
		{ID: "todo_ask_aged_expired", Title: "expired ask", CreatedAt: now.Add(-48 * time.Hour), UpdatedAt: now.Add(-48 * time.Hour),
			LifecycleState: ItemLifecycleExpired, LastReviewedAt: ptrTime(now.Add(-2 * time.Hour))},
		{ID: "todo_ask_aged_recheck", Title: "recheck ask", CreatedAt: now.Add(-24 * time.Hour), UpdatedAt: now.Add(-24 * time.Hour),
			LifecycleState: ItemLifecycleNeedsRecheck, LastReviewedAt: ptrTime(now.Add(-time.Hour))},
		{ID: "todo_ask_active", Title: "active ask", CreatedAt: now, UpdatedAt: now, LifecycleState: ItemLifecycleActive},
		{ID: "todo_work_aged", Title: "work in expired state", CreatedAt: now, UpdatedAt: now, LifecycleState: ItemLifecycleExpired},
		{ID: "todo_ask_closed_aged", Title: "closed aged ask", CreatedAt: now, UpdatedAt: now, LifecycleState: ItemLifecycleExpired,
			DoneAt: ptrTime(now.Add(-time.Minute))},
	}
	for _, row := range rows {
		if err := d.CreateTodo(ctx, row); err != nil {
			t.Fatalf("create %s: %v", row.ID, err)
		}
	}
	got, err := d.ListAgedLifecycleAskTodos(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("aged rows = %d (%+v), want 2", len(got), got)
	}
	if got[0].ID != "todo_ask_aged_expired" || got[1].ID != "todo_ask_aged_recheck" {
		t.Fatalf("aged order/ids = %s, %s", got[0].ID, got[1].ID)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

// TestListOpenTodoLifecycle pins the B4 lightweight projection: only open rows are returned with their
// lifecycle columns, and a closed row is excluded even when it carries a lifecycle state.
func TestListOpenTodoLifecycle(t *testing.T) {
	ctx := t.Context()
	d := open(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	review := now.Add(-time.Hour)
	expiry := now.Add(24 * time.Hour)
	doneAt := now.Add(-time.Minute)
	rows := []TodoRow{
		{ID: "todo_digest_lc_open", Title: "open", CreatedAt: now, UpdatedAt: now,
			LifecycleState: ItemLifecycleNeedsRecheck, ReviewAt: &review, ExpiresAt: &expiry},
		{ID: "todo_digest_lc_active", Title: "active", CreatedAt: now, UpdatedAt: now,
			LifecycleState: ItemLifecycleActive},
		{ID: "todo_digest_lc_done", Title: "done", CreatedAt: now, UpdatedAt: now,
			LifecycleState: ItemLifecycleExpired, DoneAt: &doneAt, ReviewAt: &review},
	}
	for _, row := range rows {
		if err := d.CreateTodo(ctx, row); err != nil {
			t.Fatalf("create %s: %v", row.ID, err)
		}
	}
	got, err := d.ListOpenTodoLifecycle(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]TodoLifecycleColumns{}
	for _, r := range got {
		byID[r.ID] = r
	}
	open, ok := byID["todo_digest_lc_open"]
	if !ok {
		t.Fatalf("open row missing from %d rows", len(got))
	}
	if open.LifecycleState != ItemLifecycleNeedsRecheck {
		t.Fatalf("state = %q", open.LifecycleState)
	}
	if open.ReviewAt == nil || !open.ReviewAt.Equal(review) {
		t.Fatalf("review_at = %v", open.ReviewAt)
	}
	if open.ExpiresAt == nil || !open.ExpiresAt.Equal(expiry) {
		t.Fatalf("expires_at = %v", open.ExpiresAt)
	}
	if _, closed := byID["todo_digest_lc_done"]; closed {
		t.Fatal("closed row must be excluded from the open lifecycle projection")
	}
	if active, ok := byID["todo_digest_lc_active"]; !ok || active.LifecycleState != ItemLifecycleActive {
		t.Fatalf("active row = %+v, ok=%v", active, ok)
	}
}
