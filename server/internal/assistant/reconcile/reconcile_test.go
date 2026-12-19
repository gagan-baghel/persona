package reconcile

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/wireids"
)

type fakeStore struct {
	mu            sync.Mutex
	decisionMu    sync.Mutex
	todos         map[string]db.TodoRow
	blockers      map[string][]db.TodoBlockerRow
	observations  map[string][]db.TodoPRMergeObservation
	proposals     map[string]db.TodoReconcileProposal
	byID          map[string]string
	blockerErr    error
	observedErr   error
	proposalErr   error
	decideErr     error
	markErr       error
	recipientMark []string
}

func newFakeStore(row db.TodoRow) *fakeStore {
	return &fakeStore{todos: map[string]db.TodoRow{row.ID: row}, blockers: map[string][]db.TodoBlockerRow{},
		observations: map[string][]db.TodoPRMergeObservation{}, proposals: map[string]db.TodoReconcileProposal{}, byID: map[string]string{}}
}

func (f *fakeStore) GetTodo(_ context.Context, id string) (*db.TodoRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.todos[id]
	if !ok {
		return nil, db.ErrTodoNotFound
	}
	copy := row
	return &copy, nil
}

func (f *fakeStore) ListTodoBlockersByTodo(_ context.Context, todoID string) ([]db.TodoBlockerRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]db.TodoBlockerRow(nil), f.blockers[todoID]...), f.blockerErr
}

func (f *fakeStore) ListTodoPRMergeObservations(_ context.Context, todoID string) ([]db.TodoPRMergeObservation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]db.TodoPRMergeObservation(nil), f.observations[todoID]...), f.observedErr
}

func proposalKey(todoID, fingerprint string) string { return todoID + "\x00" + fingerprint }

func (f *fakeStore) TodoReconcileProposalByFingerprint(_ context.Context, todoID, fingerprint string) (*db.TodoReconcileProposal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.proposals[proposalKey(todoID, fingerprint)]
	if !ok {
		return nil, nil
	}
	copy := row
	return &copy, f.proposalErr
}

func (f *fakeStore) TodoReconcileProposalByID(_ context.Context, todoID, id string) (*db.TodoReconcileProposal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key, ok := f.byID[todoID+"\x00"+id]
	if !ok {
		return nil, db.ErrTodoReconcileProposalNotFound
	}
	row := f.proposals[key]
	copy := row
	return &copy, f.proposalErr
}

func (f *fakeStore) LockTodoReconcileDecision(context.Context, string, string) (func(), error) {
	f.decisionMu.Lock()
	return f.decisionMu.Unlock, nil
}

func (f *fakeStore) CreateTodoReconcileProposal(_ context.Context, p db.TodoReconcileProposal) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.proposalErr != nil {
		return false, f.proposalErr
	}
	key := proposalKey(p.TodoID, p.EvidenceFingerprint)
	if _, exists := f.proposals[key]; exists {
		return false, nil
	}
	p.Payload = append(json.RawMessage(nil), p.Payload...)
	f.proposals[key] = p
	f.byID[p.TodoID+"\x00"+p.ID] = key
	return true, nil
}

func (f *fakeStore) DecideTodoReconcileProposal(_ context.Context, todoID, id, from, to string, at time.Time) (*db.TodoReconcileProposal, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.decideErr != nil {
		return nil, false, f.decideErr
	}
	key, ok := f.byID[todoID+"\x00"+id]
	if !ok {
		return nil, false, db.ErrTodoReconcileProposalNotFound
	}
	row := f.proposals[key]
	changed := row.State == from
	if changed {
		row.State, row.DecidedAt = to, &at
		f.proposals[key] = row
	}
	copy := row
	return &copy, changed, f.proposalErr
}

