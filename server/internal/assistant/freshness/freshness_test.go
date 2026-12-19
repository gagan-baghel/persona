package freshness

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

var unitNow = time.Date(2026, 12, 5, 15, 0, 0, 0, time.UTC)

type fakeStore struct {
	mu         sync.Mutex
	row        *db.TodoRow
	stage      json.RawMessage
	blockers   []db.TodoBlockerRow
	machineIDs []string
	records    map[string]db.TodoFreshnessSignal
	list       []db.TodoFreshnessSignal
	getErr     error
	stageErr   error
	blockerErr error
	recordErr  error
	listErr    error
	machineErr error
	writes     int
}

func newFakeStore(row *db.TodoRow) *fakeStore {
	return &fakeStore{row: row, stage: json.RawMessage(`{}`), records: map[string]db.TodoFreshnessSignal{}}
}

func (f *fakeStore) GetTodo(_ context.Context, id string) (*db.TodoRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.row == nil || f.row.ID != id {
		return nil, db.ErrTodoNotFound
	}
	row := *f.row
	if f.row.ExternalRun != nil {
		run := *f.row.ExternalRun
		row.ExternalRun = &run
	}
	return &row, nil
}

func (f *fakeStore) TodoStageSnapshot(_ context.Context, _ string) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append(json.RawMessage(nil), f.stage...), f.stageErr
}

func (f *fakeStore) ListTodoBlockersByTodo(_ context.Context, _ string) ([]db.TodoBlockerRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]db.TodoBlockerRow(nil), f.blockers...), f.blockerErr
}

func (f *fakeStore) RecordTodoFreshnessSignal(_ context.Context, signal db.TodoFreshnessSignal) (db.TodoFreshnessSignal, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.recordErr != nil {
		return db.TodoFreshnessSignal{}, false, f.recordErr
	}
	key := signal.SourceKind + "\x00" + signal.SourceRef
	current, found := f.records[key]
	if found && (current.Fingerprint == signal.Fingerprint || signal.ObservedAt.Before(current.ObservedAt)) {
		return current, false, nil
	}
	f.writes++
	signal.Payload = append(json.RawMessage(nil), signal.Payload...)
	f.records[key] = signal
	return signal, true, nil
}

func (f *fakeStore) ListTodoFreshnessSignals(_ context.Context, _ string, _ int) ([]db.TodoFreshnessSignal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]db.TodoFreshnessSignal(nil), f.list...), f.listErr
}

func (f *fakeStore) ListOpenTodoIDsForResponsibleMachine(_ context.Context, _ string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.machineIDs...), f.machineErr
}

func (f *fakeStore) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.writes, 0
}

type fakeSink struct {
	mu        sync.Mutex
	proposals []db.TodoCloseProposal
	err       error
}

func (f *fakeSink) ProposeTodoClose(_ context.Context, proposal db.TodoCloseProposal) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.proposals = append(f.proposals, proposal)
	return f.err
}

func externalRow(status assistantwire.TodoExternalRunStatus, at time.Time) *db.TodoRow {
	return &db.TodoRow{ID: "todo_fresh", Title: "owner title", DoneAt: nil, ExternalRun: &assistantwire.TodoExternalRun{
		Source: "workflow", RunID: "run-1", Status: status, UpdatedAt: at, Summary: "started", URL: "https://example.test/run-1"}}
}

func TestExternalRunHeartbeatIsNotMaterial(t *testing.T) {
	store := newFakeStore(externalRow(assistantwire.TodoExternalRunStatusRunning, unitNow.Add(-time.Minute)))
	observer := New(store, nil)
	review, err := observer.Refresh(context.Background(), "todo_fresh", unitNow)
	if err != nil || !review.KeepActive {
		t.Fatalf("first review = %+v, err %v", review, err)
	}
	store.row.ExternalRun.UpdatedAt = unitNow
	review, err = observer.Refresh(context.Background(), "todo_fresh", unitNow)
	if err != nil {
		t.Fatalf("heartbeat review = %+v, err %v", review, err)
	}
	if writes, wakes := store.counts(); writes != 1 || wakes != 0 {
		t.Fatalf("heartbeat wrote %d rows and %d wakes, want one row and no duplicate wake", writes, wakes)
	}
	store.row.ExternalRun.Summary = "tests passed"
	store.row.ExternalRun.UpdatedAt = unitNow.Add(time.Minute)
	review, err = observer.Refresh(context.Background(), "todo_fresh", unitNow.Add(time.Minute))
	if err != nil {
		t.Fatalf("material review = %+v, err %v", review, err)
	}
	if writes, wakes := store.counts(); writes != 2 || wakes != 0 {
		t.Fatalf("material change wrote %d rows and %d wakes, want two rows and no duplicate wake", writes, wakes)
	}
}

