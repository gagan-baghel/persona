package reconcile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant/todo/statestore"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/wireids"
)

type lockSignalStore struct {
	*db.DB
	once       sync.Once
	attempting chan struct{}
}

func (s *lockSignalStore) LockTodoReconcileDecision(ctx context.Context, todoID, id string) (func(), error) {
	s.once.Do(func() { close(s.attempting) })
	return s.DB.LockTodoReconcileDecision(ctx, todoID, id)
}

type blockingProposalReadStore struct {
	*db.DB
	once        sync.Once
	read        chan struct{}
	proceed     chan struct{}
	lockAttempt chan struct{}
	lockOnce    sync.Once
}

func (s *blockingProposalReadStore) LockTodoReconcileDecision(ctx context.Context, todoID, id string) (func(), error) {
	s.lockOnce.Do(func() { close(s.lockAttempt) })
	return s.DB.LockTodoReconcileDecision(ctx, todoID, id)
}

func (s *blockingProposalReadStore) TodoReconcileProposalByID(ctx context.Context, todoID, id string) (*db.TodoReconcileProposal, error) {
	row, err := s.DB.TodoReconcileProposalByID(ctx, todoID, id)
	s.once.Do(func() { close(s.read) })
	<-s.proceed
	return row, err
}

type compatFixture struct {
	dsn   string
	now   time.Time
	first *db.DB
	two   *db.DB
}

