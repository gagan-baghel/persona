package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestTaskLinkCRUD(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	createLinkTestTodos(t, d, "task")
	store := d.TaskLinks()
	at := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	want := TaskLinkRow{
		ID: "link", TaskID: "task", Kind: "artifact", ExternalRef: "result",
		TaskLinkAttributes: TaskLinkAttributes{
			SourceExtension: "example", Role: TaskLinkDelivery(), DeliveryState: "awaiting-review",
			Label: "Report", URL: "https://example.org/results/report",
			MetaJSON: json.RawMessage(`{"summary": {"ready": true}}`),
		},
		State: TaskLinkStateConfirmed, SourceKind: TaskLinkSourceManual,
		CreatedAt: at, UpdatedAt: at,
	}
	createInput := want
	createInput.State, createInput.SourceKind = "", ""
	got, err := store.CreateLink(ctx, createInput)
	requireTaskLinkRow(t, got, err, want)
	got, err = store.GetLink(ctx, want.ID)
	requireTaskLinkRow(t, got, err, want)

	attributes := TaskLinkAttributes{SourceExtension: "reporting", Role: TaskLinkContext(), Label: "Background"}
	want.TaskLinkAttributes = attributes
	want.MetaJSON = json.RawMessage(`{}`)
	want.UpdatedAt = at.Add(time.Minute)
	got, err = store.UpdateLink(ctx, want.TaskID, want.ID, attributes, want.UpdatedAt)
	requireTaskLinkRow(t, got, err, want)
	got, err = store.GetLink(ctx, want.ID)
	requireTaskLinkRow(t, got, err, want)

	if err := store.DeleteLink(ctx, want.TaskID, want.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetLink(ctx, want.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("get removed link: %v", err)
	}
	if _, err := store.UpdateLink(ctx, want.TaskID, want.ID, attributes, at); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("update removed link: %v", err)
	}
	if err := store.DeleteLink(ctx, want.TaskID, want.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("delete removed link: %v", err)
	}
	if _, err := d.GetTodo(ctx, want.TaskID); err != nil {
		t.Fatalf("task after deleting its link: %v", err)
	}
}

func TestTaskLinkLookupsAndCascade(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	createLinkTestTodos(t, d, "first", "second", "third")
	store := d.TaskLinks()
	at := time.Now().UTC()
	for _, fixture := range []struct {
		id, taskID, kind, externalRef string
		role                          TaskLinkRole
	}{
		{"a", "first", "artifact", "shared", TaskLinkDelivery()},
		{"b", "second", "artifact", "shared", TaskLinkReference()},
		{"c", "third", "artifact", "shared", TaskLinkContext()},
		{"d", "first", "document", "shared", TaskLinkReference()},
		{"e", "first", "artifact", "other", TaskLinkContext()},
	} {
		link := TaskLinkRow{
			ID: fixture.id, TaskID: fixture.taskID, Kind: fixture.kind, ExternalRef: fixture.externalRef,
			TaskLinkAttributes: TaskLinkAttributes{Role: fixture.role}, CreatedAt: at, UpdatedAt: at,
		}
		got, err := store.CreateLink(ctx, link)
		if err != nil || string(got.MetaJSON) != "{}" {
			t.Fatalf("create link %s: metadata = %s, err = %v", fixture.id, got.MetaJSON, err)
		}
	}

	delivery, reference, background := TaskLinkDelivery(), TaskLinkReference(), TaskLinkContext()
	for _, tc := range []struct {
		name             string
		role             *TaskLinkRole
		forward, reverse []string
	}{
		{"all", nil, []string{"a", "d", "e"}, []string{"a", "b", "c"}},
		{"delivery", &delivery, []string{"a"}, []string{"a"}},
		{"reference", &reference, []string{"d"}, []string{"b"}},
		{"context", &background, []string{"e"}, []string{"c"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			links, err := store.ListForTask(t.Context(), "first", tc.role)
			requireTaskLinkIDs(t, links, err, tc.forward...)
			links, err = store.ListForExternalRef(t.Context(), "artifact", "shared", tc.role)
			requireTaskLinkIDs(t, links, err, tc.reverse...)
		})
	}

	if err := d.DeleteTodo(ctx, "first"); err != nil {
		t.Fatal(err)
	}
	links, err := store.ListForTask(ctx, "first", nil)
	requireTaskLinkIDs(t, links, err)
	links, err = store.ListForExternalRef(ctx, "artifact", "shared", nil)
	requireTaskLinkIDs(t, links, err, "b", "c")
	links, err = store.ListForExternalRef(ctx, "artifact", "shared", &delivery)
	requireTaskLinkIDs(t, links, err)
}

