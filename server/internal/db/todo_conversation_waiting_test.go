package db

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestTodoConversationIDAndWaiting(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC)

	// 1:N: multiple open to-dos linked to one cross-direction conversation across distinct direction_ids.
	if err := d.CreateTodo(ctx, TodoRow{
		ID:             "todo_cw_1",
		Title:          "Alpha task",
		Origin:         "conv_origin_a",
		DirectionID:    "dir_alpha",
		ConversationID: "  conv_room_shared  ",
		WaitingKind:    WaitingKindOwnerDecision,
		WaitingOn:      "  Approve rollout plan (https://example.com/plan)  ",
		CreatedAt:      base,
		UpdatedAt:      base,
	}); err != nil {
		t.Fatalf("CreateTodo #1: %v", err)
	}
	if err := d.CreateTodo(ctx, TodoRow{
		ID:             "todo_cw_2",
		Title:          "Beta task",
		Origin:         "conv_origin_b",
		DirectionID:    "dir_beta",
		ConversationID: "conv_room_shared",
		WaitingKind:    WaitingKindExternal,
		WaitingOn:      "Vendor review of API quota increase",
		CreatedAt:      base.Add(time.Second),
		UpdatedAt:      base.Add(time.Second),
	}); err != nil {
		t.Fatalf("CreateTodo #2: %v", err)
	}
	if err := d.CreateTodo(ctx, TodoRow{
		ID:          "todo_cw_3",
		Title:       "Owner action with no waiting_on text",
		WaitingKind: WaitingKindOwnerAction,
		CreatedAt:   base.Add(2 * time.Second),
		UpdatedAt:   base.Add(2 * time.Second),
	}); err != nil {
		t.Fatalf("CreateTodo #3: %v", err)
	}
	if err := d.CreateTodo(ctx, TodoRow{
		ID:        "todo_cw_plain",
		Title:     "Plain default",
		CreatedAt: base.Add(3 * time.Second),
		UpdatedAt: base.Add(3 * time.Second),
	}); err != nil {
		t.Fatalf("CreateTodo plain: %v", err)
	}

	// Verify partial index exists.
	var indexCount int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM pg_indexes WHERE tablename = 'todos' AND indexname = 'todos_conversation_id_idx'`).Scan(&indexCount); err != nil {
		t.Fatalf("query pg_indexes: %v", err)
	}
	if indexCount != 1 {
		t.Fatalf("todos_conversation_id_idx count = %d, want 1", indexCount)
	}

	// Verify GetTodo & ListTodos preserve trimmed values and leave origin/direction untouched.
	got1, err := d.GetTodo(ctx, "todo_cw_1")
	if err != nil {
		t.Fatalf("GetTodo #1: %v", err)
	}
	if got1.ConversationID != "conv_room_shared" || got1.DirectionID != "dir_alpha" || got1.Origin != "conv_origin_a" ||
		got1.WaitingKind != WaitingKindOwnerDecision || got1.WaitingOn != "Approve rollout plan (https://example.com/plan)" {
		t.Fatalf("GetTodo #1 unexpected: %+v", got1)
	}
	rows, err := d.ListTodos(ctx)
	if err != nil {
		t.Fatalf("ListTodos: %v", err)
	}
	byID := map[string]TodoRow{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	if byID["todo_cw_1"].ConversationID != "conv_room_shared" || byID["todo_cw_2"].ConversationID != "conv_room_shared" ||
		byID["todo_cw_2"].DirectionID != "dir_beta" || byID["todo_cw_3"].WaitingKind != WaitingKindOwnerAction ||
		byID["todo_cw_plain"].ConversationID != "" || byID["todo_cw_plain"].WaitingKind != "" || byID["todo_cw_plain"].WaitingOn != "" {
		t.Fatalf("ListTodos unexpected: 1=%+v 2=%+v 3=%+v plain=%+v", byID["todo_cw_1"], byID["todo_cw_2"], byID["todo_cw_3"], byID["todo_cw_plain"])
	}

	// CreateTodo validation: invalid waiting_kind, waiting_on without waiting_kind, waiting_on > 500 runes.
	for _, badKind := range []string{"owner", "OWNER_DECISION", "external ", "agent"} {
		err := d.CreateTodo(ctx, TodoRow{
			ID:          "todo_bad_kind_" + badKind,
			Title:       "Bad kind",
			WaitingKind: badKind,
			CreatedAt:   base,
			UpdatedAt:   base,
		})
		if !errors.Is(err, ErrInvalidTodoWaitingKind) {
			t.Fatalf("CreateTodo(waiting_kind=%q): err=%v, want ErrInvalidTodoWaitingKind", badKind, err)
		}
	}
	if err := d.CreateTodo(ctx, TodoRow{
		ID:        "todo_bad_on_no_kind",
		Title:     "Orphan waiting_on",
		WaitingOn: "Someone",
		CreatedAt: base,
		UpdatedAt: base,
	}); !errors.Is(err, ErrTodoWaitingOnRequiresKind) {
		t.Fatalf("CreateTodo orphan waiting_on: err=%v, want ErrTodoWaitingOnRequiresKind", err)
	}
	ok500 := strings.Repeat("a", MaxTodoWaitingOnLen)
	if err := d.CreateTodo(ctx, TodoRow{
		ID:          "todo_cw_500",
		Title:       "Exact 500 runes",
		WaitingKind: WaitingKindExternal,
		WaitingOn:   ok500,
		CreatedAt:   base,
		UpdatedAt:   base,
	}); err != nil {
		t.Fatalf("CreateTodo 500 runes: %v", err)
	}
	tooLong := strings.Repeat("a", MaxTodoWaitingOnLen+1)
	if err := d.CreateTodo(ctx, TodoRow{
		ID:          "todo_cw_501",
		Title:       "Too long",
		WaitingKind: WaitingKindExternal,
		WaitingOn:   tooLong,
		CreatedAt:   base,
		UpdatedAt:   base,
	}); !errors.Is(err, ErrTodoWaitingOnTooLong) {
		t.Fatalf("CreateTodo 501 runes: err=%v, want ErrTodoWaitingOnTooLong", err)
	}

	// EditTodo without conversation/waiting leaves them untouched.
	newTitle := "Alpha task v2"
	if row, err := d.EditTodo(ctx, "todo_cw_1", TodoEdit{Title: &newTitle}, base.Add(time.Minute)); err != nil ||
		row.ConversationID != "conv_room_shared" || row.WaitingKind != WaitingKindOwnerDecision || row.WaitingOn != "Approve rollout plan (https://example.com/plan)" {
		t.Fatalf("EditTodo title only mutated fields: row=%+v err=%v", row, err)
	}

	// EditTodo updates waiting_on while keeping existing waiting_kind.
	updatedOn := "  Sign off on budget  "
	if row, err := d.EditTodo(ctx, "todo_cw_1", TodoEdit{WaitingOn: &updatedOn}, base.Add(2*time.Minute)); err != nil ||
		row.WaitingKind != WaitingKindOwnerDecision || row.WaitingOn != "Sign off on budget" {
		t.Fatalf("EditTodo waiting_on: row=%+v err=%v", row, err)
	}

	// EditTodo clearing waiting_kind to "" automatically clears waiting_on.
	empty := ""
	if row, err := d.EditTodo(ctx, "todo_cw_1", TodoEdit{WaitingKind: &empty}, base.Add(3*time.Minute)); err != nil ||
		row.WaitingKind != "" || row.WaitingOn != "" {
		t.Fatalf("EditTodo clear waiting_kind: row=%+v err=%v", row, err)
	}

	// EditTodo setting waiting_on when waiting_kind is empty fails cleanly without mutating row.
	orphanOn := "Nobody"
	if _, err := d.EditTodo(ctx, "todo_cw_1", TodoEdit{WaitingOn: &orphanOn}, base.Add(4*time.Minute)); !errors.Is(err, ErrTodoWaitingOnRequiresKind) {
		t.Fatalf("EditTodo orphan waiting_on: err=%v, want ErrTodoWaitingOnRequiresKind", err)
	}
	// EditTodo clearing waiting_kind while explicitly passing non-empty waiting_on fails cleanly.
	if _, err := d.EditTodo(ctx, "todo_cw_2", TodoEdit{WaitingKind: &empty, WaitingOn: &orphanOn}, base.Add(4*time.Minute)); !errors.Is(err, ErrTodoWaitingOnRequiresKind) {
		t.Fatalf("EditTodo conflicting clear+set: err=%v, want ErrTodoWaitingOnRequiresKind", err)
	}
	got2, err := d.GetTodo(ctx, "todo_cw_2")
	if err != nil || got2.WaitingKind != WaitingKindExternal || got2.WaitingOn != "Vendor review of API quota increase" {
		t.Fatalf("failed EditTodo mutated todo_cw_2: got=%+v err=%v", got2, err)
	}

	// EditTodo updates and clears conversation_id without touching origin or direction_id.
	otherConv := "  conv_room_other  "
	if row, err := d.EditTodo(ctx, "todo_cw_2", TodoEdit{ConversationID: &otherConv}, base.Add(5*time.Minute)); err != nil ||
		row.ConversationID != "conv_room_other" || row.Origin != "conv_origin_b" || row.DirectionID != "dir_beta" {
		t.Fatalf("EditTodo conversation_id: row=%+v err=%v", row, err)
	}
	if row, err := d.EditTodo(ctx, "todo_cw_2", TodoEdit{ConversationID: &empty}, base.Add(6*time.Minute)); err != nil ||
		row.ConversationID != "" || row.Origin != "conv_origin_b" || row.DirectionID != "dir_beta" {
		t.Fatalf("EditTodo clear conversation_id: row=%+v err=%v", row, err)
	}

	// Database CHECK constraints directly enforce closed enum, length limit, and waiting_on/waiting_kind consistency.
	if _, err := d.pool.Exec(ctx, `UPDATE todos SET waiting_kind = 'bogus' WHERE id = $1`, "todo_cw_plain"); err == nil {
		t.Fatalf("expected todos_waiting_kind_valid CHECK constraint to reject 'bogus'")
	}
	if _, err := d.pool.Exec(ctx, `UPDATE todos SET waiting_on = 'orphan' WHERE id = $1`, "todo_cw_plain"); err == nil {
		t.Fatalf("expected todos_waiting_on_valid CHECK constraint to reject orphan waiting_on")
	}
	if _, err := d.pool.Exec(ctx, `UPDATE todos SET waiting_kind = 'external', waiting_on = $2 WHERE id = $1`, "todo_cw_plain", tooLong); err == nil {
		t.Fatalf("expected todos_waiting_on_valid CHECK constraint to reject waiting_on > 500 chars")
	}
}

func TestTodoConversationWaitingMigrationUpgrade(t *testing.T) {
	ctx := context.Background()
	url := freshDatabase(t)

	// Migrate up to right before 20261202130700_todo_conversation_waiting.sql.
	before := buildOf(t, func(v int64) bool { return v < 20261202130700 }, nil)
	d, err := Attach(ctx, url, ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.migrateFrom(ctx, before); err != nil {
		t.Fatalf("migrate before conversation/waiting: %v", err)
	}

	// Insert a pre-existing legacy row before the columns exist.
	base := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	if _, err := d.pool.Exec(ctx, `INSERT INTO todos (id, title, notes, created_at, updated_at, origin, direction_id)
		VALUES ($1, $2, $3, $4, $4, $5, $6)`, "todo_pre_cw", "Legacy item", "keep me", base, "conv_legacy", "dir_legacy"); err != nil {
		t.Fatalf("insert legacy row: %v", err)
	}

	// Apply the remaining migrations including 20261202130700_todo_conversation_waiting.sql.
	if err := d.migrateFrom(ctx, withMigrations(t, nil)); err != nil {
		t.Fatalf("migrate with conversation/waiting: %v", err)
	}

	got, err := d.GetTodo(ctx, "todo_pre_cw")
	if err != nil {
		t.Fatalf("GetTodo legacy row after upgrade: %v", err)
	}
	if got.Title != "Legacy item" || got.Notes != "keep me" || got.Origin != "conv_legacy" || got.DirectionID != "dir_legacy" ||
		got.ConversationID != "" || got.WaitingKind != "" || got.WaitingOn != "" {
		t.Fatalf("legacy row after migration = %+v", got)
	}
}
