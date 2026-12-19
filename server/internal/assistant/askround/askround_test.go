package askround_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/askround"
	"github.com/nwverse/persona/server/internal/assistant/todo/statestore"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

type recordFunc func(context.Context, string) (*db.InteractionRecord, error)

func (f recordFunc) InteractionRecord(ctx context.Context, id string) (*db.InteractionRecord, error) {
	return f(ctx, id)
}

func question(id string, at time.Time) proto.Interaction {
	return proto.Interaction{ID: id, MachineID: "mac", SessionID: "worker", Kind: proto.IxQuestion, CreatedAt: at,
		Questions: []proto.Question{{Question: "Which branch?", Options: []proto.QuestionOption{{Label: "main"}}}}}
}

func TestBindInteractionRestoresOnlyTheSameOccurrence(t *testing.T) {
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	ix := question("ix_round", at)
	var record *db.InteractionRecord
	var historyErr error
	recorder := recordFunc(func(context.Context, string) (*db.InteractionRecord, error) {
		return record, historyErr
	})
	activeCalls := 0
	active := func(context.Context) (wireids.TodoID, error) {
		activeCalls++
		return "todo_b", nil
	}
	bind := func() proto.Interaction {
		return askround.BindInteraction(t.Context(), recorder, ix, time.Second, active, nil)
	}

	record = &db.InteractionRecord{Interaction: question("ix_round", at)}
	record.Interaction.TodoID = "todo_a"
	if got := bind(); got.TodoID != "todo_a" || activeCalls != 0 {
		t.Fatalf("same occurrence = todo %q, active calls %d", got.TodoID, activeCalls)
	}
	record.Interaction.TodoID = ""
	if got := bind(); got.TodoID != "" || activeCalls != 0 {
		t.Fatalf("legacy occurrence guessed a todo: %q", got.TodoID)
	}

	// A genuinely new occurrence under the same runtime ID takes the assignment at its own creation.
	ix.CreatedAt = at.Add(time.Second)
	if got := bind(); got.TodoID != "todo_b" || activeCalls != 1 {
		t.Fatalf("replacement occurrence = todo %q, active calls %d", got.TodoID, activeCalls)
	}
	record = nil
	if got := bind(); got.TodoID != "todo_b" || activeCalls != 2 {
		t.Fatalf("new interaction = todo %q, active calls %d", got.TodoID, activeCalls)
	}

	historyErr = errors.New("history unavailable")
	if got := bind(); got.TodoID != "" || activeCalls != 2 {
		t.Fatalf("history failure did not fail closed: todo %q, active calls %d", got.TodoID, activeCalls)
	}
	historyErr = nil
	ix.CreatedAt = time.Time{}
	if got := bind(); got.TodoID != "" || activeCalls != 2 {
		t.Fatalf("unknown durable legacy interaction guessed a todo: %q", got.TodoID)
	}
}

func TestBindInteractionFailuresStayUnbound(t *testing.T) {
	ix := question("ix_active_failure", time.Now())
	activeErr := errors.New("todos unavailable")
	got := askround.BindInteraction(t.Context(), nil, ix, time.Second,
		func(context.Context) (wireids.TodoID, error) { return "", activeErr }, nil)
	if got.TodoID != "" {
		t.Fatalf("active-todo failure bound %q", got.TodoID)
	}
	ix.Kind = proto.IxPermission
	called := false
	got = askround.BindInteraction(t.Context(), nil, ix, time.Second,
		func(context.Context) (wireids.TodoID, error) { called = true; return "todo_a", nil }, nil)
	if got.TodoID != "" || called {
		t.Fatalf("non-question binding = %q, active called %v", got.TodoID, called)
	}
}

