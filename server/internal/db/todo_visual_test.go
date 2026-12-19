package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestTodoVisualPersistenceDoesNotReviseTodo(t *testing.T) {
	d, ctx := open(t), context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := d.CreateTodo(ctx, TodoRow{ID: "visual-db", Title: "Visual", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := d.GetTodoVisual(ctx, "visual-db"); err != nil || found {
		t.Fatalf("empty visual = found %v, %v", found, err)
	}
	conversation := "conversation-visual"
	row := TodoVisualRow{TodoID: "visual-db", View: json.RawMessage(`{"sections":[{"items":[{"type":"markdown","text":"verified"}]}]}`),
		Summary: "Verified the result", SourceRev: now, SourceConversationID: &conversation, GeneratedBy: "agent-test", UpdatedAt: now.Add(time.Minute)}
	if err := d.UpsertTodoVisual(ctx, row); err != nil {
		t.Fatal(err)
	}
	got, found, err := d.GetTodoVisual(ctx, "visual-db")
	if err != nil || !found || got.Summary != row.Summary || got.SourceConversationID == nil || *got.SourceConversationID != conversation || got.GeneratedBy != "agent-test" {
		t.Fatalf("saved visual = %+v, %v, %v", got, found, err)
	}
	todo, err := d.GetTodo(ctx, "visual-db")
	if err != nil || !todo.UpdatedAt.Equal(now) {
		t.Fatalf("visual sidecar revised todo: %+v, %v", todo, err)
	}
	row.Summary, row.GeneratedBy, row.UpdatedAt = "Replacement", "agent-next", now.Add(2*time.Minute)
	if err := d.UpsertTodoVisual(ctx, row); err != nil {
		t.Fatal(err)
	}
	got, _, _ = d.GetTodoVisual(ctx, "visual-db")
	if got.Summary != "Replacement" || got.GeneratedBy != "agent-next" {
		t.Fatalf("upsert = %+v", got)
	}
	if err := d.UpsertTodoVisual(ctx, TodoVisualRow{TodoID: "missing-visual", View: json.RawMessage(`{"sections":[]}`), Summary: "x", SourceRev: now, GeneratedBy: "agent", UpdatedAt: now}); !errors.Is(err, ErrTodoNotFound) {
		t.Fatalf("missing todo = %v", err)
	}
}

func TestTodoVisualSourceRevisionIsMonotonicUnderConcurrency(t *testing.T) {
	d, ctx := open(t), context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := d.CreateTodo(ctx, TodoRow{ID: "visual-race", Title: "Visual", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	const writes = 16
	start := make(chan struct{})
	unexpected := make(chan error, writes)
	var wg sync.WaitGroup
	for i := 0; i < writes; i++ {
		row := TodoVisualRow{TodoID: "visual-race", View: json.RawMessage(`{"sections":[]}`), Summary: fmt.Sprintf("revision-%02d", i),
			SourceRev: now.Add(time.Duration(i) * time.Second), GeneratedBy: "agent-race", UpdatedAt: now.Add(time.Hour)}
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := d.UpsertTodoVisual(ctx, row); err != nil && !errors.Is(err, ErrTodoVisualSourceRevStale) {
				unexpected <- err
			}
		}()
	}
	close(start)
	wg.Wait()
	close(unexpected)
	for err := range unexpected {
		t.Errorf("concurrent visual write: %v", err)
	}
	latestRev := now.Add((writes - 1) * time.Second)
	got, found, err := d.GetTodoVisual(ctx, "visual-race")
	if err != nil || !found || !got.SourceRev.Equal(latestRev) || got.Summary != "revision-15" {
		t.Fatalf("newest revision did not win: %+v, %v, %v", got, found, err)
	}
	late := got
	late.SourceRev, late.Summary = now.Add(3*time.Second), "late stale completion"
	if err := d.UpsertTodoVisual(ctx, late); !errors.Is(err, ErrTodoVisualSourceRevStale) {
		t.Fatalf("late stale write = %v", err)
	}
	after, _, _ := d.GetTodoVisual(ctx, "visual-race")
	if !after.SourceRev.Equal(latestRev) || after.Summary != "revision-15" {
		t.Fatalf("late stale write replaced current visual: %+v", after)
	}
	refresh := after
	refresh.Summary, refresh.GeneratedBy, refresh.UpdatedAt = "same revision refresh", "agent-refresh", now.Add(2*time.Hour)
	if err := d.UpsertTodoVisual(ctx, refresh); err != nil {
		t.Fatalf("same-revision refresh: %v", err)
	}
	got, _, _ = d.GetTodoVisual(ctx, "visual-race")
	if got.Summary != "same revision refresh" || got.GeneratedBy != "agent-refresh" || !got.SourceRev.Equal(latestRev) {
		t.Fatalf("same-revision refresh = %+v", got)
	}
	todo, err := d.GetTodo(ctx, "visual-race")
	if err != nil || !todo.UpdatedAt.Equal(now) {
		t.Fatalf("visual race revised todo: %+v, %v", todo, err)
	}
}

func TestVisualRevisionCASRejectsAStaleWriter(t *testing.T) {
	d, ctx := open(t), context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := d.CreateTodo(ctx, TodoRow{ID: "visual-cas", Title: "Visual", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	row := TodoVisualRow{TodoID: "visual-cas", View: json.RawMessage(`{"sections":[]}`), Summary: "initial",
		SourceRev: now, SourceHash: "hash-1", GeneratedBy: "agent", UpdatedAt: now}
	if err := d.UpsertTodoVisual(ctx, row); err != nil {
		t.Fatal(err)
	}
	before, _, err := d.GetTodoVisual(ctx, row.TodoID)
	if err != nil {
		t.Fatal(err)
	}
	row.Summary = "newer explicit canvas"
	row.SourceHash = "hash-2"
	row.UpdatedAt = now.Add(time.Minute)
	if err := d.UpsertTodoVisual(ctx, row); err != nil {
		t.Fatal(err)
	}
	staleRevision := before.Revision
	row.Summary = "late automatic canvas"
	row.SourceHash = "hash-old"
	row.ExpectedRevision = &staleRevision
	row.UpdatedAt = now.Add(2 * time.Minute)
	if err := d.UpsertTodoVisual(ctx, row); !errors.Is(err, ErrTodoVisualSourceRevStale) {
		t.Fatalf("stale CAS write error = %v", err)
	}
	got, _, err := d.GetTodoVisual(ctx, row.TodoID)
	if err != nil || got.Summary != "newer explicit canvas" || got.SourceHash != "hash-2" {
		t.Fatalf("stale CAS write replaced newer canvas: %+v, %v", got, err)
	}

	absent := int64(-1)
	row.TodoID = "visual-cas-absent"
	row.ExpectedRevision = &absent
	if err := d.CreateTodo(ctx, TodoRow{ID: row.TodoID, Title: "Visual", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertTodoVisual(ctx, row); err != nil {
		t.Fatalf("absence CAS on a new row: %v", err)
	}
	missing := int64(7)
	row.TodoID = "visual-cas-deleted"
	row.ExpectedRevision = &missing
	if err := d.CreateTodo(ctx, TodoRow{ID: row.TodoID, Title: "Visual", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertTodoVisual(ctx, row); !errors.Is(err, ErrTodoVisualSourceRevStale) {
		t.Fatalf("expected-existing insert into absent row error = %v", err)
	}
	if _, found, err := d.GetTodoVisual(ctx, row.TodoID); err != nil || found {
		t.Fatalf("expected-existing insert created a row: found=%v err=%v", found, err)
	}
}

func TestLegacyVisualWriterInvalidatesHashAndAdvancesRevision(t *testing.T) {
	d, ctx := open(t), context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := d.CreateTodo(ctx, TodoRow{ID: "visual-legacy-writer", Title: "Visual", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	row := TodoVisualRow{TodoID: "visual-legacy-writer", View: json.RawMessage(`{"sections":[]}`), Summary: "new",
		SourceRev: now, SourceHash: "certified", ObservationHash: "observation-certified", GeneratedBy: "new", UpdatedAt: now}
	if err := d.UpsertTodoVisual(ctx, row); err != nil {
		t.Fatal(err)
	}
	_, err := d.pool.Exec(ctx, `UPDATE todo_visuals SET summary='old writer', updated_at=$2 WHERE todo_id=$1`, row.TodoID, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := d.GetTodoVisual(ctx, row.TodoID)
	if err != nil || got.Summary != "old writer" || got.SourceHash != "" || got.ObservationHash != "" || got.Revision != 1 {
		t.Fatalf("legacy write was not invalidated: %+v, %v", got, err)
	}
	stale := int64(0)
	row.Summary = "new writer"
	row.SourceHash = "new-certified"
	row.ExpectedRevision = &stale
	if err := d.UpsertTodoVisual(ctx, row); !errors.Is(err, ErrTodoVisualSourceRevStale) {
		t.Fatalf("new writer missed legacy revision change: %v", err)
	}
}

func TestHashCertifiedCASWriteBypassesLegacySourceRevFloor(t *testing.T) {
	d, ctx := open(t), context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := d.CreateTodo(ctx, TodoRow{ID: "visual-high-rev", Title: "Visual", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	row := TodoVisualRow{TodoID: "visual-high-rev", View: json.RawMessage(`{"sections":[]}`), Summary: "legacy",
		SourceRev: now.Add(2 * time.Hour), SourceHash: "", GeneratedBy: "old", UpdatedAt: now}
	if err := d.UpsertTodoVisual(ctx, row); err != nil {
		t.Fatal(err)
	}
	stored, _, err := d.GetTodoVisual(ctx, row.TodoID)
	if err != nil {
		t.Fatal(err)
	}
	rev := stored.Revision
	row.SourceRev = now
	row.SourceHash = "certified-hash"
	row.Summary = "hash-aware refresh"
	row.ExpectedRevision = &rev
	if err := d.UpsertTodoVisual(ctx, row); err != nil {
		t.Fatalf("hash-certified CAS write blocked by legacy source_rev: %v", err)
	}
	stored, _, err = d.GetTodoVisual(ctx, row.TodoID)
	if err != nil || stored.SourceHash != "certified-hash" || !stored.ObservedRev.Equal(now) ||
		!stored.SourceRev.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("certified refresh lowered the legacy floor or lost its observation: %+v, %v", stored, err)
	}

	// This is the N-1 manager's late explicit UPDATE. Its own WHERE compares the preserved
	// high-water source_rev, so the 11:00 write cannot replace the 12:00 canvas after the
	// certified refresh legitimately lowered observed_rev to 10:00.
	late := now.Add(time.Hour)
	tag, err := d.pool.Exec(ctx, `UPDATE todo_visuals SET summary='late N-1', source_rev=$2, updated_at=$3
		WHERE todo_id=$1 AND source_rev <= $2`, row.TodoID, late, late)
	if err != nil {
		t.Fatal(err)
	}
	if tag.RowsAffected() != 0 {
		t.Fatalf("N-1 stale explicit write affected %d rows", tag.RowsAffected())
	}
	afterLate, _, err := d.GetTodoVisual(ctx, row.TodoID)
	if err != nil || afterLate.Summary != "hash-aware refresh" || afterLate.SourceHash != "certified-hash" || afterLate.Revision != stored.Revision {
		t.Fatalf("N-1 stale write changed the canvas: %+v, %v", afterLate, err)
	}

	rev = stored.Revision
	row.SourceRev = now.Add(-time.Hour)
	row.SourceHash = ""
	row.ExpectedRevision = &rev
	if err := d.UpsertTodoVisual(ctx, row); !errors.Is(err, ErrTodoVisualSourceRevStale) {
		t.Fatalf("legacy explicit write bypassed source_rev monotonicity: %v", err)
	}
}

func currentVisualHash(t *testing.T, d *DB, id string) string {
	t.Helper()
	ctx := context.Background()
	todo, err := d.GetTodo(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	decisions, err := d.ListTodoDecisions(ctx, id, true)
	if err != nil {
		t.Fatal(err)
	}
	blockers, err := d.ListTodoBlockersByTodo(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return TodoVisualMaterialHashWithBlockers(TodoMaterialHash(todo), decisions, blockers)
}

func TestTodoMaterialHashIgnoresActivityAndTracksMaterialFacts(t *testing.T) {
	d, ctx := open(t), context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	const id = "visual-content-rev"
	if err := d.CreateTodo(ctx, TodoRow{ID: id, Title: "Visual", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	initial := currentVisualHash(t, d, id)

	linkAt := now.Add(time.Minute)
	if _, err := d.LinkTodoAgent(ctx, id, "content-machine", "worker", "Worker", "/work", "code", "", linkAt); err != nil {
		t.Fatal(err)
	}
	linked, err := d.GetTodo(ctx, id)
	if err != nil || !linked.UpdatedAt.Equal(linkAt) {
		t.Fatalf("Agent link did not update activity clock: %+v, %v", linked, err)
	}
	if got := currentVisualHash(t, d, id); got != initial {
		t.Fatal("Agent link changed material hash")
	}

	reviewAt := now.Add(2 * time.Minute)
	if _, err := d.pool.Exec(ctx, `UPDATE todos SET last_reviewed_at = $2, review_count = review_count + 1, updated_at = $2 WHERE id = $1`, id, reviewAt); err != nil {
		t.Fatal(err)
	}
	if got := currentVisualHash(t, d, id); got != initial {
		t.Fatal("lifecycle review changed material hash")
	}

	noopAt := now.Add(3 * time.Minute)
	sameTitle := "Visual"
	if _, err := d.EditTodo(ctx, id, TodoEdit{Title: &sameTitle}, noopAt); err != nil {
		t.Fatal(err)
	}
	if got := currentVisualHash(t, d, id); got != initial {
		t.Fatal("no-op edit changed material hash")
	}

	decisionAt := now.Add(4 * time.Minute)
	for _, decisionID := range []string{"visual-content-decision-1", "visual-content-decision-2"} {
		inserted, err := d.InsertTodoDecision(ctx, TodoDecisionRow{ID: decisionID, TodoID: id,
			Question: "Proceed?", Choice: "yes", Source: DecisionManual, CreatedAt: decisionAt})
		if err != nil || !inserted {
			t.Fatalf("insert decision %s = %v, %v", decisionID, inserted, err)
		}
	}
	decided := currentVisualHash(t, d, id)
	if decided == initial {
		t.Fatal("decision insert did not change material hash")
	}
	if _, err := d.SetTodoDecisionSupersedes(ctx, id, "visual-content-decision-2", "visual-content-decision-1", now.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	superseded := currentVisualHash(t, d, id)
	if superseded == decided {
		t.Fatal("supersede did not change material hash")
	}

	editAt := now.Add(6 * time.Minute)
	changedTitle := "Materially changed"
	if _, err := d.UpdateTodo(ctx, id, &changedTitle, nil, nil, editAt); err != nil {
		t.Fatal(err)
	}
	edited := currentVisualHash(t, d, id)
	if edited == superseded {
		t.Fatal("title edit did not change material hash")
	}

	threadAt := editAt.Add(time.Minute)
	if _, err := d.pool.Exec(ctx, `UPDATE todos
		SET thread = '{"channel":"test","chat_id":"chat-content","thread_id":"thread-content","title":"Topic"}'::jsonb, updated_at = $2
		WHERE id = $1`, id, threadAt); err != nil {
		t.Fatal(err)
	}
	threaded := currentVisualHash(t, d, id)
	if threaded == edited {
		t.Fatal("thread bind did not change material hash")
	}
	if _, err := d.pool.Exec(ctx, `UPDATE todos
		SET thread = jsonb_set(thread, '{followups}', '{"since":"2026-12-08T00:00:00Z"}'::jsonb)
		WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if got := currentVisualHash(t, d, id); got != threaded {
		t.Fatal("thread follow-up checkpoint changed material hash")
	}

	runAt := threadAt.Add(time.Minute)
	if _, err := d.pool.Exec(ctx, `UPDATE todos
		SET external_run = '{"source":"workflow","run_id":"content-run","status":"running","updated_at":"2026-12-08T00:00:00Z"}'::jsonb,
		    updated_at = $2
		WHERE id = $1`, id, runAt); err != nil {
		t.Fatal(err)
	}
	linkedRun := currentVisualHash(t, d, id)
	if linkedRun == threaded {
		t.Fatal("external-run link did not change material hash")
	}
	if _, err := d.pool.Exec(ctx, `UPDATE todos
		SET external_run = jsonb_set(external_run, '{updated_at}', '"2026-12-08T01:00:00Z"'::jsonb)
		WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if got := currentVisualHash(t, d, id); got != linkedRun {
		t.Fatal("external-run observation clock changed the material hash")
	}
	if _, err := d.pool.Exec(ctx, `UPDATE todos SET external_run = NULL, updated_at = $2 WHERE id = $1`, id, runAt.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := currentVisualHash(t, d, id); got == linkedRun {
		t.Fatal("external-run unlink did not change material hash")
	}

	beforeBlocker := currentVisualHash(t, d, id)
	if _, err := d.pool.Exec(ctx, `INSERT INTO todo_blockers (id, todo_id, kind, target_ref, state, condition_json, observed_at, wake_pending)
		VALUES ('visual-blocker', $1, 'manual_wait', 'owner', 'active', '{}', NULL, false)`, id); err != nil {
		t.Fatal(err)
	}
	activeBlocker := currentVisualHash(t, d, id)
	if activeBlocker == beforeBlocker {
		t.Fatal("blocker add did not change material hash")
	}
	if _, err := d.pool.Exec(ctx, `UPDATE todo_blockers
		SET attempts = 4, updated_at = now() WHERE id = 'visual-blocker'`); err != nil {
		t.Fatal(err)
	}
	if got := currentVisualHash(t, d, id); got != activeBlocker {
		t.Fatal("blocker attempt/wake bookkeeping changed material hash")
	}
	if _, err := d.pool.Exec(ctx, `UPDATE todo_blockers
		SET state = 'cancelled', resolved_at = now() WHERE id = 'visual-blocker'`); err != nil {
		t.Fatal(err)
	}
	if got := currentVisualHash(t, d, id); got == activeBlocker {
		t.Fatal("blocker cancellation did not change material hash")
	}
}

func TestHistoricalDecisionCopyChangesTargetHash(t *testing.T) {
	d, ctx := open(t), context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	const id = "visual-historical-decision"
	if err := d.CreateTodo(ctx, TodoRow{ID: id, Title: "Visual", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	before := currentVisualHash(t, d, id)
	inserted, err := d.InsertTodoDecision(ctx, TodoDecisionRow{ID: "copied-historical-decision", TodoID: id,
		Question: "Old question", Choice: "old answer", Source: DecisionManual, CreatedAt: now.Add(-100 * time.Hour)})
	if err != nil || !inserted {
		t.Fatalf("copy historical decision = %v, %v", inserted, err)
	}
	if got := currentVisualHash(t, d, id); got == before {
		t.Fatal("historical decision did not change target hash")
	}
}

func TestSourceReportAndRestoreActivityDoNotChangeHash(t *testing.T) {
	d, ctx := open(t), context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	const id = "visual-source-activity"
	if err := d.CreateTodo(ctx, TodoRow{ID: id, Title: "Visual", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `UPDATE todos SET source = '{"channel":"test","chat_id":"chat","message_id":"message"}'::jsonb WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	before := currentVisualHash(t, d, id)
	reportAt := now.Add(time.Minute)
	if _, err := d.pool.Exec(ctx, `UPDATE todos
		SET source = source || '{"reported_at":"2026-12-08T00:00:00Z","attempts":2,"report_text":"old report","report_due_at":"2026-12-08T00:00:00Z","report_full_reply":true}'::jsonb,
		    restored_at = $2, updated_at = $2
		WHERE id = $1`, id, reportAt); err != nil {
		t.Fatal(err)
	}
	if got := currentVisualHash(t, d, id); got != before {
		t.Fatal("report claim or restore changed material hash")
	}
	if _, err := d.pool.Exec(ctx, `UPDATE todos SET source = source || '{"no_report":true}'::jsonb WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if got := currentVisualHash(t, d, id); got == before {
		t.Fatal("owner no-report change did not change material hash")
	}
}

func TestTodoMaterialHashCanonicalizesAfterDependencySet(t *testing.T) {
	now := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	a := TodoRow{ID: "after-set", CreatedAt: now, After: []string{"todo-b", "todo-a"}}
	b := TodoRow{ID: "after-set", CreatedAt: now, After: []string{"todo-a", "todo-b"}}
	if TodoMaterialHash(&a) != TodoMaterialHash(&b) {
		t.Fatal("reordering the same After dependency set changed the material hash")
	}
	empty := TodoRow{ID: "after-set", CreatedAt: now}
	b.After = nil
	if TodoMaterialHash(&empty) != TodoMaterialHash(&b) {
		t.Fatal("nil and empty After sets changed the material hash")
	}
}

func TestMaterialHashNormalizesTimeZones(t *testing.T) {
	instant := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	other := instant.In(time.FixedZone("UTC+8", 8*60*60))
	dueA, dueB := instant, other
	todoA := TodoRow{ID: "timezone", Title: "Same instant", CreatedAt: instant, DueAt: &dueA}
	todoB := TodoRow{ID: "timezone", Title: "Same instant", CreatedAt: other, DueAt: &dueB}
	decisionsA := []TodoDecisionRow{{ID: "decision", CreatedAt: instant}}
	decisionsB := []TodoDecisionRow{{ID: "decision", CreatedAt: other}}
	resolvedA, resolvedB := instant, other
	blockersA := []TodoBlockerRow{{ID: "blocker", State: "waiting", ResolvedAt: &resolvedA}}
	blockersB := []TodoBlockerRow{{ID: "blocker", State: "waiting", ResolvedAt: &resolvedB}}
	hashA := TodoVisualMaterialHashWithBlockers(TodoMaterialHash(&todoA), decisionsA, blockersA)
	hashB := TodoVisualMaterialHashWithBlockers(TodoMaterialHash(&todoB), decisionsB, blockersB)
	if hashA != hashB {
		t.Fatalf("same instants in different zones produced different material hashes: %s != %s", hashA, hashB)
	}
}

func TestTodoVisualMigrationConstraints(t *testing.T) {
	d, ctx := open(t), context.Background()
	now := time.Now().UTC()
	if err := d.CreateTodo(ctx, TodoRow{ID: "visual-check", Title: "Visual", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct{ view, summary string }{
		"array":         {`[]`, "summary"},
		"blank summary": {`{"sections":[]}`, "  "},
		"oversize":      {`{"sections":[],"padding":"` + strings.Repeat("x", 33000) + `"}`, "summary"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := d.pool.Exec(ctx, `INSERT INTO todo_visuals(todo_id,view,summary,source_rev,generated_by,updated_at) VALUES($1,$2,$3,$4,$5,$6)`,
				"visual-check", tc.view, tc.summary, now, "agent", now)
			if err == nil {
				t.Fatal("invalid row was accepted")
			}
		})
	}
	prefix, suffix := `{"sections":[],"padding":"`, `"}`
	compact := prefix + strings.Repeat("x", 32767-len(prefix)-len(suffix)) + suffix
	if len(compact) != 32767 {
		t.Fatalf("compact fixture length = %d", len(compact))
	}
	if err := d.UpsertTodoVisual(ctx, TodoVisualRow{TodoID: "visual-check", View: json.RawMessage(compact), Summary: "summary",
		SourceRev: now, GeneratedBy: "agent", UpdatedAt: now}); !errors.Is(err, ErrInvalidTodoVisual) {
		t.Fatalf("jsonb text expansion check violation = %v", err)
	}
}
