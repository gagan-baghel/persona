package db

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestTodoStateMigrationUpgrade(t *testing.T) {
	d, err := Attach(t.Context(), freshDatabase(t), ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	before := buildOf(t, func(v int64) bool { return v < 20261129171134 }, nil)
	if err := d.migrateFrom(t.Context(), before); err != nil {
		t.Fatal(err)
	}

	at := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	if _, err := d.pool.Exec(t.Context(), `INSERT INTO todos (id, title, done_at, done_by, created_at, updated_at)
		VALUES ('legacy', 'Existing task', $1, $2, $1, $1)`, at, DoneByReview); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(t.Context(), `UPDATE todos SET seen_at = $2 WHERE id = $1`, "legacy", at); err != nil {
		t.Fatal(err)
	}
	// Run the upgrade first: the current putTodoSupervision writes resumed_at, added after this pinned 2026-11-29 schema (#32112).
	if err := d.migrateFrom(t.Context(), migrations); err != nil {
		t.Fatal(err)
	}
	if err := putTodoSupervision(t.Context(), d.pool, TodoSupervisionRow{
		TodoID: "legacy", State: "accepted", Supervisor: "assistant", UpdatedAt: at,
	}); err != nil {
		t.Fatal(err)
	}

	got := readTodoState(t, d, "legacy")
	if got.State != (TodoStateRecord{}) || !sameMoment(got.Legacy.DoneAt, &at) ||
		!sameMoment(got.Legacy.SeenAt, &at) || got.Legacy.DoneBy != DoneByReview || got.SupervisionState != "accepted" {
		t.Fatalf("upgrade changed the legacy task: %+v", got)
	}

	// Old manager inserts still omit every FSM column after the upgrade.
	if err := d.CreateTodo(t.Context(), TodoRow{ID: "new-legacy", Title: "Quick note", CreatedAt: at, UpdatedAt: at}); err != nil {
		t.Fatal(err)
	}
	if got := readTodoState(t, d, "new-legacy"); got.State != (TodoStateRecord{}) {
		t.Fatalf("old insert materialized an FSM state: %+v", got.State)
	}
}

func TestTodoStateDualWrite(t *testing.T) {
	d := open(t)
	at := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	later := at.Add(time.Hour)
	wake := later.UnixNano()
	canWait := false
	for _, tc := range []struct {
		name       string
		state      TodoStateRecord
		legacy     TodoStateLegacy
		supervised string
	}{
		{
			name:   "someday",
			state:  TodoStateRecord{Lifecycle: "someday", ExecutionState: "idle"},
			legacy: TodoStateLegacy{SomedayUntil: &later, UpdatedAt: at},
		},
		{
			name:   "delivered",
			state:  TodoStateRecord{Lifecycle: "delivered", ExecutionState: "idle"},
			legacy: TodoStateLegacy{DoneAt: &at, DoneBy: DoneByReview, DoneReason: "Reviewed the work", UpdatedAt: at},
		},
		{
			name:   "accepted",
			state:  TodoStateRecord{Lifecycle: "closed", CloseReason: "accepted", ExecutionState: "idle"},
			legacy: TodoStateLegacy{DoneAt: &at, DoneBy: DoneByReview, SeenAt: &later, UpdatedAt: later},
		},
		{
			name:   "cancelled",
			state:  TodoStateRecord{Lifecycle: "cancelled", ExecutionState: "idle"},
			legacy: TodoStateLegacy{DoneAt: &at, DoneBy: DoneByCancelled, UpdatedAt: at},
		},
		{
			name:   "failed start",
			state:  TodoStateRecord{Lifecycle: "open", ExecutionState: "start_failed", RunEpoch: 2},
			legacy: TodoStateLegacy{DoneAt: &at, StartError: "Launch failed", UpdatedAt: at},
		},
		{
			name:   "reopen",
			state:  TodoStateRecord{Lifecycle: "open", ExecutionState: "idle", ReopenEpoch: 1},
			legacy: TodoStateLegacy{ReopenedAt: &at, UpdatedAt: at},
		},
		{
			name:       "ask cannot wait",
			state:      TodoStateRecord{Lifecycle: "open", ExecutionState: "waiting_owner", AskID: "ask-1", CanWait: &canWait},
			legacy:     TodoStateLegacy{AutoSeenUndone: true, UpdatedAt: at},
			supervised: "needs_user",
		},
		{
			name:       "external wait",
			state:      TodoStateRecord{Lifecycle: "open", ExecutionState: "waiting_external", WaitSource: "pull_request", WaitReference: "example/repo#1", Wake: "at_time", WakeAt: &wake},
			legacy:     TodoStateLegacy{UpdatedAt: at},
			supervised: "parked",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := "dual-" + tc.name
			before := createTodoState(t, d, id, at)
			projection := TodoStateProjection{Todo: tc.legacy}
			if tc.supervised != "" {
				projection.Supervision = &TodoSupervisionRow{TodoID: id, State: tc.supervised, Supervisor: "assistant", UpdatedAt: at}
			}
			if err := d.WriteTodoState(t.Context(), before, tc.state, projection); err != nil {
				t.Fatal(err)
			}
			got := readTodoState(t, d, id)
			if !reflect.DeepEqual(got.State, tc.state) || got.SupervisionState != tc.supervised {
				t.Fatalf("canonical = %+v, supervision = %q, want %+v and %q", got.State, got.SupervisionState, tc.state, tc.supervised)
			}

			oldClient, err := d.GetTodo(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			want := tc.legacy
			if !sameMoment(oldClient.DoneAt, want.DoneAt) || !sameMoment(oldClient.SomedayUntil, want.SomedayUntil) ||
				!sameMoment(oldClient.SeenAt, want.SeenAt) || !sameMoment(oldClient.ReopenedAt, want.ReopenedAt) ||
				oldClient.DoneBy != want.DoneBy || oldClient.DoneReason != want.DoneReason || oldClient.StartError != want.StartError ||
				oldClient.AutoSeenUndone != want.AutoSeenUndone || !oldClient.UpdatedAt.Equal(want.UpdatedAt) {
				t.Fatalf("legacy = %+v, want %+v", oldClient, want)
			}
		})
	}
}

func TestTodoStateLegacyWriters(t *testing.T) {
	d := open(t)
	at := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	prior := createTodoState(t, d, "mixed", at)
	state := TodoStateRecord{Lifecycle: "open", ExecutionState: "waiting_agent_input", AskID: "ask-1", WaitActor: "owner", RunEpoch: 4}
	if err := d.WriteTodoState(t.Context(), prior, state, TodoStateProjection{Todo: prior.Legacy}); err != nil {
		t.Fatal(err)
	}
	later := at.Add(time.Hour)
	if _, err := d.pool.Exec(t.Context(), `UPDATE todos SET seen_at = $2 WHERE id = $1`, "mixed", later); err != nil {
		t.Fatal(err)
	}
	if got := readTodoState(t, d, "mixed"); got.State != state || !sameMoment(got.Legacy.SeenAt, &later) {
		t.Fatalf("an unrelated receipt discarded canonical state: %+v", got)
	}
	if _, err := d.pool.Exec(t.Context(), `UPDATE todos SET someday_until = $2 WHERE id = $1`, "mixed", later); err != nil {
		t.Fatal(err)
	}
	if got := readTodoState(t, d, "mixed"); got.State.Lifecycle != "" ||
		got.State.ExecutionState != "waiting_agent_input" || got.State.AskID != "ask-1" ||
		!sameMoment(got.Legacy.SomedayUntil, &later) {
		t.Fatalf("legacy Someday did not replace just the lifecycle: %+v", got)
	}
	if err := putTodoSupervision(t.Context(), d.pool, TodoSupervisionRow{
		TodoID: "mixed", Supervisor: "assistant", State: "pending_review", UpdatedAt: later,
	}); err != nil {
		t.Fatal(err)
	}
	if got := readTodoState(t, d, "mixed"); got.State.ExecutionState != "" || got.State.AskID != "" ||
		got.State.RunEpoch != 4 || got.SupervisionState != "pending_review" {
		t.Fatalf("legacy supervision did not invalidate execution: %+v", got)
	}

	prior = createTodoState(t, d, "delivery", at)
	projection := TodoStateProjection{Todo: TodoStateLegacy{DoneAt: &at, DoneBy: DoneByReview, UpdatedAt: at}}
	if err := d.WriteTodoState(t.Context(), prior, TodoStateRecord{Lifecycle: "delivered", ExecutionState: "idle"}, projection); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(t.Context(), `UPDATE todos SET seen_at = $2 WHERE id = $1`, "delivery", later); err != nil {
		t.Fatal(err)
	}
	if got := readTodoState(t, d, "delivery"); got.State.Lifecycle != "" || !sameMoment(got.Legacy.SeenAt, &later) {
		t.Fatalf("legacy acknowledgement did not become authoritative: %+v", got)
	}
}

func TestTodoStateReadsLastReview(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	at := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	const last = `{"at":12,"owner_response_at":13,"recheck_at":14,"hold_released":true,"park_ended_at":15,"restate_at":16}`
	const waits = `{"work":{"actor":"owner"}}`
	if err := d.PutSetting(ctx, "assistant.acceptance", json.RawMessage(`{"reviewed":{"id":"legacy-ask"}}`)); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"unsupervised", "empty", "reviewed", "unrequested"} {
		createTodoState(t, d, id, at)
	}
	for id, reviews := range map[string]string{"empty": `[]`, "reviewed": `[{"at":1},` + last + `]`} {
		if err := putTodoSupervision(ctx, d.pool, TodoSupervisionRow{TodoID: id, Supervisor: "owner", State: "needs_user",
			Round: 2, Reviews: json.RawMessage(reviews), Waits: json.RawMessage(waits), UpdatedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO todo_repository_sets (todo_id, revision) VALUES ('reviewed', 3)`); err != nil {
		t.Fatal(err)
	}
	canWait := true
	canonical := TodoStateRecord{Lifecycle: "open", ExecutionState: "waiting_owner", AskID: "current", CanWait: &canWait,
		ReopenEpoch: 1, RunEpoch: 2, RepoRevision: 3}
	prior := readTodoState(t, d, "reviewed")
	if err := d.WriteTodoState(ctx, prior, canonical, TodoStateProjection{Todo: prior.Legacy}); err != nil {
		t.Fatal(err)
	}
	var basisMatches bool
	if err := d.pool.QueryRow(ctx, `SELECT state_legacy_basis = $1::jsonb FROM todos WHERE id = 'reviewed'`,
		`[[null,"",false,null,null,null,false],[null,false,null,"needs_user",2,12,13,14,true,15,16,{"actor":"owner"}]]`).Scan(&basisMatches); err != nil || !basisMatches {
		t.Fatalf("stored legacy basis does not match the last review: match=%v, err=%v", basisMatches, err)
	}
	checkRows := func(wantState TodoStateRecord, wantReview, wantAsk string) {
		t.Helper()
		rows, err := d.ListTodoStates(ctx, []string{"reviewed", "empty", "unsupervised", "missing"})
		if err != nil || len(rows) != 3 {
			t.Fatalf("requested rows = %v, err=%v", rows, err)
		}
		for _, fixture := range []struct {
			id, supervision, review, wait, ask string
			state                              TodoStateRecord
		}{
			{id: "unsupervised"},
			{id: "empty", supervision: "needs_user", wait: waits},
			{id: "reviewed", supervision: "needs_user", review: wantReview, wait: waits, ask: wantAsk, state: wantState},
		} {
			row, ok := rows[fixture.id]
			if !ok || !reflect.DeepEqual(row, readTodoState(t, d, fixture.id)) || row.rowVersion == "" || row.repoRevision != fixture.state.RepoRevision {
				t.Fatalf("inconsistent state or guard for %s: %+v", fixture.id, row)
			}
			row.Legacy.UpdatedAt = row.Legacy.UpdatedAt.UTC()
			if !reflect.DeepEqual(row.State, fixture.state) || !reflect.DeepEqual(row.Legacy, TodoStateLegacy{UpdatedAt: at}) ||
				row.SupervisionState != fixture.supervision || (row.supervisionVersion != "") != (fixture.supervision != "") {
				t.Fatalf("state for %s: %+v", fixture.id, row)
			}
			for _, raw := range []struct {
				got  json.RawMessage
				want string
			}{
				{row.SupervisionReview, fixture.review}, {row.SupervisionWait, fixture.wait}, {row.LegacyAsk, fixture.ask},
			} {
				var actual, expected map[string]any
				if raw.want == "" {
					if raw.got != nil {
						t.Fatalf("%s: expected SQL NULL, got %s", fixture.id, raw.got)
					}
					continue
				}
				if json.Unmarshal(raw.got, &actual) != nil || json.Unmarshal([]byte(raw.want), &expected) != nil || !reflect.DeepEqual(actual, expected) {
					t.Fatalf("%s: got %s, want %s", fixture.id, raw.got, raw.want)
				}
			}
		}
	}
	checkRows(canonical, last, "")
	if _, err := d.pool.Exec(ctx, `UPDATE todo_supervision SET reviews = jsonb_set(reviews, '{0,at}', '2') WHERE todo_id = 'reviewed'`); err != nil {
		t.Fatal(err)
	}
	checkRows(canonical, last, "")
	if _, err := d.pool.Exec(ctx, `UPDATE todo_supervision SET reviews = reviews || '[{"at":17}]' WHERE todo_id = 'reviewed'`); err != nil {
		t.Fatal(err)
	}
	checkRows(TodoStateRecord{Lifecycle: "open", ReopenEpoch: 1, RunEpoch: 2, RepoRevision: 3}, `{"at":17}`, `{"id":"legacy-ask"}`)
}

func TestTodoStateGuardConflicts(t *testing.T) {
	d := open(t)
	at := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		change func(id string, prior TodoStateRow) error
	}{
		{"another canonical ask", func(_ string, prior TodoStateRow) error {
			canWait := false
			next := TodoStateRecord{Lifecycle: "open", ExecutionState: "waiting_owner", AskID: "new", CanWait: &canWait}
			return d.WriteTodoState(t.Context(), prior, next, TodoStateProjection{Todo: prior.Legacy})
		}},
		{"another supervision round", func(id string, _ TodoStateRow) error {
			return d.PutTodoSupervision(t.Context(), TodoSupervisionRow{
				TodoID: id, Supervisor: "assistant", State: "pending_review", Round: 2, UpdatedAt: at,
			})
		}},
		{"another repository revision", func(id string, _ TodoStateRow) error {
			_, err := d.pool.Exec(t.Context(), `INSERT INTO todo_repository_sets (todo_id, revision) VALUES ($1, 1)`, id)
			return err
		}},
		{"a legacy receipt", func(id string, _ TodoStateRow) error {
			_, err := d.SeeTodo(t.Context(), id, &at)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := "stale-" + tc.name
			prior := createTodoState(t, d, id, at)
			if err := tc.change(id, prior); err != nil {
				t.Fatal(err)
			}
			current := readTodoState(t, d, id)
			next := TodoStateRecord{Lifecycle: "closed", CloseReason: "user_done", ExecutionState: "idle"}
			projection := TodoStateProjection{Todo: TodoStateLegacy{DoneAt: &at, UpdatedAt: at}}
			if err := d.WriteTodoState(t.Context(), prior, next, projection); !errors.Is(err, ErrTodoStateConflict) {
				t.Fatalf("stale write = %v, want conflict", err)
			}
			if got := readTodoState(t, d, id); !reflect.DeepEqual(got, current) {
				t.Fatalf("stale write changed the row: %+v, was %+v", got, current)
			}
		})
	}
}

func TestTodoStateConcurrentWrite(t *testing.T) {
	d := open(t)
	other := connectTestDB(t)
	at := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	before := createTodoState(t, d, "concurrent", at)
	next := TodoStateRecord{Lifecycle: "open", ExecutionState: "queued", RunEpoch: 1}
	errs := make(chan error, 2)
	for _, writer := range []*DB{d, other} {
		go func() {
			errs <- writer.WriteTodoState(t.Context(), before, next, TodoStateProjection{Todo: before.Legacy})
		}()
	}
	var successes, conflicts int
	for range 2 {
		switch err := <-errs; {
		case err == nil:
			successes++
		case errors.Is(err, ErrTodoStateConflict):
			conflicts++
		default:
			t.Fatal(err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("writes = %d success, %d conflicts", successes, conflicts)
	}
	if got := readTodoState(t, d, "concurrent"); got.State != next || got.revision != 1 {
		t.Fatalf("one write should have committed: %+v", got)
	}
}

func TestTodoStateRollback(t *testing.T) {
	d := open(t)
	at := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
	before := createTodoState(t, d, "invalid-wait", at)
	ledger := TodoSupervisionRow{TodoID: before.id, State: "needs_user", Supervisor: "assistant", UpdatedAt: at}
	next := TodoStateRecord{Lifecycle: "open", ExecutionState: "waiting_owner", AskID: "ask-1"}
	projection := TodoStateProjection{Todo: TodoStateLegacy{DoneAt: &at, UpdatedAt: at}, Supervision: &ledger}
	if err := d.WriteTodoState(t.Context(), before, next, projection); err == nil {
		t.Fatal("missing explicit can_wait was accepted")
	}
	if got := readTodoState(t, d, before.id); !reflect.DeepEqual(got, before) {
		t.Fatalf("refused write changed canonical or legacy state: %+v", got)
	}

	reject := errors.New("caller refused the operation")
	next = TodoStateRecord{Lifecycle: "closed", CloseReason: "user_done", ExecutionState: "idle"}
	err := d.Transaction(t.Context(), func(tx pgx.Tx) error {
		if err := WriteTodoStateTx(t.Context(), tx, before, next, projection); err != nil {
			return err
		}
		return reject
	})
	if !errors.Is(err, reject) {
		t.Fatalf("transaction error = %v", err)
	}
	if got := readTodoState(t, d, before.id); !reflect.DeepEqual(got, before) {
		t.Fatalf("aborted transaction changed canonical or legacy state: %+v", got)
	}
}

func createTodoState(t *testing.T, d *DB, id string, at time.Time) TodoStateRow {
	t.Helper()
	if err := d.CreateTodo(t.Context(), TodoRow{ID: id, Title: "Check the plan", CreatedAt: at, UpdatedAt: at}); err != nil {
		t.Fatal(err)
	}
	return readTodoState(t, d, id)
}

func readTodoState(t *testing.T, d *DB, id string) TodoStateRow {
	t.Helper()
	row, err := d.ReadTodoState(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func TestTodoLifecycleWriters(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	at := time.Now().UTC().Truncate(time.Microsecond)
	id := "lifecycle-writers"
	createTodoState(t, d, id, at)
	assertState := func(lifecycle, reason, execution string, reopen, run int64) {
		t.Helper()
		got := readTodoState(t, d, id)
		want := TodoStateRecord{Lifecycle: lifecycle, CloseReason: reason, ExecutionState: execution, ReopenEpoch: reopen, RunEpoch: run}
		if got.State != want {
			t.Fatalf("state = %+v, want %+v", got.State, want)
		}
	}
	until := at.Add(time.Hour)
	if _, err := d.SetTodoSomeday(ctx, id, &until); err != nil {
		t.Fatal(err)
	}
	assertState("someday", "", "idle", 0, 0)
	if _, err := d.SetTodoSomeday(ctx, id, nil); err != nil {
		t.Fatal(err)
	}
	assertState("open", "", "idle", 0, 0)
	failed, err := d.FailTodo(ctx, id, "Launch failed", at)
	if err != nil || !sameMoment(failed.DoneAt, &at) || failed.StartError == "" {
		t.Fatalf("v1 launch failure projection = %+v, %v", failed, err)
	}
	assertState("open", "", "start_failed", 0, 1)
	if _, run, err := d.RetryTodo(ctx, id, at.Add(time.Minute)); err != nil || run == nil {
		t.Fatalf("retry run = %+v, %v", run, err)
	}
	assertState("open", "", "queued", 0, 2)
	at = at.Add(2 * time.Minute)
	if _, delivered, err := d.ReviewDoneTodo(ctx, id, "Accepted", true, at); err != nil || !delivered {
		t.Fatalf("delivery = %v, %v", delivered, err)
	}
	assertState("delivered", "", "idle", 0, 2)
	if _, err := d.SeeTodo(ctx, id, &at); err != nil {
		t.Fatal(err)
	}
	assertState("closed", "accepted", "idle", 0, 2)
	if _, err := d.SeeTodo(ctx, id, nil); err != nil {
		t.Fatal(err)
	}
	assertState("delivered", "", "idle", 0, 2)
	if _, err := d.SeeTodo(ctx, id, &at); err != nil {
		t.Fatal(err)
	}
	reopen := false
	if _, err := d.UpdateTodo(ctx, id, nil, nil, &reopen, at); err != nil {
		t.Fatal(err)
	}
	assertState("open", "", "idle", 1, 2)
	if _, cancelled, err := d.ReviewDoneTodo(ctx, id, "Withdrawn", false, at); err != nil || !cancelled {
		t.Fatalf("cancellation = %v, %v", cancelled, err)
	}
	assertState("cancelled", "", "idle", 1, 2)
}

func TestTodoExecutionRejectsStaleRunAndAsk(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	at := time.Now().UTC().Truncate(time.Microsecond)
	const id = "execution-guards"
	createTodoState(t, d, id, at)
	first, err := d.QueueTodoRun(ctx, id, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.FailTodo(ctx, id, "First launch failed", at, &first); err != nil {
		t.Fatal(err)
	}
	_, retried, err := d.RetryTodo(ctx, id, at.Add(time.Second), at)
	if err != nil || retried == nil {
		t.Fatalf("retry run = %+v, %v", retried, err)
	}
	current, err := d.ReadTodoRun(ctx, id)
	if err != nil || current != *retried || current.RunEpoch != first.RunEpoch+1 {
		t.Fatalf("retry run = %+v, %v", current, err)
	}
	if _, err := d.FailTodo(ctx, id, "Late launch failure", at, &first); !errors.Is(err, ErrTodoStateConflict) {
		t.Fatalf("old launch failed the new round: %v", err)
	}
	if _, err := d.LinkTodoAgentWithSource(ctx, id, "box", "late-run", "", "", "", "", "manual", "", at, &first); !errors.Is(err, ErrTodoStateConflict) {
		t.Fatalf("old launch linked its agent: %v", err)
	}
	if got := readTodoState(t, d, id); got.State.ExecutionState != "queued" || got.Legacy.StartError != "" {
		t.Fatalf("stale launch changed the new round: %+v", got)
	}
	if _, err := d.LinkTodoAgentWithSource(ctx, id, "box", "current-run", "", "", "", "", "manual", "", at, &current); err != nil {
		t.Fatal(err)
	}

	wait := TodoSupervisionRow{TodoID: id, Supervisor: "assistant", State: "needs_user"}
	observeAsk := func(when time.Time) string {
		t.Helper()
		wait.Reviews, _ = json.Marshal([]map[string]any{{"at": when, "verdict": "needs_user"}})
		wait.UpdatedAt = when
		if err := d.PutTodoSupervision(ctx, wait); err != nil {
			t.Fatal(err)
		}
		got := readTodoState(t, d, id)
		if got.State.ExecutionState != "waiting_owner" || got.State.RunEpoch != current.RunEpoch {
			t.Fatalf("owner wait = %+v", got.State)
		}
		return got.State.AskID
	}
	oldAsk := observeAsk(at.Add(2 * time.Second))
	newAsk := observeAsk(at.Add(3 * time.Second))
	answer := wait
	answer.State = "rework"
	answer.StateGuard = TodoSupervisionGuard{Run: &current, AnswerAskID: oldAsk}
	if err := d.PutTodoSupervision(ctx, answer); !errors.Is(err, ErrTodoStateConflict) {
		t.Fatalf("stale answer changed the new ask: %v", err)
	}
	if got := readTodoState(t, d, id); got.State.AskID != newAsk || got.SupervisionState != "needs_user" {
		t.Fatalf("stale answer changed the wait or ledger: %+v", got)
	}
	answer.StateGuard.AnswerAskID = newAsk
	if err := d.PutTodoSupervision(ctx, answer); err != nil {
		t.Fatal(err)
	}
	if got := readTodoState(t, d, id); got.State.ExecutionState != "running" || got.State.AskID != "" || got.SupervisionState != "rework" {
		t.Fatalf("answered state = %+v", got)
	}
	if changed, err := d.SettleTodoWork(ctx, id, &first); changed || !errors.Is(err, ErrTodoRunChanged) {
		t.Fatalf("stale settle = %t, %v; want false, ErrTodoRunChanged", changed, err)
	}
	if changed, err := d.SettleTodoWork(ctx, id, &current); !changed || err != nil {
		t.Fatalf("current settle = %t, %v; want true, nil", changed, err)
	}
	if got := readTodoState(t, d, id); got.State.ExecutionState != "idle" || got.State.RunEpoch != current.RunEpoch {
		t.Fatalf("settled state = %+v, want idle in same run epoch", got)
	}
	if changed, err := d.SettleTodoWork(ctx, id, &current); changed || err != nil {
		t.Fatalf("idempotent settle = %t, %v; want false, nil", changed, err)
	}
}
