package db

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestMatterContractBackfill(t *testing.T) {
	ctx := t.Context()
	d, err := Attach(ctx, freshDatabase(t), ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	before := buildOf(t, func(v int64) bool { return v < 20261216020755 }, nil)
	if err := d.migrateFrom(ctx, before); err != nil {
		t.Fatal(err)
	}
	// Recreate the pre-migration population, including an unset legacy item type.
	_, err = d.pool.Exec(ctx, `INSERT INTO todos (id,title,item_type,origin,kind,part_of,due_at) VALUES
 ('personal','one','personal','chat','','',now()),
 ('legacy','two',NULL,'','','',now()),
 ('todo_ask_question','three','task','chat','','',now()),
 ('todo_od_a1','outside','task','chat','','',now()),
 ('concern','four','task','chat','concern','',now()),
 ('single','five','task','chat','','',now()),
 ('root','six',NULL,'chat','','',now()),
 ('step1','seven','task','chat','','root',now()),
 ('step2','eight','task','chat','','root',now());
 INSERT INTO todos (id,title,item_type,plan_id,due_at) VALUES ('planned','scheduled','task','plan',now());
 INSERT INTO task_briefs(id,brief) VALUES('brief','{}');
 INSERT INTO task_brief_todos(todo_id,brief_id) VALUES('root','brief');
 `)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.migrateFrom(ctx, migrations); err != nil {
		t.Fatal(err)
	}
	var total, singles, multi, plans int
	err = d.QueryRow(ctx, `SELECT count(*),
 count(*) FILTER(WHERE todo_id='single' AND self_contained AND owner_due_at IS NOT NULL),
 count(*) FILTER(WHERE todo_id='root' AND NOT self_contained AND owner_due_at IS NULL AND jsonb_array_length(slip_log)=1
   AND slip_log->0->>'source'='legacy_brief'),
 count(*) FILTER(WHERE todo_id='planned' AND owner_due_at IS NULL AND jsonb_array_length(slip_log)=1
   AND slip_log->0->>'source'='legacy_plan' AND (slip_log->0->>'observed_due_at')::timestamptz=(SELECT due_at FROM todos WHERE id='planned'))
 FROM matter_contracts`).Scan(&total, &singles, &multi, &plans)
	if err != nil || total != 3 || singles != 1 || multi != 1 || plans != 1 {
		t.Fatalf("backfill %d %d %d %d: %v", total, singles, multi, plans, err)
	}
}

func TestMatterContractLifecycleAndWriterEpoch(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Microsecond)
	create := func(id, parent string) {
		t.Helper()
		if err := d.CreateTodo(ctx, TodoRow{ID: id, Title: id, ItemType: ItemTypeTask, PartOf: parent, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	create("root", "")
	check := func(want string, single bool) {
		t.Helper()
		state, one, err := d.MatterContract(ctx, "root")
		if err != nil || state != want || one != single {
			t.Fatalf("root: %s %v %v", state, one, err)
		}
	}
	check("ok", true)
	create("step", "root")
	check("ok", false)
	if _, err := d.pool.Exec(ctx, "UPDATE matter_contracts SET self_contained=true WHERE todo_id='root'"); err != nil {
		t.Fatal(err)
	}
	if err := d.BindMatterSteps(ctx, "root"); err != nil {
		t.Fatal(err)
	}
	check("ok", false)
	if err := d.RegisterMatterHandoff(ctx, "step", "lead", "receiver"); err != nil {
		t.Fatal(err)
	}
	if err := d.AckMatterHandoff(ctx, "step", "other", now); !errors.Is(err, ErrTodoNotFound) {
		t.Fatalf("wrong recipient: %v", err)
	}
	if err := d.AckMatterHandoff(ctx, "step", "receiver", now); err != nil {
		t.Fatal(err)
	}
	done := true
	if _, err := d.EditTodo(ctx, "root", TodoEdit{Done: &done}, now); err != nil {
		t.Fatal(err)
	}
	check("closed", false)
	done = false
	if _, err := d.EditTodo(ctx, "root", TodoEdit{Done: &done}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	check("ok", false)
	lease, err := d.AcquireManagerWriterLease(ctx, "writer", time.Minute)
	if err != nil || lease == nil {
		t.Fatal(err)
	}
	d.SetWriterLease(lease)
	other := connectTestDB(t)
	fresh, err := other.TakeoverManagerWriterLease(ctx, "replacement", time.Minute)
	if err != nil || fresh == nil || fresh.Epoch <= lease.Epoch {
		t.Fatal(err)
	}
	if err := d.BindMatterSteps(ctx, "root"); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("stale contract repair: %v", err)
	}
	for _, scoped := range []bool{false, true} {
		create := func(tx pgx.Tx) error {
			return CreateTodoTx(ctx, tx, TodoRow{ID: "stale", Title: "Stale", ItemType: ItemTypeTask, CreatedAt: now, UpdatedAt: now})
		}
		if scoped {
			err = d.TransactionContext(ctx, func(ctx context.Context, tx pgx.Tx) error { return create(tx) })
		} else {
			err = d.Transaction(ctx, create)
		}
		if !errors.Is(err, ErrWriterLeaseLost) {
			t.Fatalf("caller-owned transaction escaped fencing: %v", err)
		}
		if _, err := other.GetTodo(ctx, "stale"); !errors.Is(err, ErrTodoNotFound) {
			t.Fatalf("stale task survived rollback: %v", err)
		}
	}
	if err := d.RegisterMatterHandoff(ctx, "step", "lead", "new"); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("stale transfer: %v", err)
	}
	if err := d.AckMatterHandoff(ctx, "step", "receiver", now); !errors.Is(err, ErrWriterLeaseLost) {
		t.Fatalf("stale receipt: %v", err)
	}
}

func TestMatterEditSignalsAndOutsideDecisions(t *testing.T) {
	d, ctx, now := open(t), t.Context(), time.Now().UTC()
	for _, id := range []string{"after", "wait", "todo_od_b2", "child"} {
		row := TodoRow{ID: id, Title: id, CreatedAt: now, UpdatedAt: now}
		switch id {
		case "todo_od_b2":
			row.Origin = "owner"
		case "child":
			row.PartOf = "todo_od_b2"
		}
		if err := d.CreateTodo(ctx, row); err != nil {
			t.Fatal(err)
		}
		if state, _, err := d.MatterContract(ctx, id); err != nil || state != "" {
			t.Fatalf("%s: %s %v", id, state, err)
		}
	}
	if err := d.BindMatterSteps(ctx, "todo_od_b2"); !errors.Is(err, ErrTodoStateConflict) {
		t.Fatal(err)
	}
	after, wait, on := []string{"child"}, WaitingKindExternal, "release"
	for id, e := range map[string]TodoEdit{"after": {After: &after}, "wait": {WaitingKind: &wait, WaitingOn: &on}} {
		if _, err := d.EditTodo(ctx, id, e, now.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if state, _, err := d.MatterContract(ctx, id); err != nil || state != "ok" {
			t.Fatalf("%s: %s %v", id, state, err)
		}
	}
}
