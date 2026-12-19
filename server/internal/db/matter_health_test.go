package db

import (
	"testing"
	"time"
)

func TestMatterJobHealth(t *testing.T) {
	d, ctx := open(t), t.Context()
	now := time.Now().UTC()
	for _, id := range []string{"root", "step", "closing"} {
		parent := "root"
		if id == "root" {
			parent = ""
		}
		if err := d.CreateTodo(ctx, TodoRow{ID: id, Title: id, PartOf: parent, ItemType: ItemTypeTask, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO todo_supervision(todo_id,supervisor) VALUES ('root','lead');
 INSERT INTO supervised_jobs(id,supervisor_id,todo_id,title,probe_kind,probe_target,dedup_key)
 VALUES ('job','lead','step','Sync','builtin','target','key')`); err != nil {
		t.Fatal(err)
	}
	seen := []string{"root", "step", "closing"}
	check := func(want string, complete bool) time.Time {
		t.Helper()
		if _, err := d.ReconcileMatters(ctx, seen, nil, complete, time.Now(), true); err != nil {
			t.Fatal(err)
		}
		rows, err := d.MatterHealth(ctx, now)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.Kind == "matter" && r.ID == "root" && r.State == want {
				return r.Since
			}
		}
		t.Fatalf("want %s: %+v", want, rows)
		return time.Time{}
	}
	check("ok", false)
	seen = seen[:2]
	check("ok", true)
	seen = append(seen, "closing")
	first := check("violation", true)
	if !check("violation", true).Equal(first) {
		t.Fatal("repeated incident")
	}
	for _, tc := range []struct {
		bind, observed, alert string
		enabled, shadow, live bool
	}{
		{"root", "running", "healthy", true, false, true},
		{"step", "resting", "healthy", true, false, true},
		{"step", "running", "stalled", true, false, false},
		{"step", "waiting_confirmation", "waiting_confirmation", true, false, false},
		{"step", "unavailable", "healthy", true, false, false},
		{"step", "paused", "healthy", true, false, false},
		{"root", "failed", "failed", true, false, false},
		{"root", "running", "healthy", true, true, false},
		{"root", "running", "healthy", false, false, false},
		{"root", "completed", "completed", true, false, false},
	} {
		if _, err := d.pool.Exec(ctx, `UPDATE supervised_jobs SET todo_id=$1,observed_state=$2,alert_state=$3,enabled=$4,shadow=$5 WHERE id='job'`, tc.bind, tc.observed, tc.alert, tc.enabled, tc.shadow); err != nil {
			t.Fatal(err)
		}
		ok, err := d.MatterJobContinues(ctx, "root", "closing")
		if err != nil || ok != tc.live {
			t.Fatalf("%+v: %v %v", tc, ok, err)
		}
		if tc.bind == "step" {
			if ok, err := d.MatterJobContinues(ctx, "root", "step"); ok || err != nil {
				t.Fatal(ok, err)
			}
		}
		if tc.live {
			check("ok", true)
		} else {
			check("violation", true)
		}
	}
}

func TestMatterContinuityThroughClosedSteps(t *testing.T) {
	d, ctx := open(t), t.Context()
	now := time.Now().UTC().Truncate(time.Microsecond)
	for _, n := range [][2]string{{"root", ""}, {"middle", "root"}, {"leaf", "middle"}} {
		if err := d.CreateTodo(ctx, TodoRow{ID: n[0], Title: n[0], PartOf: n[1], ItemType: ItemTypeTask, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := d.pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO todo_supervision(todo_id,supervisor) VALUES('root','lead');
 INSERT INTO supervised_jobs(id,supervisor_id,todo_id,title,probe_kind,probe_target,dedup_key,observed_state)
 VALUES ('job','lead','leaf','Sync','builtin','target','key','running')`)
	continues := func(want bool) {
		t.Helper()
		ok, err := d.MatterJobContinues(ctx, "root", "middle")
		if err != nil || ok != want {
			t.Fatal(ok, err)
		}
	}
	continues(true)
	exec("UPDATE todos SET done_at=$1 WHERE id='middle'", now)
	continues(true)
	seen := []string{"root", "leaf"}
	check := func(minutes int, live []string, complete, main bool, state string, emit bool) {
		t.Helper()
		at := now.Add(time.Duration(minutes) * time.Minute)
		changes, err := d.ReconcileMatters(ctx, seen, live, complete, at, main)
		if err != nil || len(changes) != 0 && !emit || emit && (len(changes) != 1 || changes[0].ID != "root" || changes[0].State != state || changes[0].Supervisor != "lead" || !changes[0].At.Equal(at)) {
			t.Fatalf("minute %d: %+v %v", minutes, changes, err)
		}
		if got, _, err := d.MatterContract(ctx, "root"); err != nil || got != state {
			t.Fatalf("minute %d: %q %v", minutes, got, err)
		}
	}
	check(0, nil, true, true, "ok", false)
	exec("UPDATE supervised_jobs SET todo_id='middle'")
	continues(false)
	check(1, []string{"leaf"}, true, true, "ok", false)
	check(2, []string{"middle"}, true, true, "violation", true)
	check(31, nil, true, true, "violation", false)
	check(32, nil, false, true, "violation", false)
	check(33, nil, true, false, "violation", false)
	check(34, nil, true, true, "escalated", true)
	check(35, nil, true, true, "escalated", false)
	check(36, []string{"leaf"}, true, true, "ok", false)
	check(37, nil, true, true, "violation", true)
}