func TestCachedPRPollTimeIsNotMaterial(t *testing.T) {
	store := newFakeStore(&db.TodoRow{ID: "todo_fresh"})
	pr := cachedPR{URL: "https://github.com/nwverse/persona/pull/1", State: "open", Checks: "passing", Review: "approved",
		HeadOID: "head-a", CheckedAt: unitNow.Add(-2 * time.Minute)}
	stage, _ := json.Marshal(stageSnapshot{PRStatus: &pr})
	store.stage = stage
	observer := New(store, nil)
	if _, err := observer.Refresh(context.Background(), "todo_fresh", unitNow); err != nil {
		t.Fatal(err)
	}
	pr.CheckedAt = unitNow.Add(-time.Minute)
	stage, _ = json.Marshal(stageSnapshot{PRStatus: &pr})
	store.stage = stage
	review, err := observer.Refresh(context.Background(), "todo_fresh", unitNow)
	if err != nil || !review.KeepActive {
		t.Fatalf("same-facts poll = %+v, err %v", review, err)
	}
	if writes, wakes := store.counts(); writes != 1 || wakes != 0 {
		t.Fatalf("same-facts poll counts = %d/%d", writes, wakes)
	}
	pr.HeadOID = "head-b"
	pr.CheckedAt = unitNow
	stage, _ = json.Marshal(stageSnapshot{PRStatus: &pr})
	store.stage = stage
	review, err = observer.Refresh(context.Background(), "todo_fresh", unitNow)
	if err != nil {
		t.Fatalf("head advance = %+v, err %v", review, err)
	}
	if writes, wakes := store.counts(); writes != 2 || wakes != 0 {
		t.Fatalf("head advance counts = %d/%d", writes, wakes)
	}
}