func openCompatDatabase(t *testing.T, dsn string, truncate bool) *db.DB {
	t.Helper()
	d, err := db.Open(context.Background(), dsn, db.AllSets, db.WithMaxConns(1), db.WithStrictReentrant())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	d.UseTodoState(statestore.Machine{})
	if truncate {
		if err := d.TruncateForTest(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func newCompatFixture(t *testing.T) *compatFixture {
	t.Helper()
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip(dbtest.Env + " not set")
	}
	f := &compatFixture{dsn: dsn, now: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)}
	f.first = openCompatDatabase(t, dsn, true)
	f.two = openCompatDatabase(t, dsn, false)
	return f
}

func (f *compatFixture) attestation(id string) ExternalAttestation {
	return ExternalAttestation{TodoID: wireids.TodoID(id), Source: "workflow", ExternalRef: "run-1",
		ProofURL: "https://proof.example/run-1", Grade: GradeA, Summary: "The workflow completed", ObservedAt: f.now.Add(-time.Minute)}
}

func (f *compatFixture) createProposal(t *testing.T, id string) *Proposal {
	t.Helper()
	if err := f.first.CreateTodo(context.Background(), db.TodoRow{ID: id, Title: id,
		CreatedAt: f.now.Add(-time.Hour), UpdatedAt: f.now.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	r := newReconciler(f.first, config{Now: func() time.Time { return f.now }})
	proposal, err := r.ExternalAttestation(context.Background(), ModeRepair, false, f.attestation(id))
	if err != nil || proposal == nil {
		t.Fatalf("proposal=%+v err=%v", proposal, err)
	}
	return proposal
}

func (f *compatFixture) storedProposal(t *testing.T, todoID string, proposal *Proposal) *Proposal {
	t.Helper()
	row, err := f.first.TodoReconcileProposalByID(context.Background(), todoID, string(proposal.ID))
	if err != nil {
		t.Fatal(err)
	}
	stored, err := proposalFromRow(row)
	if err != nil || stored == nil {
		t.Fatalf("stored=%+v err=%v", stored, err)
	}
	return stored
}

func (f *compatFixture) todo(t *testing.T, id string) *db.TodoRow {
	t.Helper()
	row, err := f.first.GetTodo(context.Background(), id)
	if err != nil || row == nil {
		t.Fatalf("todo=%+v err=%v", row, err)
	}
	return row
}

func (f *compatFixture) lockBackendCount(t *testing.T) int {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), f.dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	var count int
	if err := conn.QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity
		WHERE datname = current_database() AND application_name LIKE '%reconcile-decision'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestPostgresCompatibilityConfirmDismissSerializeLegacyOrder(t *testing.T) {
	f := newCompatFixture(t)
	proposal := f.createProposal(t, "todo_compat_race")
	var recordCalls, closeCalls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	confirm := ConfirmHandler(f.first, fullTestCredentials, func(ctx context.Context, decision db.TodoDecisionRow) error {
		recordCalls.Add(1)
		stored, err := f.first.TodoReconcileProposalByID(ctx, "todo_compat_race", string(proposal.ID))
		if err != nil {
			return err
		}
		if stored.State != db.TodoReconcileProposalProposed {
			return fmt.Errorf("legacy record order changed: %s", stored.State)
		}
		inserted, err := f.first.InsertTodoDecision(ctx, decision)
		if err == nil && !inserted {
			return errors.New("first decision was not inserted")
		}
		return err
	}, func(ctx context.Context, id, reason string) error {
		closeCalls.Add(1)
		close(entered)
		<-release
		done := true
		_, err := f.first.EditTodo(ctx, id, db.TodoEdit{Done: &done, DoneReason: &reason}, f.now.Add(time.Minute))
		return err
	})
	dismissStore := &lockSignalStore{DB: f.two, attempting: make(chan struct{})}
	dismiss := DismissHandler(dismissStore, fullTestCredentials)
	confirmResult, dismissResult := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w, req := proposalRequestForTest("todo_compat_race", "confirm", proposal.ID, "full")
		confirm.ServeHTTP(w, req)
		confirmResult <- w
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("confirm did not reach its legacy close")
	}
	go func() {
		w, req := proposalRequestForTest("todo_compat_race", "dismiss", proposal.ID, "full")
		dismiss.ServeHTTP(w, req)
		dismissResult <- w
	}()
	<-dismissStore.attempting // the dismiss worker is now blocked on the lock held through the legacy close
	select {
	case w := <-dismissResult:
		t.Fatalf("dismiss crossed confirm: status=%d body=%s", w.Code, w.Body.String())
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if w := <-confirmResult; w.Code != http.StatusOK {
		t.Fatalf("confirm status=%d body=%s", w.Code, w.Body.String())
	}
	if w := <-dismissResult; w.Code != http.StatusConflict {
		t.Fatalf("dismiss status=%d body=%s", w.Code, w.Body.String())
	}
	if f.storedProposal(t, "todo_compat_race", proposal).State != db.TodoReconcileProposalConfirmed ||
		f.todo(t, "todo_compat_race").DoneAt == nil || recordCalls.Load() != 1 || closeCalls.Load() != 1 {
		t.Fatal("confirm/dismiss did not preserve one coherent legacy winner")
	}
	w, req := proposalRequestForTest("todo_compat_race", "confirm", proposal.ID, "full")
	confirm.ServeHTTP(w, req)
	var replay proposalAction
	if err := json.Unmarshal(w.Body.Bytes(), &replay); err != nil || replay.Changed || recordCalls.Load() != 1 || closeCalls.Load() != 1 {
		t.Fatalf("replay=%+v err=%v", replay, err)
	}
	if got := f.lockBackendCount(t); got != 0 {
		t.Fatalf("definitive terminal replay opened a backend: %d", got)
	}
}

func TestPostgresCompatibilityDismissAndAutomaticClose(t *testing.T) {
	t.Run("dismiss first rejects confirm without effects", func(t *testing.T) {
		f := newCompatFixture(t)
		proposal := f.createProposal(t, "todo_dismiss_first")
		w, req := proposalRequestForTest("todo_dismiss_first", "dismiss", proposal.ID, "full")
		DismissHandler(f.first, fullTestCredentials).ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatal(w.Body.String())
		}
		w, req = proposalRequestForTest("todo_dismiss_first", "dismiss", proposal.ID, "full")
		DismissHandler(f.two, fullTestCredentials).ServeHTTP(w, req)
		var replay proposalAction
		if err := json.Unmarshal(w.Body.Bytes(), &replay); err != nil || replay.Changed || f.lockBackendCount(t) != 0 {
			t.Fatalf("dismiss replay=%+v err=%v", replay, err)
		}
		called := false
		w, req = proposalRequestForTest("todo_dismiss_first", "confirm", proposal.ID, "full")
		ConfirmHandler(f.two, fullTestCredentials, func(context.Context, db.TodoDecisionRow) error { called = true; return nil },
			func(context.Context, string, string) error { called = true; return nil }).ServeHTTP(w, req)
		if w.Code != http.StatusConflict || called {
			t.Fatalf("confirm after dismiss status=%d called=%v", w.Code, called)
		}
	})

	t.Run("automatic close excludes dismiss and never retries", func(t *testing.T) {
		f := newCompatFixture(t)
		proposal := f.createProposal(t, "todo_auto_compat")
		entered, release := make(chan struct{}), make(chan struct{})
		var closeCalls atomic.Int32
		auto := newReconciler(f.first, config{Now: func() time.Time { return f.now },
			Snapshot: func(context.Context, db.TodoRow) (Snapshot, error) { return Snapshot{}, nil },
			Close: func(ctx context.Context, id, reason string, work time.Time, closeGuard db.TodoProtectionGuard) (bool, error) {
				closeCalls.Add(1)
				close(entered)
				<-release
				if err := closeGuard(ctx, nil, db.TodoRow{ID: id}); err != nil {
					return false, err
				}
				_, closed, err := f.first.AutoDoneTodo(ctx, id, reason, f.now.Add(time.Minute), work, nil)
				return closed, err
			}})
		defer func() {
			select {
			case <-release:
			default:
				close(release)
			}
		}()
		dismissStore := &blockingProposalReadStore{DB: f.two, read: make(chan struct{}), proceed: make(chan struct{}), lockAttempt: make(chan struct{})}
		dismissResult := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			w, req := proposalRequestForTest("todo_auto_compat", "dismiss", proposal.ID, "full")
			DismissHandler(dismissStore, fullTestCredentials).ServeHTTP(w, req)
			dismissResult <- w
		}()
		<-dismissStore.read // the compatibility dismiss read is proposed, but its lock attempt is held for now
		autoResult := make(chan error, 1)
		go func() {
			_, err := auto.ExternalAttestation(context.Background(), ModeAuto, true, f.attestation("todo_auto_compat"))
			autoResult <- err
		}()
		select {
		case <-entered:
		case <-time.After(10 * time.Second):
			t.Fatal("automatic close did not start")
		}
		close(dismissStore.proceed)
		<-dismissStore.lockAttempt // dismissal has actually entered the lock wait, not merely been scheduled
		select {
		case w := <-dismissResult:
			t.Fatalf("dismiss crossed automatic close: %d", w.Code)
		case <-time.After(100 * time.Millisecond):
		}
		close(release)
		if err := <-autoResult; err != nil {
			t.Fatal(err)
		}
		if w := <-dismissResult; w.Code != http.StatusConflict || closeCalls.Load() != 1 {
			t.Fatalf("dismiss status=%d close=%d", w.Code, closeCalls.Load())
		}
		again, err := auto.ExternalAttestation(context.Background(), ModeAuto, true, f.attestation("todo_auto_compat"))
		if err != nil || again != nil || closeCalls.Load() != 1 || f.lockBackendCount(t) != 0 {
			t.Fatalf("auto replay=%+v err=%v close=%d", again, err, closeCalls.Load())
		}
	})

	t.Run("failed automatic close does not retry", func(t *testing.T) {
		f := newCompatFixture(t)
		f.createTodoForCompatibility(t, "todo_auto_failed")
		var closeCalls atomic.Int32
		auto := newReconciler(f.first, config{Now: func() time.Time { return f.now },
			Snapshot: func(context.Context, db.TodoRow) (Snapshot, error) { return Snapshot{}, nil },
			Close: func(context.Context, string, string, time.Time, db.TodoProtectionGuard) (bool, error) {
				closeCalls.Add(1)
				return false, errors.New("interrupted automatic close")
			}})
		proposal, err := auto.ExternalAttestation(context.Background(), ModeAuto, true, f.attestation("todo_auto_failed"))
		if err == nil || proposal == nil || closeCalls.Load() != 1 {
			t.Fatalf("proposal=%+v err=%v close=%d", proposal, err, closeCalls.Load())
		}
		again, err := auto.ExternalAttestation(context.Background(), ModeAuto, true, f.attestation("todo_auto_failed"))
		if err != nil || again != nil || closeCalls.Load() != 1 || f.todo(t, "todo_auto_failed").DoneAt != nil {
			t.Fatalf("automatic retry=%+v err=%v close=%d", again, err, closeCalls.Load())
		}
	})
}

func (f *compatFixture) createTodoForCompatibility(t *testing.T, id string) {
	t.Helper()
	if err := f.first.CreateTodo(context.Background(), db.TodoRow{ID: id, Title: id,
		CreatedAt: f.now.Add(-time.Hour), UpdatedAt: f.now.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
}

func TestPostgresCompatibilityLockCancellationAndBackendCap(t *testing.T) {
	f := newCompatFixture(t)
	proposals := make([]*Proposal, 5)
	ids := make([]string, 5)
	for i := range 5 {
		ids[i] = fmt.Sprintf("todo_lock_%d", i)
		proposals[i] = f.createProposal(t, ids[i])
	}
	holders := make([]func(), 0, 4)
	defer func() {
		for _, unlock := range holders {
			unlock()
		}
	}()
	for i := range 4 {
		unlock, err := f.first.LockTodoReconcileDecision(context.Background(), ids[i], string(proposals[i].ID))
		if err != nil {
			t.Fatal(err)
		}
		holders = append(holders, unlock)
	}
	if got := f.lockBackendCount(t); got != 4 {
		t.Fatalf("backends=%d, want cap", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/todos/"+ids[4]+"/reconcile/confirm",
		strings.NewReader(`{"proposal_id":`+strconvQuote(fmt.Sprint(proposals[4].ID))+`}`))
	req = req.WithContext(ctx)
	req.SetPathValue("id", ids[4])
	req.Header.Set("X-Persona-Role", "full")
	w := httptest.NewRecorder()
	ConfirmHandler(f.two, fullTestCredentials, func(context.Context, db.TodoDecisionRow) error {
		return errors.New("capped waiter recorded a decision")
	}, func(context.Context, string, string) error {
		return errors.New("capped waiter closed")
	}).ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable || f.lockBackendCount(t) != 4 {
		t.Fatalf("capped waiter status=%d backends=%d", w.Code, f.lockBackendCount(t))
	}
	if f.storedProposal(t, ids[4], proposals[4]).State != db.TodoReconcileProposalProposed {
		t.Fatal("capped waiter changed proposal")
	}
	// Closing one real session immediately makes its process slot available to the waiting fifth proposal.
	unlocked := make(chan struct{})
	go func() {
		holders[0]()
		close(unlocked)
	}()
	select {
	case <-unlocked:
	case <-time.After(time.Second):
		t.Fatal("session close did not return promptly")
	}
	lockCtx, lockCancel := context.WithTimeout(context.Background(), time.Second)
	newUnlock, err := f.two.LockTodoReconcileDecision(lockCtx, ids[4], string(proposals[4].ID))
	lockCancel()
	if err != nil {
		t.Fatalf("session close did not release backend capacity: %v", err)
	}
	newUnlock()
	for _, unlock := range holders {
		unlock()
	}
	holders = nil
	deadline := time.Now().Add(2 * time.Second)
	for {
		if got := f.lockBackendCount(t); got == 0 {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("released backends=%d", got)
		}
		<-time.After(10 * time.Millisecond)
	}
}

func TestPostgresCompatibilityPreLockWriterProvesActivationDrainPrerequisite(t *testing.T) {
	f := newCompatFixture(t)
	proposal := f.createProposal(t, "todo_pre_lock")
	read, proceed := make(chan struct{}), make(chan struct{})
	oldWriter := make(chan error, 1)
	go func() {
		ctx := context.Background()
		stored, err := f.two.TodoReconcileProposalByID(ctx, "todo_pre_lock", string(proposal.ID))
		if err == nil {
			_, err = f.two.GetTodo(ctx, "todo_pre_lock")
		}
		close(read)
		<-proceed
		if err != nil {
			oldWriter <- err
			return
		}
		decision := OwnerDecision(*proposal, "dec_"+string(proposal.ID), f.now)
		if _, err = f.two.InsertTodoDecision(ctx, decision); err == nil {
			done := true
			_, err = f.two.EditTodo(ctx, "todo_pre_lock", db.TodoEdit{Done: &done, DoneReason: &decision.Reason}, f.now.Add(time.Minute))
		}
		if err == nil {
			// This is the old writer's final proposed->confirmed CAS. It loses after the compatibility dismissal.
			_, _, err = f.two.DecideTodoReconcileProposal(ctx, "todo_pre_lock", string(proposal.ID),
				db.TodoReconcileProposalProposed, db.TodoReconcileProposalConfirmed, f.now.Add(2*time.Minute))
		}
		if stored.State != db.TodoReconcileProposalProposed {
			err = errors.New("old writer did not read the proposed row")
		}
		oldWriter <- err
	}()
	<-read
	w, req := proposalRequestForTest("todo_pre_lock", "dismiss", proposal.ID, "full")
	DismissHandler(f.first, fullTestCredentials).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	close(proceed)
	if err := <-oldWriter; err != nil {
		t.Fatal(err)
	}
	// A pre-lock writer cannot join the new fence. This known mixed-version outcome is why activation must wait for drain.
	if f.storedProposal(t, "todo_pre_lock", proposal).State != db.TodoReconcileProposalDismissed || f.todo(t, "todo_pre_lock").DoneAt == nil {
		t.Fatal("pre-lock interleaving no longer demonstrates the activation prerequisite")
	}
}

func TestPostgresCompatibilityAutomaticCloseSettlesCompletedTodo(t *testing.T) {
	f := newCompatFixture(t)
	proposal := f.createProposal(t, "todo_completed_settlement")
	stale := *f.todo(t, "todo_completed_settlement")
	done := true
	if _, err := f.first.EditTodo(context.Background(), stale.ID, db.TodoEdit{Done: &done}, f.now); err != nil {
		t.Fatal(err)
	}
	closeCalls := 0
	auto := newReconciler(f.two, config{Now: func() time.Time { return f.now },
		Snapshot: func(context.Context, db.TodoRow) (Snapshot, error) { return Snapshot{}, nil },
		Close: func(context.Context, string, string, time.Time, db.TodoProtectionGuard) (bool, error) {
			closeCalls++
			return false, nil
		}})
	if _, err := auto.apply(context.Background(), stale, proposal.Evidence, ModeAuto, true, true); err != nil {
		t.Fatal(err)
	}
	if closeCalls != 0 || f.storedProposal(t, stale.ID, proposal).State != db.TodoReconcileProposalConfirmed {
		t.Fatalf("completed todo left proposal proposed or invoked close: close=%d", closeCalls)
	}
}

func TestPostgresCompatibilityAutomaticCloseRejectsStaleReopen(t *testing.T) {
	f := newCompatFixture(t)
	proposal := f.createProposal(t, "todo_stale_reopen")
	stale := *f.todo(t, "todo_stale_reopen")
	done := true
	if _, err := f.first.EditTodo(context.Background(), stale.ID, db.TodoEdit{Done: &done}, f.now); err != nil {
		t.Fatal(err)
	}
	done = false
	if _, err := f.first.EditTodo(context.Background(), stale.ID, db.TodoEdit{Done: &done}, f.now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	closeCalls := 0
	auto := newReconciler(f.two, config{Now: func() time.Time { return f.now.Add(2 * time.Minute) },
		Snapshot: func(context.Context, db.TodoRow) (Snapshot, error) { return Snapshot{}, nil },
		Close: func(context.Context, string, string, time.Time, db.TodoProtectionGuard) (bool, error) {
			closeCalls++
			return false, nil
		}})
	if _, err := auto.apply(context.Background(), stale, proposal.Evidence, ModeAuto, true, true); err != nil {
		t.Fatal(err)
	}
	if closeCalls != 0 || f.storedProposal(t, stale.ID, proposal).State != db.TodoReconcileProposalProposed || f.todo(t, stale.ID).DoneAt != nil {
		t.Fatal("stale pre-reopen snapshot closed the new round")
	}
}

func TestPostgresCompatibilityAutomaticCloseReloadsDynamicProtection(t *testing.T) {
	f := newCompatFixture(t)
	proposal := f.createProposal(t, "todo_dynamic_protection")
	stale := *f.todo(t, "todo_dynamic_protection")
	var snapshots atomic.Int32
	auto := newReconciler(f.two, config{Now: func() time.Time { return f.now },
		Snapshot: func(context.Context, db.TodoRow) (Snapshot, error) {
			if snapshots.Add(1) == 1 {
				return Snapshot{}, nil
			}
			// A child attached after the first autoProtection must suppress the later close.
			return Snapshot{OpenChildren: true}, nil
		},
		Close: func(context.Context, string, string, time.Time, db.TodoProtectionGuard) (bool, error) {
			t.Fatal("dynamic OpenChildren protection was lost")
			return false, nil
		}})
	if _, err := auto.apply(context.Background(), stale, proposal.Evidence, ModeAuto, true, true); err != nil {
		t.Fatal(err)
	}
	if snapshots.Load() < 2 || f.storedProposal(t, stale.ID, proposal).State != db.TodoReconcileProposalProposed {
		t.Fatal("automatic close did not recompute protection after locking")
	}
}

func TestPostgresCompatibilityDynamicProtectionAtCloseBoundary(t *testing.T) {
	f := newCompatFixture(t)
	proposal := f.createProposal(t, "todo_close_boundary")
	var snapshots, closeCalls atomic.Int32
	auto := newReconciler(f.two, config{Now: func() time.Time { return f.now },
		Snapshot: func(context.Context, db.TodoRow) (Snapshot, error) {
			// The first and post-lock probes see no child. The child arrives before the close write boundary.
			if snapshots.Add(1) <= 2 {
				return Snapshot{}, nil
			}
			return Snapshot{OpenChildren: true}, nil
		},
		Close: func(_ context.Context, _, _ string, _ time.Time, closeGuard db.TodoProtectionGuard) (bool, error) {
			closeCalls.Add(1)
			// Execute the guard exactly as autoDoneTodoWithGuard does before its database write.
			return false, closeGuard(context.Background(), nil, db.TodoRow{})
		}})
	if _, err := auto.apply(context.Background(), *f.todo(t, "todo_close_boundary"), proposal.Evidence, ModeAuto, true, true); err != nil {
		t.Fatal(err)
	}
	if closeCalls.Load() != 1 || snapshots.Load() < 3 || f.todo(t, "todo_close_boundary").DoneAt != nil ||
		f.storedProposal(t, "todo_close_boundary", proposal).State != db.TodoReconcileProposalConfirmed {
		t.Fatalf("close=%d snapshots=%d", closeCalls.Load(), snapshots.Load())
	}
}