func TestTaskLinkRejectsInvalidRoles(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	createLinkTestTodos(t, d, "task")
	store := d.TaskLinks()
	at := time.Now().UTC()
	link := TaskLinkRow{ID: "link", TaskID: "task", Kind: "artifact", ExternalRef: "result", CreatedAt: at, UpdatedAt: at}
	link.Role = TaskLinkReference()
	if _, err := store.CreateLink(ctx, link); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "Delivery", "other"} {
		role := TaskLinkRole{name: name}
		invalid := link
		invalid.Role = role
		if _, err := store.CreateLink(ctx, invalid); !errors.Is(err, ErrInvalidTaskLinkRole) {
			t.Errorf("create with role %q: %v", name, err)
		}
		if _, err := store.UpdateLink(ctx, link.TaskID, link.ID, invalid.TaskLinkAttributes, at); !errors.Is(err, ErrInvalidTaskLinkRole) {
			t.Errorf("update with role %q: %v", name, err)
		}
		if _, err := store.ListForTask(ctx, link.TaskID, &role); !errors.Is(err, ErrInvalidTaskLinkRole) {
			t.Errorf("list by task with role %q: %v", name, err)
		}
		if _, err := store.ListForExternalRef(ctx, link.Kind, link.ExternalRef, &role); !errors.Is(err, ErrInvalidTaskLinkRole) {
			t.Errorf("list by external reference with role %q: %v", name, err)
		}
	}
	got, err := store.GetLink(ctx, link.ID)
	if err != nil || got.Role != TaskLinkReference() {
		t.Fatalf("role after rejected writes = %q, err = %v", got.Role.name, err)
	}
}

func TestTaskLinkStoreUsesCallerTransaction(t *testing.T) {
	d := openStrictSingleConnDB(t, ManagerSet)
	ctx := t.Context()
	at := time.Now().UTC()
	abort := errors.New("abort link transaction")
	err := d.TransactionContext(ctx, func(ctx context.Context, tx pgx.Tx) error {
		if err := CreateTodoTx(ctx, tx, TodoRow{ID: "task", Title: "Task", CreatedAt: at, UpdatedAt: at}); err != nil {
			return err
		}
		store := TaskLinksTx(tx)
		link := TaskLinkRow{ID: "link", TaskID: "task", Kind: "artifact", ExternalRef: "result", CreatedAt: at, UpdatedAt: at}
		link.Role = TaskLinkReference()
		if _, err := store.CreateLink(ctx, link); err != nil {
			return err
		}
		links, err := store.ListForTask(ctx, link.TaskID, nil)
		if err != nil {
			return err
		}
		if len(links) != 1 || links[0].ID != link.ID {
			return fmt.Errorf("links inside transaction = %+v", links)
		}
		return abort
	})
	if !errors.Is(err, abort) {
		t.Fatalf("transaction error = %v, want %v", err, abort)
	}
	if _, err := d.TaskLinks().GetLink(ctx, "link"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("link after rollback: %v", err)
	}
	if _, err := d.GetTodo(ctx, "task"); !errors.Is(err, ErrTodoNotFound) {
		t.Fatalf("task after rollback: %v", err)
	}
}

func createLinkTestTodos(t *testing.T, d *DB, ids ...string) {
	t.Helper()
	at := time.Now().UTC()
	for _, id := range ids {
		if err := d.CreateTodo(t.Context(), TodoRow{ID: id, Title: "Task", CreatedAt: at, UpdatedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
}

func requireTaskLinkRow(t *testing.T, got TaskLinkRow, err error, want TaskLinkRow) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	got.CreatedAt, got.UpdatedAt = got.CreatedAt.UTC(), got.UpdatedAt.UTC()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("link = %+v, want %+v", got, want)
	}
}

func requireTaskLinkIDs(t *testing.T, links []TaskLinkRow, err error, want ...string) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, link := range links {
		ids = append(ids, link.ID)
	}
	if !slices.Equal(ids, want) {
		t.Fatalf("link IDs = %v, want %v", ids, want)
	}
}