func TestCachedPRSkipsBlankURLsWithoutPoisoningValidSignals(t *testing.T) {
	store := newFakeStore(&db.TodoRow{ID: "todo_fresh"})
	validURL := "https://github.com/nwverse/persona/pull/valid"
	stage, err := json.Marshal(stageSnapshot{Earlier: map[string]cachedPR{
		" \t\n":  {URL: " \t\n", State: "open", CheckedAt: unitNow.Add(-time.Minute)},
		validURL: {URL: validURL, State: "open", Checks: "passing", HeadOID: "head-valid", CheckedAt: unitNow.Add(-time.Minute)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	store.stage = stage
	review, err := New(store, nil).Refresh(context.Background(), "todo_fresh", unitNow)
	if err != nil || !review.KeepActive {
		t.Fatalf("blank URL poisoned valid refresh: review %+v, err %v", review, err)
	}
	if writes, wakes := store.counts(); writes != 1 || wakes != 0 {
		t.Fatalf("blank URL refresh wrote %d rows/%d wakes, want one valid PR only", writes, wakes)
	}
	if _, found := store.records[db.TodoFreshnessSourcePRStatus+"\x00"+validURL]; !found {
		t.Fatalf("valid PR signal missing: %+v", store.records)
	}
	if _, found := store.records[db.TodoFreshnessSourcePRStatus+"\x00"]; found {
		t.Fatal("blank PR URL was recorded")
	}
}

func TestSourceFailuresAreInconclusiveAndWriteNothing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		apply func(*fakeStore)
	}{
		{name: "todo", apply: func(f *fakeStore) { f.getErr = errors.New("read timeout") }},
		{name: "stage", apply: func(f *fakeStore) { f.stageErr = errors.New("read timeout") }},
		{name: "blockers", apply: func(f *fakeStore) { f.blockerErr = errors.New("read timeout") }},
		{name: "record", apply: func(f *fakeStore) { f.recordErr = errors.New("write timeout") }},
		{name: "invalid stage", apply: func(f *fakeStore) { f.stage = json.RawMessage(`{"pr_status":`) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newFakeStore(externalRow(assistantwire.TodoExternalRunStatusRunning, unitNow))
			tc.apply(store)
			review, err := New(store, nil).Refresh(context.Background(), "todo_fresh", unitNow)
			if err == nil || review.KeepActive {
				t.Fatalf("review = %+v, err %v", review, err)
			}
			if writes, wakes := store.counts(); writes != 0 || wakes != 0 {
				t.Fatalf("inconclusive source wrote %d rows/%d wakes", writes, wakes)
			}
		})
	}
}

func TestFutureSourceIsRejectedBeforeAnySourceWrite(t *testing.T) {
	store := newFakeStore(externalRow(assistantwire.TodoExternalRunStatusRunning, unitNow.Add(time.Hour)))
	resolved := unitNow.Add(-time.Minute)
	store.blockers = []db.TodoBlockerRow{{ID: "edge-1", TodoID: "todo_fresh", Kind: "todo_done", TargetRef: "todo_up",
		State: db.TodoBlockerStateSatisfied, ResolvedAt: &resolved}}
	review, err := New(store, nil).Refresh(context.Background(), "todo_fresh", unitNow)
	if err == nil || review.KeepActive {
		t.Fatalf("future review = %+v, err %v", review, err)
	}
	if writes, wakes := store.counts(); writes != 0 || wakes != 0 {
		t.Fatalf("future source wrote %d rows/%d wakes", writes, wakes)
	}
}

func TestRecoverySignalsNeverProposeClosure(t *testing.T) {
	resolved := unitNow.Add(-time.Minute)
	store := newFakeStore(&db.TodoRow{ID: "todo_fresh"})
	store.blockers = []db.TodoBlockerRow{{ID: "edge-1", TodoID: "todo_fresh", Kind: "pr_merged", TargetRef: "https://example.test/pr/1",
		State: db.TodoBlockerStateSatisfied, ResolvedAt: &resolved, EdgeEpoch: 2}}
	sink := &fakeSink{}
	review, err := New(store, sink).Refresh(context.Background(), "todo_fresh", unitNow)
	if err != nil || !review.KeepActive {
		t.Fatalf("blocker review = %+v, err %v", review, err)
	}
	if len(sink.proposals) != 0 {
		t.Fatalf("blocker resolution proposed closure: %+v", sink.proposals)
	}
	store.machineIDs = []string{"todo_fresh"}
	beforeWrites, _ := store.counts()
	if err := ObserveMachineOnline(context.Background(), store, "mac-1", unitNow); err != nil {
		t.Fatal(err)
	}
	if writes, wakes := store.counts(); writes != beforeWrites+1 || wakes != 0 {
		t.Fatalf("machine recovery wrote %d rows/%d wakes", writes, wakes)
	}
	if got := store.records[db.TodoFreshnessSourceMachineOnline+"\x00mac-1"].SourceKind; got != db.TodoFreshnessSourceMachineOnline {
		t.Fatalf("machine signal kind = %q", got)
	}
	if len(sink.proposals) != 0 {
		t.Fatal("machine recovery proposed closure")
	}
}

func TestOnlyRecentExternalRunDoneGetsGradeAProposal(t *testing.T) {
	store := newFakeStore(externalRow(assistantwire.TodoExternalRunStatusDone, unitNow.Add(-time.Minute)))
	sink := &fakeSink{}
	observer := New(store, sink)
	if _, err := observer.Refresh(context.Background(), "todo_fresh", unitNow); err != nil {
		t.Fatal(err)
	}
	if len(sink.proposals) != 1 {
		t.Fatalf("proposals = %+v", sink.proposals)
	}
	proposal := sink.proposals[0]
	if proposal.Grade != "A" || proposal.Evidence != "external_run_done" || proposal.TodoID != "todo_fresh" {
		t.Fatalf("proposal = %+v", proposal)
	}
	if _, err := observer.Refresh(context.Background(), "todo_fresh", unitNow); err != nil {
		t.Fatal(err)
	}
	if len(sink.proposals) != 1 {
		t.Fatal("same terminal observation proposed twice")
	}

	historical := newFakeStore(externalRow(assistantwire.TodoExternalRunStatusDone, unitNow.Add(-48*time.Hour)))
	historicalSink := &fakeSink{}
	review, err := New(historical, historicalSink).Refresh(context.Background(), "todo_fresh", unitNow)
	if err != nil || review.KeepActive || len(historicalSink.proposals) != 0 {
		t.Fatalf("historical review = %+v, proposals %+v, err %v", review, historicalSink.proposals, err)
	}
}

func TestRunningRunKeepsActiveAndHistoricalProgressDoesNot(t *testing.T) {
	running := newFakeStore(externalRow(assistantwire.TodoExternalRunStatusRunning, unitNow.Add(-48*time.Hour)))
	review, err := New(running, nil).Refresh(context.Background(), "todo_fresh", unitNow)
	if err != nil || !review.KeepActive {
		t.Fatalf("old running review = %+v, err %v", review, err)
	}
}

func TestJourneyProjectionOmitsFingerprint(t *testing.T) {
	store := newFakeStore(&db.TodoRow{ID: "todo_fresh"})
	store.list = []db.TodoFreshnessSignal{{TodoID: "todo_fresh", SourceKind: db.TodoFreshnessSourcePRStatus,
		SourceRef: "https://example.test/pr/1", Summary: "PR advanced", Fingerprint: "internal", ObservedAt: unitNow,
		MaterialChangedAt: unitNow, Payload: json.RawMessage(`{"state":"open"}`)}}
	var journey assistantwire.TodoJourney
	if err := ProjectJourney(context.Background(), store, "todo_fresh", &journey); err != nil {
		t.Fatal(err)
	}
	if len(journey.FreshnessSignals) != 1 || journey.FreshnessSignals[0].Summary != "PR advanced" {
		t.Fatalf("journey = %+v", journey)
	}
	raw, err := json.Marshal(journey.FreshnessSignals[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"source_kind":"pr_status","source_ref":"https://example.test/pr/1","summary":"PR advanced","observed_at":"2026-12-05T15:00:00Z","material_changed_at":"2026-12-05T15:00:00Z"}` {
		t.Fatalf("journey JSON = %s", raw)
	}
	store.listErr = errors.New("read failed")
	if err := ProjectJourney(context.Background(), store, "todo_fresh", &journey); err == nil {
		t.Fatal("projection hid a source read error")
	}
}
