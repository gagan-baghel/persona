package db

import (
	"strings"
	"testing"
	"time"
)

func TestPromiseReceiptPrivacy(t *testing.T) {
	d, ctx := open(t), t.Context()
	scope, key := strings.Repeat("a", 64), strings.Repeat("b", 64)
	if _, err := d.pool.Exec(ctx, `INSERT INTO assistant_tracks(slug,title) VALUES ('private-test','Example');
 INSERT INTO assistant_supervisors(conversation_id,scope,space_slug) VALUES ('space-lead','space','private-test')`); err != nil {
		t.Fatal(err)
	}
	write := func(session, hash, label string) error {
		return d.ApplyPromiseReceipts(ctx, scope, session, map[string]string{hash: label}, nil)
	}
	if write("main", "short", "follow-up") == nil || write("main", key, "private text") == nil || write("main", key, strings.Repeat("x", 61)) == nil {
		t.Fatal("accepted unsafe receipt")
	}
	for range 2 {
		if err := write("space-lead", key, "weekly check"); err != nil {
			t.Fatal(err)
		}
	}
	n, ids, labels, err := d.PromiseReceipts(ctx, scope)
	if err != nil || n != 1 || len(ids) != 1 || ids[0] != key[:12] || labels[0] != "" {
		t.Fatal(n, ids, labels, err)
	}
	if err := d.ApplyPromiseReceipts(ctx, scope, "space-lead", nil, []string{key}); err != nil {
		t.Fatal(err)
	}
	if n, _, _, err := d.PromiseReceipts(ctx, scope); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}

func TestRetireOpenPlans(t *testing.T) {
	d, ctx := open(t), t.Context()
	now := time.Now().UTC()
	for _, tc := range []struct {
		id, session, task, state string
		days                     int
	}{
		{"continued", "main", `{"continues":"task"}`, "open", 18},
		{"child", "main", `{"parent":"task"}`, "open", 18},
		{"held", "main", `{"standing_hold_plan_id":"plan"}`, "open", 18},
		{"confirm", "main", `{"owner_step":"irreversible"}`, "open", 9},
		{"old", "main", "{}", "open", 15}, {"other", "other", "{}", "open", 9}, {"rotate", "main", "{}", "open", 9},
		{"fresh", "main", "{}", "open", 4}, {"bound", "main", `{"reuse_todo":"bound"}`, "open", 20},
		{"started", "main", "{}", "started", 22}, {"linked", "main", "{}", "open", 17},
	} {
		at := now.AddDate(0, 0, -tc.days)
		if err := d.CreateTaskPlan(ctx, TaskPlanRow{ID: tc.id, Conversation: tc.session, Tasks: []byte("[" + tc.task + "]"), State: tc.state, CreatedAt: at, UpdatedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.CreateTodo(ctx, TodoRow{ID: "related", Title: "Related", PlanID: "linked", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ scope, want string }{{"", "old"}, {"main", "rotate"}, {"main", ""}} {
		rows, err := d.RetireOpenPlans(ctx, tc.scope, now)
		if err != nil || tc.want == "" && len(rows) != 0 || tc.want != "" && (len(rows) != 1 || rows[0].ID != tc.want || rows[0].State != "dismissed") {
			t.Fatal(rows, err)
		}
	}

	events, err := d.WorkEventsBetween(ctx, now.Add(-time.Hour), now.Add(time.Hour), []string{"task_plan_withdrawn"})
	if err != nil || len(events) != 2 {
		t.Fatal(err, events)
	}
	for i, reason := range []string{"idle_retired", "rotation_retired"} {
		e := events[i]
		if e.Detail["reason"] != reason || e.SessionID != "main" || e.Detail["plan"] != []string{"old", "rotate"}[i] {
			t.Fatal(e)
		}
	}
}

func TestPromiseReceiptRetention(t *testing.T) {
	d, ctx := open(t), t.Context()
	scope, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	if _, err := d.pool.Exec(ctx, `INSERT INTO promise_receipts(scope_hash,fingerprint,pending,created_at)
 SELECT $1,lpad(n::text,12,'0')||repeat('a',52),1,now()-n*interval '1 minute' FROM generate_series(1,40) n
 UNION ALL SELECT $2,repeat('f',64),1,now()-interval '8 days'`, scope, other); err != nil {
		t.Fatal(err)
	}
	if n, _, _, err := d.PromiseReceipts(ctx, other); err != nil || n != 0 {
		t.Fatal("expired receipt shown", n, err)
	}
	if err := d.ApplyPromiseReceipts(ctx, scope, "main", map[string]string{strings.Repeat("f", 64): "follow-up"}, nil); err != nil {
		t.Fatal(err)
	}
	n, ids, _, err := d.PromiseReceipts(ctx, scope)
	if err != nil || n != 32 || len(ids) != 6 || ids[0] != "ffffffffffff" || ids[5] != "000000000005" {
		t.Fatal(n, ids, err)
	}
	if err := d.ExpirePromiseReceipts(ctx); err != nil {
		t.Fatal(err)
	}
	var remaining int
	if err := d.QueryRow(ctx, `SELECT count(*) FROM promise_receipts WHERE scope_hash=$1`, other).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatal(remaining, err)
	}
	if _, err := d.pool.Exec(ctx, `UPDATE promise_receipts SET created_at=now()-interval '7 days' WHERE scope_hash=$1`, scope); err != nil {
		t.Fatal(err)
	}
	if err := d.ApplyPromiseReceipts(ctx, scope, "main", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(ctx, `SELECT count(*) FROM promise_receipts WHERE scope_hash=$1`, scope).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatal(remaining, err)
	}
}

func TestPromiseMatchConsumesOneOnlyOnce(t *testing.T) {
	d, ctx := open(t), t.Context()
	scope, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	one, two := strings.Repeat("1", 64), strings.Repeat("2", 64)
	for _, s := range []string{scope, other} {
		if err := d.ApplyPromiseReceipts(ctx, s, "main", map[string]string{one: "daily check", two: "daily check"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	action := NewPromiseMatch(strings.Repeat("c", 64), []string{two}, []string{"daily check"})
	for range 2 {
		if err := d.ApplyPromiseReceipts(ctx, scope, "main", nil, nil, action); err != nil {
			t.Fatal(err)
		}
	}
	if n, ids, _, err := d.PromiseReceipts(ctx, scope); err != nil || n != 1 || ids[0] != one[:12] {
		t.Fatal(n, ids, err)
	}
	if n, _, _, err := d.PromiseReceipts(ctx, other); err != nil || n != 2 {
		t.Fatal(n, err)
	}
}