func TestTaskLinkLifecycleGovernance(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	createLinkTestTodos(t, d, "task-a", "task-b")
	store := d.TaskLinks()
	t0 := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	meta := json.RawMessage(`{"inbox_item_id":"item-1","source":"lark","linked_by":"judge"}`)
	makeRow := func(taskID, id, state, source, conf string, at time.Time) TaskLinkRow {
		return TaskLinkRow{
			ID: id, TaskID: taskID, Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + "item-1",
			TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), Label: "Inbox item", MetaJSON: meta},
			State:              state, SourceKind: source, Confidence: conf, CreatedAt: at, UpdatedAt: at,
		}
	}

	// 1. Automatic judge creates a suggested row.
	out, err := store.UpsertGovernedInboxTaskLink(ctx, makeRow("task-a", "link-a", TaskLinkStateSuggested, TaskLinkSourceJudge, TaskLinkConfidenceHigh, t0), false)
	if err != nil || !out.Applied || out.Row.State != TaskLinkStateSuggested || out.Row.SourceKind != TaskLinkSourceJudge || out.Row.Confidence != TaskLinkConfidenceHigh || out.Row.RejectedAt != nil {
		t.Fatalf("judge insert: %+v, err=%v", out, err)
	}

	// 2. Confirm promotes suggested -> confirmed and preserves judge provenance.
	t1 := t0.Add(time.Minute)
	confirmed, err := store.ConfirmInboxTaskLink(ctx, "task-a", "link-a", "item-1", nil, true, t1)
	if err != nil || confirmed.State != TaskLinkStateConfirmed || confirmed.SourceKind != TaskLinkSourceJudge || confirmed.Confidence != TaskLinkConfidenceHigh || confirmed.RejectedAt != nil {
		t.Fatalf("confirm suggested: %+v, err=%v", confirmed, err)
	}

	// 3. Subsequent judge run must NEVER downgrade confirmed -> suggested.
	t2 := t1.Add(time.Minute)
	out, err = store.UpsertGovernedInboxTaskLink(ctx, makeRow("task-a", "link-a", TaskLinkStateSuggested, TaskLinkSourceJudge, TaskLinkConfidenceLow, t2), false)
	if err != nil || out.Applied || !out.PreservedConfirmed || out.Row.State != TaskLinkStateConfirmed {
		t.Fatalf("judge downgraded confirmed: %+v, err=%v", out, err)
	}

	// 4. Reject writes tombstone with rejected_at, hides from ListForTask, and remains visible in GetLink & InboxTodoLinks.
	t3 := t2.Add(time.Minute)
	rej, err := store.RejectInboxTaskLink(ctx, "task-a", "link-a", "item-1", t3)
	if err != nil || rej.State != TaskLinkStateRejected || rej.RejectedAt == nil || !rej.RejectedAt.UTC().Equal(t3) {
		t.Fatalf("reject link: %+v, err=%v", rej, err)
	}
	if active, err := store.ListForTask(ctx, "task-a", nil); err != nil || len(active) != 0 {
		t.Fatalf("rejected link leaked into ListForTask: %+v, err=%v", active, err)
	}
	got, err := store.GetLink(ctx, "link-a")
	if err != nil || got.State != TaskLinkStateRejected || got.RejectedAt == nil {
		t.Fatalf("GetLink tombstone: %+v, err=%v", got, err)
	}
	inboxRows, err := d.InboxTodoLinks(ctx, []string{"item-1"})
	if err != nil || len(inboxRows) != 1 || inboxRows[0].State != TaskLinkStateRejected || inboxRows[0].RejectedAt == nil {
		t.Fatalf("InboxTodoLinks tombstone: %+v, err=%v", inboxRows, err)
	}

	// 5. All automatic writers (judge, url, forward) must be blocked by the tombstone.
	t4 := t3.Add(time.Minute)
	for _, tc := range []struct{ state, source string }{
		{TaskLinkStateSuggested, TaskLinkSourceJudge},
		{TaskLinkStateConfirmed, TaskLinkSourceURL},
		{TaskLinkStateConfirmed, TaskLinkSourceForward},
	} {
		out, err = store.UpsertGovernedInboxTaskLink(ctx, makeRow("task-a", "link-a", tc.state, tc.source, "", t4), false)
		if err != nil || out.Applied || !out.BlockedByTombstone || out.Row.State != TaskLinkStateRejected {
			t.Fatalf("automatic %s resurrected tombstone: %+v, err=%v", tc.source, out, err)
		}
	}

	// 6. Explicit confirm revives tombstone -> confirmed and clears rejected_at.
	t5 := t4.Add(time.Minute)
	revived, err := store.ConfirmInboxTaskLink(ctx, "task-a", "link-a", "item-1", nil, true, t5)
	if err != nil || revived.State != TaskLinkStateConfirmed || revived.RejectedAt != nil {
		t.Fatalf("explicit confirm did not revive tombstone: %+v, err=%v", revived, err)
	}
	if active, err := store.ListForTask(ctx, "task-a", nil); err != nil || len(active) != 1 || active[0].ID != "link-a" {
		t.Fatalf("revived link missing from ListForTask: %+v, err=%v", active, err)
	}

	// 7. Reject when no task_links row exists yet (e.g. legacy backlink/Agent.TodoID) inserts a canonical tombstone.
	t6 := t5.Add(time.Minute)
	legacyRej, err := store.RejectInboxTaskLink(ctx, "task-b", "link-b-ghost", "item-ghost", t6)
	if err != nil || legacyRej.State != TaskLinkStateRejected || legacyRej.RejectedAt == nil || legacyRej.TaskID != "task-b" {
		t.Fatalf("reject without existing row: %+v, err=%v", legacyRej, err)
	}
	// Repeat reject is idempotent and keeps original rejected_at.
	t7 := t6.Add(time.Minute)
	againRej, err := store.RejectInboxTaskLink(ctx, "task-b", "link-b-ghost", "item-ghost", t7)
	if err != nil || againRej.RejectedAt == nil || !againRej.RejectedAt.UTC().Equal(t6) {
		t.Fatalf("repeat reject mutated rejected_at: %+v, err=%v", againRej, err)
	}
}