func (f *fakeStore) ListTodoReconcileProposals(_ context.Context, todoID, state string) ([]db.TodoReconcileProposal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []db.TodoReconcileProposal
	for _, row := range f.proposals {
		if row.TodoID == todoID && row.State == state {
			out = append(out, row)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, f.proposalErr
}

func (f *fakeStore) MarkTodoRecipientInvalid(_ context.Context, id string, _ time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.markErr != nil {
		return false, f.markErr
	}
	row := f.todos[id]
	if row.DoneAt != nil || row.LifecycleState == db.ItemLifecycleRecipientInvalid {
		return false, nil
	}
	row.LifecycleState = db.ItemLifecycleRecipientInvalid
	f.todos[id] = row
	f.recipientMark = append(f.recipientMark, id)
	return true, nil
}

func (f *fakeStore) proposal(t *testing.T) Proposal {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.proposals) != 1 {
		t.Fatalf("proposals = %d, want 1", len(f.proposals))
	}
	for _, row := range f.proposals {
		p, err := proposalFromRow(&row)
		if err != nil {
			t.Fatal(err)
		}
		return *p
	}
	return Proposal{}
}

type closeCall struct {
	todoID, reason string
	work           time.Time
}

type harness struct {
	store       *fakeStore
	reconciler  *Reconciler
	closes      []closeCall
	snapshot    Snapshot
	snapshotErr error
	closeErr    error
}

func newHarness(row db.TodoRow, now time.Time) *harness {
	h := &harness{store: newFakeStore(row)}
	h.reconciler = newReconciler(h.store, config{Now: func() time.Time { return now },
		Snapshot: func(context.Context, db.TodoRow) (Snapshot, error) { return h.snapshot, h.snapshotErr },
		Close: func(ctx context.Context, id, reason string, work time.Time, closeGuard db.TodoProtectionGuard) (bool, error) {
			if err := closeGuard(ctx, nil, db.TodoRow{ID: id}); err != nil {
				return false, err
			}
			h.closes = append(h.closes, closeCall{todoID: id, reason: reason, work: work})
			if h.closeErr != nil {
				return false, h.closeErr
			}
			row := h.store.todos[id]
			if row.DoneAt != nil || row.ReopenedAt != nil && !row.ReopenedAt.Before(work) {
				return false, nil
			}
			row.DoneAt, row.DoneBy, row.DoneReason = &now, db.DoneByAuto, reason
			h.store.todos[id] = row
			return true, nil
		}})
	return h
}

func (h *harness) attestation(todoID string) ExternalAttestation {
	return ExternalAttestation{TodoID: wireids.TodoID(todoID), Source: "workflow", ExternalRef: "run-1", ProofURL: "https://proof.example/run-1",
		Grade: GradeA, Summary: "The external workflow completed", ObservedAt: h.reconciler.now().Add(-time.Hour)}
}

func (h *harness) assertNoAction(t *testing.T) {
	t.Helper()
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	if len(h.store.proposals) != 0 || len(h.closes) != 0 || len(h.store.recipientMark) != 0 {
		t.Fatalf("unexpected action: proposals=%d closes=%d recipient=%v", len(h.store.proposals), len(h.closes), h.store.recipientMark)
	}
	for _, row := range h.store.todos {
		if row.DoneAt != nil {
			t.Fatalf("todo %s was closed at %v", row.ID, row.DoneAt)
		}
	}
}

func TestWeakAndInconclusiveEvidenceHasZeroChange(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	for _, grade := range []Grade{GradeB, GradeC} {
		t.Run("grade_"+string(grade), func(t *testing.T) {
			h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
			in := h.attestation("todo_1")
			in.Grade = grade
			proposal, err := h.reconciler.ExternalAttestation(context.Background(), ModeAuto, true, in)
			if err != nil || proposal != nil {
				t.Fatalf("proposal=%+v err=%v", proposal, err)
			}
			h.assertNoAction(t)
		})
	}
	for _, tc := range []struct {
		name string
		err  error
		fact PRFact
	}{
		{name: "probe error", err: errors.New("cache read failed")},
		{name: "probe timeout", err: context.DeadlineExceeded},
		{name: "pending", fact: PRFact{URL: "https://forge.example/pr/1", State: "pending", ObservedAt: now}},
		{name: "unknown", fact: PRFact{URL: "https://forge.example/pr/1", State: "unknown"}},
		{name: "open", fact: PRFact{URL: "https://forge.example/pr/1", State: "open", ObservedAt: now}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
			h.snapshotErr = tc.err
			h.snapshot.PR = []PRFact{tc.fact}
			if err := h.reconciler.Reconcile(context.Background(), h.store.todos["todo_1"], ModeAuto, true); err != nil {
				t.Fatal(err)
			}
			h.assertNoAction(t)
		})
	}
}

func TestPR2ANeverAutoAssociatesConversationClaims(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ name, source, summary string }{
		{name: "non owner utterance", source: "owner_utterances", summary: "A non-owner said it was handled"},
		{name: "utterance before todo", source: "owner_utterances", summary: "An owner utterance predates CreatedAt"},
		{name: "ambiguous open todos", source: "assistant_feed", summary: "The same words match two open todos"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
			in := h.attestation("todo_1")
			in.Grade, in.Kind, in.Source, in.Summary = GradeB, Kind("owner_utterance"), tc.source, tc.summary
			proposal, err := h.reconciler.ExternalAttestation(context.Background(), ModeAuto, true, in)
			if err != nil || proposal != nil {
				t.Fatalf("PR2a accepted conversational evidence: %+v, %v", proposal, err)
			}
			h.assertNoAction(t)
		})
	}
}