func TestDecisionTodoOnlyTheUsersOwnBoundAnswer(t *testing.T) {
	at := time.Now()
	ix := question("ix_decision", at)
	ix.TodoID = "todo_a"
	answer := map[string]string{"Which branch?": "main"}
	for _, tc := range []struct {
		name   string
		r      proto.Resolution
		status string
	}{
		{"default", proto.Resolution{Answers: answer, AnsweredBy: proto.AnsweredByDefault, Late: true}, "resolved"},
		{"terminal", proto.Resolution{Answers: answer, AnsweredBy: proto.AnsweredByTerminal}, "resolved"},
		{"assistant", proto.Resolution{Answers: answer, AnsweredBy: proto.AnsweredByAssistant}, "resolved"},
		{"late", proto.Resolution{Answers: answer, Late: true}, "resolved"},
		{"dismissed", proto.Resolution{Answers: answer, Dismiss: true}, "resolved"},
		// #32346: a non-resolved terminal status carrying answers must not become a decision/grant target; the root
		// card wiring forwards the real status instead of hardcoding "resolved".
		{"failed", proto.Resolution{Answers: answer}, "failed"},
		{"expired", proto.Resolution{Answers: answer}, "expired"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if todo, ok := askround.DecisionTodo(ix, tc.r, tc.status); ok || todo != "" {
				t.Fatalf("decision target = %q, %v", todo, ok)
			}
		})
	}
	if todo, ok := askround.DecisionTodo(ix, proto.Resolution{Answers: answer}, "resolved"); !ok || todo != "todo_a" {
		t.Fatalf("owner answer target = %q, %v", todo, ok)
	}
	ix.TodoID = ""
	if todo, ok := askround.DecisionTodo(ix, proto.Resolution{Answers: answer}, "resolved"); ok || todo != "" {
		t.Fatalf("legacy answer guessed a target: %q, %v", todo, ok)
	}
}

type runReaderStub struct{}

func (runReaderStub) ReadTodoRun(context.Context, string) (db.TodoRun, error) {
	return db.TodoRun{ReopenEpoch: 1, RunEpoch: 1}, nil
}

func TestRunHelpers(t *testing.T) {
	observed := &db.TodoRun{ReopenEpoch: 2, RunEpoch: 3}
	if got, ok := askround.ObserveRun("todo_a", func() (*db.TodoRun, error) { return observed, nil }, nil); !ok || got != observed {
		t.Fatalf("ObserveRun = %+v, %v", got, ok)
	}
	readErr := errors.New("read failed")
	var log string
	if got, ok := askround.ObserveRun("todo_a", func() (*db.TodoRun, error) { return nil, readErr }, func(format string, args ...any) {
		log = format
	}); ok || got != nil || log == "" {
		t.Fatalf("ObserveRun error = %+v, %v, log %q", got, ok, log)
	}
	claimed := &db.TodoRun{ReopenEpoch: 4, RunEpoch: 5}
	if got := askround.FirstRun([]*db.TodoRun{observed}, claimed); got != observed {
		t.Fatalf("explicit run lost priority: %+v", got)
	}
	if got := askround.FirstRun(nil, claimed); got != claimed {
		t.Fatalf("claimed run not used: %+v", got)
	}

	ensureErr := errors.New("ensure failed")
	if err := askround.OwnerDone(func() error { return ensureErr }, func(db.TodoEdit) error {
		t.Fatal("edit ran after ensure failure")
		return nil
	}, "", observed); !errors.Is(err, ensureErr) {
		t.Fatalf("OwnerDone ensure error = %v", err)
	}
	if err := askround.OwnerDone(func() error { return nil }, func(e db.TodoEdit) error {
		if e.Done == nil || !*e.Done || e.ExpectedRun != observed || e.DoneReason == nil || *e.DoneReason != "done" {
			t.Fatalf("OwnerDone edit = %+v", e)
		}
		return nil
	}, "done", observed); err != nil {
		t.Fatal(err)
	}
	if !askround.RunAware(runReaderStub{}) || askround.RunAware(nil) || askround.RunAware(struct{}{}) {
		t.Fatal("RunAware misclassified the store")
	}

	called := false
	log = ""
	if err := askround.Close("todo_a", nil, true, func(*db.TodoRun) error {
		called = true
		return nil
	}, func(format string, args ...any) { log = format }); !errors.Is(err, db.ErrTodoRunChanged) || called || log == "" {
		t.Fatalf("missing run: err=%v called=%v log=%q", err, called, log)
	}
	if err := askround.Close("todo_a", nil, false, func(run *db.TodoRun) error {
		called = run == nil
		return nil
	}, nil); err != nil || !called {
		t.Fatalf("storeless close: err=%v called=%v", err, called)
	}
	called = false
	if err := askround.Close("todo_a", observed, true, func(run *db.TodoRun) error {
		called = run == observed
		return nil
	}, nil); err != nil || !called {
		t.Fatalf("guarded close: err=%v called=%v", err, called)
	}
}