func TestTaskLinkRebindAtomicAndRollback(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	createLinkTestTodos(t, d, "task-a", "task-b")
	store := d.TaskLinks()
	t0 := time.Date(2026, 12, 5, 11, 0, 0, 0, time.UTC)
	meta := json.RawMessage(`{"inbox_item_id":"item-rebind","source":"github","linked_by":"manual"}`)

	// Seed confirmed link on task-a.
	_, err := store.SaveInboxTaskLink(ctx, TaskLinkRow{
		ID: "link-a", TaskID: "task-a", Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + "item-rebind",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: meta},
		State:              TaskLinkStateConfirmed, SourceKind: TaskLinkSourceManual, CreatedAt: t0, UpdatedAt: t0,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Rebind to self is refused without self-tombstoning.
	t1 := t0.Add(time.Minute)
	_, err = store.RebindInboxTaskLink(ctx, "task-a", "link-a", TaskLinkRow{
		ID: "link-a", TaskID: "task-a", Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + "item-rebind",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: meta},
	}, "item-rebind", true, t1)
	if !errors.Is(err, ErrRebindSameTask) {
		t.Fatalf("rebind to same task: err=%v, want ErrRebindSameTask", err)
	}
	if cur, err := store.GetLink(ctx, "link-a"); err != nil || cur.State != TaskLinkStateConfirmed {
		t.Fatalf("same-task rebind altered link: %+v, err=%v", cur, err)
	}

	// 2. Rebind to a nonexistent target task rolls back the old task's tombstone atomically.
	_, err = store.RebindInboxTaskLink(ctx, "task-a", "link-a", TaskLinkRow{
		ID: "link-missing", TaskID: "task-does-not-exist", Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + "item-rebind",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: meta},
	}, "item-rebind", true, t1)
	if err == nil {
		t.Fatal("rebind to nonexistent task succeeded")
	}
	if cur, err := store.GetLink(ctx, "link-a"); err != nil || cur.State != TaskLinkStateConfirmed || cur.RejectedAt != nil {
		t.Fatalf("failed rebind did not roll back old task rejection: %+v, err=%v", cur, err)
	}

	// 3. Valid rebind tombstones task-a and confirms task-b atomically.
	t2 := t1.Add(time.Minute)
	rebound, err := store.RebindInboxTaskLink(ctx, "task-a", "link-a", TaskLinkRow{
		ID: "link-b", TaskID: "task-b", Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + "item-rebind",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: meta},
	}, "item-rebind", true, t2)
	if err != nil || rebound.TaskID != "task-b" || rebound.State != TaskLinkStateConfirmed || rebound.RejectedAt != nil {
		t.Fatalf("rebind result: %+v, err=%v", rebound, err)
	}
	oldRow, err := store.GetLink(ctx, "link-a")
	if err != nil || oldRow.State != TaskLinkStateRejected || oldRow.RejectedAt == nil {
		t.Fatalf("old task not tombstoned after rebind: %+v, err=%v", oldRow, err)
	}

	// 4. Rebind with empty oldTaskID degrades cleanly to pure confirmed upsert.
	t3 := t2.Add(time.Minute)
	freshMeta := json.RawMessage(`{"inbox_item_id":"item-fresh","source":"mail","linked_by":"manual"}`)
	pure, err := store.RebindInboxTaskLink(ctx, "", "", TaskLinkRow{
		ID: "link-b-fresh", TaskID: "task-b", Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + "item-fresh",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: freshMeta},
	}, "item-fresh", true, t3)
	if err != nil || pure.State != TaskLinkStateConfirmed || pure.RejectedAt != nil {
		t.Fatalf("empty-old rebind: %+v, err=%v", pure, err)
	}

	// 5. Rebind when oldTaskID was already deleted from todos skips the missing tombstone (no 23503 FK error) and confirms newLink.
	t4 := t3.Add(time.Minute)
	createLinkTestTodos(t, d, "task-deleted")
	if _, err := d.pool.Exec(ctx, `DELETE FROM todos WHERE id = $1`, "task-deleted"); err != nil {
		t.Fatal(err)
	}
	deletedMeta := json.RawMessage(`{"inbox_item_id":"item-orphan","source":"lark","linked_by":"manual"}`)
	fromDeleted, err := store.RebindInboxTaskLink(ctx, "task-deleted", "link-deleted", TaskLinkRow{
		ID: "link-b-orphan", TaskID: "task-b", Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + "item-orphan",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: deletedMeta},
	}, "item-orphan", true, t4)
	if err != nil || fromDeleted.TaskID != "task-b" || fromDeleted.State != TaskLinkStateConfirmed || fromDeleted.RejectedAt != nil {
		t.Fatalf("rebind from deleted source task: %+v, err=%v", fromDeleted, err)
	}
}