func TestProtectedGradeANeverAutoCloses(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name        string
		id          string
		lifecycle   bool
		snapshot    Snapshot
		snapshotErr error
		blockerErr  error
		blockers    []db.TodoBlockerRow
	}{
		{name: "irreversible", snapshot: Snapshot{WhyOwner: "irreversible"}},
		{name: "visible to others", snapshot: Snapshot{WhyOwner: "visible_to_others"}},
		{name: "lifecycle protected", lifecycle: true},
		{name: "ask todo", id: "todo_ask_1"},
		{name: "outside decision prefix", id: "todo_od_1"},
		{name: "outside backing pending", snapshot: Snapshot{OutsidePending: true}},
		{name: "pending accept", snapshot: Snapshot{PendingAccept: true}},
		{name: "review user check", snapshot: Snapshot{ReviewState: "user_check"}},
		{name: "review needs user", snapshot: Snapshot{ReviewState: "needs_user"}},
		{name: "unverified criteria", snapshot: Snapshot{UnverifiedCriteria: true}},
		{name: "unfinished child", snapshot: Snapshot{OpenChildren: true}},
		{name: "active blocker", blockers: []db.TodoBlockerRow{{ID: "active", State: db.TodoBlockerStateActive}}},
		{name: "protection blocker read failure", blockerErr: errors.New("protection blockers unavailable")},
		{name: "todo snapshot unreadable", snapshotErr: errors.New("todo snapshot unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := tc.id
			if id == "" {
				id = "todo_1"
			}
			h := newHarness(db.TodoRow{ID: id, CreatedAt: now.Add(-2 * time.Hour), LifecycleProtected: tc.lifecycle}, now)
			h.snapshot, h.snapshotErr = tc.snapshot, tc.snapshotErr
			h.store.blockerErr = tc.blockerErr
			h.store.blockers[id] = tc.blockers
			proposal, err := h.reconciler.ExternalAttestation(context.Background(), ModeAuto, true, h.attestation(id))
			if err != nil || proposal == nil || proposal.State != db.TodoReconcileProposalProposed {
				t.Fatalf("proposal=%+v err=%v", proposal, err)
			}
			if len(h.closes) != 0 || h.store.todos[id].DoneAt != nil {
				t.Fatalf("protected item auto-closed: %+v", h.closes)
			}
		})
	}
}

func TestObserveRepairAndSubswitchNeverSilentlyClose(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name         string
		mode         string
		subSwitch    bool
		wantProposal bool
	}{
		{name: "observe", mode: ModeObserve, subSwitch: true},
		{name: "off", mode: ModeOff, subSwitch: true},
		{name: "repair", mode: ModeRepair, subSwitch: true, wantProposal: true},
		{name: "auto without grade A sub-switch", mode: ModeAuto, wantProposal: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
			proposal, err := h.reconciler.ExternalAttestation(context.Background(), tc.mode, tc.subSwitch, h.attestation("todo_1"))
			if err != nil || (proposal != nil) != tc.wantProposal {
				t.Fatalf("proposal=%+v err=%v", proposal, err)
			}
			if len(h.closes) != 0 || h.store.todos["todo_1"].DoneAt != nil {
				t.Fatalf("silent close: %+v", h.closes)
			}
			if len(h.store.proposals) != 0 && !tc.wantProposal {
				t.Fatal("inactive mode persisted a proposal")
			}
		})
	}
}

func TestAutoGradeACloseEvidenceAndReopenAntiLoop(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
	proposal, err := h.reconciler.ExternalAttestation(context.Background(), ModeAuto, true, h.attestation("todo_1"))
	if err != nil || proposal == nil {
		t.Fatalf("proposal=%+v err=%v", proposal, err)
	}
	row := h.store.todos["todo_1"]
	if len(h.closes) != 1 || row.DoneAt == nil || row.DoneBy != db.DoneByAuto {
		t.Fatalf("row=%+v closes=%+v", row, h.closes)
	}
	for _, part := range []string{"grade=A", "kind=external_completed", "source=workflow", "run-1", "https://proof.example/run-1", "observed_at=", "closed_at="} {
		if !strings.Contains(row.DoneReason, part) {
			t.Fatalf("done_reason %q lacks %q", row.DoneReason, part)
		}
	}
	if got := h.store.proposal(t).State; got != db.TodoReconcileProposalConfirmed {
		t.Fatalf("proposal state=%q", got)
	}
	reopened := now.Add(time.Minute)
	row.DoneAt, row.DoneBy, row.DoneReason, row.ReopenedAt = nil, "", "", &reopened
	h.store.todos[row.ID] = row
	// A later observation has the same fingerprint because time is intentionally not evidence identity.
	in := h.attestation(row.ID)
	in.ObservedAt = reopened.Add(time.Minute)
	again, err := h.reconciler.ExternalAttestation(context.Background(), ModeAuto, true, in)
	if err != nil || again != nil || len(h.closes) != 1 || len(h.store.proposals) != 1 || h.store.todos[row.ID].DoneAt != nil {
		t.Fatalf("same fingerprint re-closed: proposal=%+v err=%v closes=%d row=%+v", again, err, len(h.closes), h.store.todos[row.ID])
	}
}