func TestFinishDefaultRecordsOnlyAfterSuccessfulClose(t *testing.T) {
	var order []string
	if err := askround.FinishDefault(
		func() { order = append(order, "record") },
		func() error { order = append(order, "close"); return errors.New("stale") },
		func() { order = append(order, "settle") },
	); err == nil || len(order) != 1 || order[0] != "close" {
		t.Fatalf("failed default order = %v, err %v", order, err)
	}
	order = nil
	if err := askround.FinishDefault(
		func() { order = append(order, "record") },
		func() error { order = append(order, "close"); return nil },
		func() { order = append(order, "settle") },
	); err != nil || len(order) != 3 || order[0] != "close" || order[1] != "record" || order[2] != "settle" {
		t.Fatalf("successful default order = %v, err %v", order, err)
	}
}

func TestFinishAnswerRejectsAReopenedRunWithoutSettling(t *testing.T) {
	url := os.Getenv(dbtest.Env)
	if url == "" {
		t.Skip(dbtest.Env + " is not set")
	}
	d, err := db.Open(t.Context(), url, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	d.UseTodoState(statestore.Machine{})
	if err := d.TruncateForTest(t.Context()); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Microsecond)
	const id = "todo_ask_round_guard"
	if err := d.CreateTodo(t.Context(), db.TodoRow{ID: id, Title: "Question", CreatedAt: at, UpdatedAt: at}); err != nil {
		t.Fatal(err)
	}
	oldRun, err := d.ReadTodoRun(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	done := true
	if _, err := d.EditTodo(t.Context(), id, db.TodoEdit{Done: &done}, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	done = false
	if _, err := d.EditTodo(t.Context(), id, db.TodoEdit{Done: &done}, at.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}

	recorded, settled := false, false
	err = askround.FinishAnswer(
		func() { recorded = true },
		func() error {
			_, err := d.EditTodo(t.Context(), id, askround.OwnerDoneEdit("", &oldRun), at.Add(3*time.Minute))
			return err
		},
		func() { settled = true },
	)
	if !errors.Is(err, db.ErrTodoRunChanged) || !recorded || settled {
		t.Fatalf("stale answer: err=%v recorded=%v settled=%v", err, recorded, settled)
	}
	row, err := d.GetTodo(t.Context(), id)
	if err != nil || row.DoneAt != nil {
		t.Fatalf("stale answer closed the reopened todo: %+v, %v", row, err)
	}

	freshRun, err := d.ReadTodoRun(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	settled = false
	err = askround.FinishAnswer(func() {}, func() error {
		_, err := d.EditTodo(t.Context(), id, askround.OwnerDoneEdit("", &freshRun), at.Add(4*time.Minute))
		return err
	}, func() { settled = true })
	if err != nil || !settled {
		t.Fatalf("fresh answer: err=%v settled=%v", err, settled)
	}
	row, err = d.GetTodo(t.Context(), id)
	if err != nil || row.DoneAt == nil {
		t.Fatalf("fresh answer did not close its own round: %+v, %v", row, err)
	}
}