func TestTaskLinkCanonicalConflictsLegacyRowsIsolationAndConcurrency(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	createLinkTestTodos(t, d, "task-a", "task-b")
	store := d.TaskLinks()
	t0 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	// 1. Non-canonical row with same (task_id, kind, external_ref) must not trigger 23505 on auto or explicit upsert.
	dupMeta := json.RawMessage(`{"inbox_item_id":"item-dup","source":"github","linked_by":"judge"}`)
	if _, err := store.CreateLink(ctx, TaskLinkRow{
		ID: "legacy-noncanon-1", TaskID: "task-a", Kind: "pull_request", ExternalRef: TaskLinkInboxRefPrefix + "item-dup",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: dupMeta},
		State:              TaskLinkStateSuggested, SourceKind: TaskLinkSourceJudge, Confidence: TaskLinkConfidenceMedium, CreatedAt: t0, UpdatedAt: t0,
	}); err != nil {
		t.Fatal(err)
	}
	autoOut, err := store.UpsertGovernedInboxTaskLink(ctx, TaskLinkRow{
		ID: "canon-dup-id", TaskID: "task-a", Kind: "pull_request", ExternalRef: TaskLinkInboxRefPrefix + "item-dup",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: dupMeta},
		State:              TaskLinkStateSuggested, SourceKind: TaskLinkSourceJudge, Confidence: TaskLinkConfidenceHigh, CreatedAt: t0.Add(time.Second), UpdatedAt: t0.Add(time.Second),
	}, false)
	if err != nil || !autoOut.Applied || autoOut.Row.ID != "canon-dup-id" || autoOut.Row.State != TaskLinkStateSuggested {
		t.Fatalf("auto upsert replacing non-canonical suggested row: %+v, err=%v", autoOut, err)
	}
	// Create a second non-canonical row on another kind, then verify explicit confirm prunes ALL redundant rows.
	if _, err := store.CreateLink(ctx, TaskLinkRow{
		ID: "legacy-noncanon-2", TaskID: "task-a", Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + "item-dup",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: dupMeta},
		State:              TaskLinkStateSuggested, SourceKind: TaskLinkSourceJudge, CreatedAt: t0, UpdatedAt: t0,
	}); err != nil {
		t.Fatal(err)
	}
	// RestoreRejectedInboxTaskLink must NOT silently promote suggested rows.
	if _, err := store.RestoreRejectedInboxTaskLink(ctx, "task-a", "canon-dup-id", "item-dup", t0.Add(2*time.Second)); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("RestoreRejectedInboxTaskLink promoted suggested link: err=%v", err)
	}
	confRow, err := store.ConfirmInboxTaskLink(ctx, "task-a", "canon-dup-id", "item-dup", nil, true, t0.Add(3*time.Second))
	if err != nil || confRow.ID != "canon-dup-id" || confRow.State != TaskLinkStateConfirmed {
		t.Fatalf("confirm with duplicate non-canonical rows: %+v, err=%v", confRow, err)
	}
	if active, err := store.ListForTask(ctx, "task-a", nil); err != nil || len(active) != 1 || active[0].ID != "canon-dup-id" {
		t.Fatalf("confirm left duplicate rows behind: %+v, err=%v", active, err)
	}

	// 2. Historical row missing meta_json.inbox_item_id but matching external_ref='inbox:<id>' is cleanly rejected (no 23505) and backfilled.
	if _, err := store.CreateLink(ctx, TaskLinkRow{
		ID: "legacy-no-meta", TaskID: "task-a", Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + "item-hist",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: json.RawMessage(`{}`)},
		State:              TaskLinkStateConfirmed, SourceKind: TaskLinkSourceManual, CreatedAt: t0, UpdatedAt: t0,
	}); err != nil {
		t.Fatal(err)
	}
	histRej, err := store.RejectInboxTaskLink(ctx, "task-a", "canon-hist-id", "item-hist", t0.Add(4*time.Second))
	if err != nil || histRej.ID != "legacy-no-meta" || histRej.State != TaskLinkStateRejected || histRej.RejectedAt == nil {
		t.Fatalf("reject historical row without meta_json.inbox_item_id: %+v, err=%v", histRej, err)
	}
	if inboxItemIDFromTaskLink(histRej) != "item-hist" {
		t.Fatalf("reject did not backfill meta_json.inbox_item_id: %s", histRej.MetaJSON)
	}
	if restored, err := store.RestoreRejectedInboxTaskLink(ctx, "task-a", "canon-hist-id", "item-hist", t0.Add(5*time.Second)); err != nil || restored.State != TaskLinkStateConfirmed || restored.RejectedAt != nil {
		t.Fatalf("RestoreRejectedInboxTaskLink failed on rejected row: %+v, err=%v", restored, err)
	}

	// 3. Cross-task linkID isolation: task-b operations passing task-a's linkID must not read or mutate task-a's row.
	if _, found, err := store.GetInboxTaskLinkState(ctx, "task-b", "canon-dup-id", "item-other"); err != nil || found {
		t.Fatalf("cross-task GetInboxTaskLinkState leaked task-a row: found=%t err=%v", found, err)
	}
	if _, err := store.ConfirmInboxTaskLink(ctx, "task-b", "canon-dup-id", "item-other", nil, true, t0.Add(6*time.Second)); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("cross-task ConfirmInboxTaskLink touched task-a row: err=%v", err)
	}
	if cur, err := store.GetLink(ctx, "canon-dup-id"); err != nil || cur.TaskID != "task-a" || cur.State != TaskLinkStateConfirmed {
		t.Fatalf("task-a row altered by cross-task call: %+v, err=%v", cur, err)
	}

	// 4. Concurrent judge/confirm/reject race on the same (task, inbox_item) pair produces zero 23505/deadlock errors and valid invariants.
	for i := range 8 {
		itemID := fmt.Sprintf("item-race-%d", i)
		canonID := fmt.Sprintf("link-race-%d", i)
		raceMeta := json.RawMessage(fmt.Sprintf(`{"inbox_item_id":%q,"source":"lark","linked_by":"judge"}`, itemID))
		var wg sync.WaitGroup
		errs := make(chan error, 3)
		wg.Add(3)
		go func() {
			defer wg.Done()
			_, err := store.UpsertGovernedInboxTaskLink(ctx, TaskLinkRow{
				ID: canonID, TaskID: "task-b", Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + itemID,
				TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: raceMeta},
				State:              TaskLinkStateSuggested, SourceKind: TaskLinkSourceJudge, Confidence: TaskLinkConfidenceHigh, CreatedAt: t0, UpdatedAt: t0,
			}, false)
			if err != nil {
				errs <- fmt.Errorf("judge: %w", err)
			}
		}()
		go func() {
			defer wg.Done()
			_, err := store.UpsertGovernedInboxTaskLink(ctx, TaskLinkRow{
				ID: canonID, TaskID: "task-b", Kind: "pull_request", ExternalRef: TaskLinkInboxRefPrefix + itemID,
				TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: raceMeta},
				State:              TaskLinkStateConfirmed, SourceKind: TaskLinkSourceManual, CreatedAt: t0, UpdatedAt: t0,
			}, true)
			if err != nil {
				errs <- fmt.Errorf("confirm: %w", err)
			}
		}()
		go func() {
			defer wg.Done()
			_, err := store.RejectInboxTaskLink(ctx, "task-b", canonID, itemID, t0.Add(time.Second))
			if err != nil {
				errs <- fmt.Errorf("reject: %w", err)
			}
		}()
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("concurrent iteration %d failed: %v", i, err)
		}
		finalRow, found, err := store.GetInboxTaskLinkState(ctx, "task-b", canonID, itemID)
		if err != nil || !found {
			t.Fatalf("race iteration %d final state: found=%t err=%v", i, found, err)
		}
		if (finalRow.State == TaskLinkStateRejected) != (finalRow.RejectedAt != nil) {
			t.Fatalf("race iteration %d invariant violated: %+v", i, finalRow)
		}
	}
}

func TestTaskLinkNonOwnerTombstoneProtectionAndSingleTxConfirm(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	createLinkTestTodos(t, d, "task-old", "task-rej", "task-fresh")
	store := d.TaskLinks()
	t0 := time.Date(2026, 12, 5, 13, 0, 0, 0, time.UTC)

	// Seed a confirmed link on task-old and a human-rejected tombstone on task-rej for the same inbox item.
	meta := json.RawMessage(`{"inbox_item_id":"item-guard","source":"lark","linked_by":"manual"}`)
	if _, err := store.SaveInboxTaskLink(ctx, TaskLinkRow{
		ID: "link-old", TaskID: "task-old", Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + "item-guard",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: meta},
		State:              TaskLinkStateConfirmed, SourceKind: TaskLinkSourceManual, CreatedAt: t0, UpdatedAt: t0,
	}); err != nil {
		t.Fatal(err)
	}
	rejRow, err := store.RejectInboxTaskLink(ctx, "task-rej", "link-rej", "item-guard", t0)
	if err != nil || rejRow.State != TaskLinkStateRejected || rejRow.RejectedAt == nil {
		t.Fatalf("seed tombstone: %+v, err=%v", rejRow, err)
	}

	// 1. Non-owner confirm (allowRevive=false) against rejected tombstone fails closed with ErrTaskLinkTombstoned,
	//    even when a fallback row is supplied in the same call.
	fallbackRej := TaskLinkRow{
		ID: "link-rej", TaskID: "task-rej", Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + "item-guard",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: json.RawMessage(`{"inbox_item_id":"item-guard","source":"lark","linked_by":"judge"}`)},
		SourceKind:         TaskLinkSourceJudge, CreatedAt: t0.Add(time.Minute), UpdatedAt: t0.Add(time.Minute),
	}
	if _, err := store.ConfirmInboxTaskLink(ctx, "task-rej", "link-rej", "item-guard", &fallbackRej, false, t0.Add(time.Minute)); !errors.Is(err, ErrTaskLinkTombstoned) {
		t.Fatalf("non-owner confirm on tombstone: err=%v, want ErrTaskLinkTombstoned", err)
	}
	if cur, err := store.GetLink(ctx, "link-rej"); err != nil || cur.State != TaskLinkStateRejected || cur.RejectedAt == nil {
		t.Fatalf("tombstone mutated after refused non-owner confirm: %+v, err=%v", cur, err)
	}

	// 2. Mixed legacy duplicate rows (one suggested + one rejected) also fail closed when allowRevive=false without pruning.
	if _, err := store.CreateLink(ctx, TaskLinkRow{
		ID: "link-rej-dup-sugg", TaskID: "task-rej", Kind: "pull_request", ExternalRef: TaskLinkInboxRefPrefix + "item-guard",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: meta},
		State:              TaskLinkStateSuggested, SourceKind: TaskLinkSourceJudge, Confidence: TaskLinkConfidenceHigh, CreatedAt: t0, UpdatedAt: t0,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConfirmInboxTaskLink(ctx, "task-rej", "link-rej-dup-sugg", "item-guard", nil, false, t0.Add(2*time.Minute)); !errors.Is(err, ErrTaskLinkTombstoned) {
		t.Fatalf("non-owner confirm on mixed suggested+rejected rows: err=%v, want ErrTaskLinkTombstoned", err)
	}
	if cur, err := store.GetLink(ctx, "link-rej"); err != nil || cur.State != TaskLinkStateRejected {
		t.Fatalf("tombstone pruned or altered on mixed non-owner confirm: %+v, err=%v", cur, err)
	}

	// 3. Non-owner rebind (allowRevive=false) from task-old onto tombstoned task-rej fails closed BEFORE mutating task-old.
	_, err = store.RebindInboxTaskLink(ctx, "task-old", "link-old", TaskLinkRow{
		ID: "link-rej", TaskID: "task-rej", Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + "item-guard",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: json.RawMessage(`{"inbox_item_id":"item-guard","source":"lark","linked_by":"judge"}`)},
		SourceKind:         TaskLinkSourceJudge,
	}, "item-guard", false, t0.Add(3*time.Minute))
	if !errors.Is(err, ErrTaskLinkTombstoned) {
		t.Fatalf("non-owner rebind onto tombstone: err=%v, want ErrTaskLinkTombstoned", err)
	}
	// Assert ZERO side effects on both task-old (still confirmed!) and task-rej (still rejected!).
	oldAfter, err := store.GetLink(ctx, "link-old")
	if err != nil || oldAfter.State != TaskLinkStateConfirmed || oldAfter.RejectedAt != nil {
		t.Fatalf("failed non-owner rebind mutated task-old: %+v, err=%v", oldAfter, err)
	}
	rejAfter, err := store.GetLink(ctx, "link-rej")
	if err != nil || rejAfter.State != TaskLinkStateRejected || rejAfter.RejectedAt == nil {
		t.Fatalf("failed non-owner rebind mutated task-rej: %+v, err=%v", rejAfter, err)
	}

	// 4. Single-tx confirm with fallback creates a new confirmed row under the pair advisory lock when no row exists yet.
	freshFallback := TaskLinkRow{
		ID: "link-fresh", TaskID: "task-fresh", Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + "item-guard",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: json.RawMessage(`{"inbox_item_id":"item-guard","source":"lark","linked_by":"judge"}`)},
		SourceKind:         TaskLinkSourceJudge, CreatedAt: t0.Add(4 * time.Minute), UpdatedAt: t0.Add(4 * time.Minute),
	}
	created, err := store.ConfirmInboxTaskLink(ctx, "task-fresh", "link-fresh", "item-guard", &freshFallback, false, t0.Add(4*time.Minute))
	if err != nil || created.State != TaskLinkStateConfirmed || created.SourceKind != TaskLinkSourceJudge || created.RejectedAt != nil {
		t.Fatalf("single-tx fallback confirm: %+v, err=%v", created, err)
	}

	// 5. Non-owner rebind onto an already-confirmed manual target preserves existing manual provenance (no downgrade to judge).
	reboundManual, err := store.RebindInboxTaskLink(ctx, "task-fresh", "link-fresh", TaskLinkRow{
		ID: "link-old", TaskID: "task-old", Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + "item-guard",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: json.RawMessage(`{"inbox_item_id":"item-guard","source":"lark","linked_by":"judge"}`)},
		SourceKind:         TaskLinkSourceJudge,
	}, "item-guard", false, t0.Add(5*time.Minute))
	if err != nil || reboundManual.State != TaskLinkStateConfirmed || reboundManual.SourceKind != TaskLinkSourceManual {
		t.Fatalf("non-owner rebind onto confirmed manual link downgraded provenance: %+v, err=%v", reboundManual, err)
	}
	freshTomb, err := store.GetLink(ctx, "link-fresh")
	if err != nil || freshTomb.State != TaskLinkStateRejected || freshTomb.RejectedAt == nil {
		t.Fatalf("non-owner rebind did not tombstone source task-fresh: %+v, err=%v", freshTomb, err)
	}

	// 6. Owner confirm (allowRevive=true) still explicitly revives task-rej and prunes duplicate rows.
	revived, err := store.ConfirmInboxTaskLink(ctx, "task-rej", "link-rej", "item-guard", nil, true, t0.Add(6*time.Minute))
	if err != nil || revived.State != TaskLinkStateConfirmed || revived.RejectedAt != nil || revived.SourceKind != TaskLinkSourceManual {
		t.Fatalf("owner confirm failed to revive tombstone: %+v, err=%v", revived, err)
	}
	if active, err := store.ListForTask(ctx, "task-rej", nil); err != nil || len(active) != 1 || active[0].ID != revived.ID {
		t.Fatalf("owner revive left duplicate rows behind: %+v, err=%v", active, err)
	}
}

func TestListConfirmedInboxItemIDsForTask(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	createLinkTestTodos(t, d, "task-target", "task-other")
	store := d.TaskLinks()
	t0 := time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC)

	seed := func(row TaskLinkRow) {
		t.Helper()
		row.CreatedAt, row.UpdatedAt = t0, t0
		if _, err := store.CreateLink(ctx, row); err != nil {
			t.Fatalf("seed %s: %v", row.ID, err)
		}
	}

	// 1. Confirmed via meta_json.inbox_item_id (canonical) and non-inbox external_ref.
	seed(TaskLinkRow{
		ID: "l_1_meta", TaskID: "task-target", Kind: "pull_request", ExternalRef: "github:org/repo#10",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: json.RawMessage(`{"inbox_item_id":"item-meta"}`)},
		State:              TaskLinkStateConfirmed, SourceKind: TaskLinkSourceManual,
	})
	// 2. Historical confirmed row without meta_json.inbox_item_id, only external_ref='inbox:<id>'.
	seed(TaskLinkRow{
		ID: "l_2_ref", TaskID: "task-target", Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + "item-ref-only",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: json.RawMessage(`{}`)},
		State:              TaskLinkStateConfirmed, SourceKind: TaskLinkSourceManual,
	})
	// 3. Duplicate confirmed row for item-meta (different kind) must deduplicate cleanly.
	seed(TaskLinkRow{
		ID: "l_3_dup", TaskID: "task-target", Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + "item-meta",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: json.RawMessage(`{"inbox_item_id":"item-meta"}`)},
		State:              TaskLinkStateConfirmed, SourceKind: TaskLinkSourceURL,
	})
	// 4. Suggested row MUST be strictly excluded.
	seed(TaskLinkRow{
		ID: "l_4_sugg", TaskID: "task-target", Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + "item-suggested",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: json.RawMessage(`{"inbox_item_id":"item-suggested"}`)},
		State:              TaskLinkStateSuggested, SourceKind: TaskLinkSourceJudge, Confidence: TaskLinkConfidenceHigh,
	})
	// 5. Rejected tombstone row MUST be strictly excluded.
	seed(TaskLinkRow{
		ID: "l_5_rej", TaskID: "task-target", Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + "item-rejected",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: json.RawMessage(`{"inbox_item_id":"item-rejected"}`)},
		State:              TaskLinkStateRejected, SourceKind: TaskLinkSourceManual, RejectedAt: &t0,
	})
	// 6. Legacy coexisting confirmed + rejected rows for the same pair MUST fail closed (excluded).
	seed(TaskLinkRow{
		ID: "l_6a_mix_conf", TaskID: "task-target", Kind: "web", ExternalRef: "https://example.org/mixed",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: json.RawMessage(`{"inbox_item_id":"item-mixed"}`)},
		State:              TaskLinkStateConfirmed, SourceKind: TaskLinkSourceURL,
	})
	seed(TaskLinkRow{
		ID: "l_6b_mix_rej", TaskID: "task-target", Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + "item-mixed",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: json.RawMessage(`{"inbox_item_id":"item-mixed"}`)},
		State:              TaskLinkStateRejected, SourceKind: TaskLinkSourceManual, RejectedAt: &t0,
	})
	// 7. Whitespace-padded meta_json and legacy external_ref-only rejected tombstones MUST still match fail-closed.
	seed(TaskLinkRow{
		ID: "l_6c_pad_conf", TaskID: "task-target", Kind: "web", ExternalRef: "https://example.org/padded",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: json.RawMessage(`{"inbox_item_id":" item-padded "}`)},
		State:              TaskLinkStateConfirmed, SourceKind: TaskLinkSourceManual,
	})
	seed(TaskLinkRow{
		ID: "l_6d_pad_rej", TaskID: "task-target", Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + "item-padded",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: json.RawMessage(`{}`)},
		State:              TaskLinkStateRejected, SourceKind: TaskLinkSourceManual, RejectedAt: &t0,
	})
	// 8. Non-inbox link (artifact) and another task's confirmed link MUST be excluded.
	seed(TaskLinkRow{
		ID: "l_7_artifact", TaskID: "task-target", Kind: "artifact", ExternalRef: "report:1",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkDelivery(), MetaJSON: json.RawMessage(`{}`)},
		State:              TaskLinkStateConfirmed, SourceKind: TaskLinkSourceManual,
	})
	seed(TaskLinkRow{
		ID: "l_8_other", TaskID: "task-other", Kind: TaskLinkInboxItemKind, ExternalRef: TaskLinkInboxRefPrefix + "item-other-task",
		TaskLinkAttributes: TaskLinkAttributes{Role: TaskLinkContext(), MetaJSON: json.RawMessage(`{"inbox_item_id":"item-other-task"}`)},
		State:              TaskLinkStateConfirmed, SourceKind: TaskLinkSourceManual,
	})

	got, err := store.ListConfirmedInboxItemIDsForTask(ctx, "task-target")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"item-meta", "item-ref-only"}
	if !slices.Equal(got, want) {
		t.Fatalf("ListConfirmedInboxItemIDsForTask(task-target) = %v, want %v", got, want)
	}
	// InboxTodoLinks must also surface legacy external_ref='inbox:...' rows (confirmed and rejected tombstones).
	linksByItem, err := d.InboxTodoLinks(ctx, []string{"item-ref-only", "item-padded"})
	if err != nil {
		t.Fatal(err)
	}
	sawRefOnlyConfirmed, sawPaddedRejected := false, false
	for _, r := range linksByItem {
		if r.InboxItem == "item-ref-only" && r.Todo == "task-target" && r.State == TaskLinkStateConfirmed && !r.Backlink {
			sawRefOnlyConfirmed = true
		}
		if r.InboxItem == "item-padded" && r.Todo == "task-target" && r.State == TaskLinkStateRejected && !r.Backlink {
			sawPaddedRejected = true
		}
	}
	if !sawRefOnlyConfirmed || !sawPaddedRejected {
		t.Fatalf("InboxTodoLinks missing external_ref rows: refOnly=%t paddedRej=%t rows=%+v", sawRefOnlyConfirmed, sawPaddedRejected, linksByItem)
	}
	empty, err := store.ListConfirmedInboxItemIDsForTask(ctx, "")
	if err != nil || len(empty) != 0 {
		t.Fatalf("ListConfirmedInboxItemIDsForTask(\"\") = %v, err=%v", empty, err)
	}
}
