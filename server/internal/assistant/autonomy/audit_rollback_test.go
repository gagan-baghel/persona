package autonomy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/externalsourcestore"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

type memSettingStore struct {
	mu   sync.Mutex
	vals map[string][]byte
}

func newMemSettingStore() *memSettingStore {
	return &memSettingStore{vals: map[string][]byte{}}
}

func (m *memSettingStore) Setting(_ context.Context, key string, out any) (bool, error) {
	m.mu.Lock()
	raw, ok := m.vals[key]
	m.mu.Unlock()
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, out)
}

func (m *memSettingStore) PutSetting(_ context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.vals[key] = raw
	m.mu.Unlock()
	return nil
}

func TestAuditPersistenceFilteringAndBounds(t *testing.T) {
	ctx := context.Background()
	st := newMemSettingStore()
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	seq := 0
	eng := NewEngine().WithClock(func() time.Time {
		now = now.Add(time.Second)
		return now
	}).WithIDGenerator(func() assistantwire.AutonomousAuditID {
		seq++
		return assistantwire.AutonomousAuditID("aut_" + string(rune('a'+seq%26)) + "_" + time.Unix(int64(seq), 0).UTC().Format("150405"))
	})

	mainCaller := EvaluateCaller(NewCallerContext(settings.OrchestrationAutonomous, "srv", "main-1").WithRoles(true, false, false, false))
	leadCaller := EvaluateCaller(NewCallerContext(settings.OrchestrationAutonomous, "srv", "lead-1").WithRoles(false, true, false, false))

	spec, bs, as, err := NewSettingsRollbackSpec([]byte(`{"task_lessons":false}`), []byte(`{"task_lessons":true}`), nil, nil)
	if err != nil || spec == nil {
		t.Fatalf("NewSettingsRollbackSpec failed: spec=%v err=%v", spec, err)
	}
	e1, err := eng.Record(ctx, st, NewAuditInput(mainCaller, assistantwire.AutonomousActionPersonaSettings, "persona_settings", "assistant.task_lessons", "enable task_lessons").
		WithBeforeAfter(bs, as).WithRollback(spec))
	if err != nil {
		t.Fatal(err)
	}
	if !e1.Reversible || e1.RollbackState != assistantwire.AutonomousRollbackAvailable || e1.CallerRole != assistantwire.AutonomousCallerMain {
		t.Fatalf("unexpected entry e1: %+v", e1)
	}

	e2, err := eng.Record(ctx, st, NewAuditInput(leadCaller, assistantwire.AutonomousActionTaskPlan, "task_plan", "plan_1", "srv:/repo").
		WithBeforeAfter("plan_card", "started 1 task(s)"))
	if err != nil {
		t.Fatal(err)
	}
	if e2.Reversible || e2.RollbackState != assistantwire.AutonomousRollbackUnsupported {
		t.Fatalf("unexpected entry e2: %+v", e2)
	}

	// Newest-first ordering & persistence across fresh Engine instance.
	reloaded := NewEngine()
	list, err := reloaded.List(ctx, st, NewListFilter(10))
	if err != nil || list.Total != 2 || len(list.Entries) != 2 {
		t.Fatalf("List = %+v, %v", list, err)
	}
	if list.Entries[0].ID != e2.ID || list.Entries[1].ID != e1.ID {
		t.Fatalf("expected newest-first [%s, %s], got [%s, %s]", e2.ID, e1.ID, list.Entries[0].ID, list.Entries[1].ID)
	}

	// Filters work independently and in combination.
	revOnly, err := reloaded.List(ctx, st, NewListFilter(10).WithReversible(true).WithCallerRole(assistantwire.AutonomousCallerMain))
	if err != nil || revOnly.Total != 1 || revOnly.Entries[0].ID != e1.ID {
		t.Fatalf("filtered list = %+v, %v", revOnly, err)
	}
}

func TestSettingsRollbackDirtyWriteIdempotencyAndNoReEscalation(t *testing.T) {
	ctx := context.Background()
	st := newMemSettingStore()
	eng := NewEngine()
	mainCaller := EvaluateCaller(NewCallerContext(settings.OrchestrationAutonomous, "srv", "main-1").WithRoles(true, false, false, false))

	// 1. Live settings with unset bool + int field mutated autonomously.
	var liveMu sync.Mutex
	liveSettings := []byte(`{"orchestration_policy":"autonomous","max_rework_rounds":2}`)
	afterSettings := []byte(`{"orchestration_policy":"autonomous","max_rework_rounds":4,"task_lessons":true}`)

	spec, bs, as, err := NewSettingsRollbackSpec(liveSettings, afterSettings, map[string]bool{"srv|/a|edit": true}, map[string]bool{"srv|/a|edit": true, "srv|/b|edit": true})
	if err != nil || spec == nil {
		t.Fatalf("spec=%v err=%v", spec, err)
	}
	liveSettings = append([]byte(nil), afterSettings...)
	liveTrust := map[string]bool{"srv|/a|edit": true, "srv|/b|edit": true}

	entry, err := eng.Record(ctx, st, NewAuditInput(mainCaller, assistantwire.AutonomousActionPersonaSettingsBatch, "persona_settings", "batch", "update settings & trust").
		WithBeforeAfter(bs, as).WithRollback(spec))
	if err != nil {
		t.Fatal(err)
	}

	var applyCalls atomic.Int32
	hooks := NewRollbackHooks(
		func(_ context.Context, edit ProfileRollback) error {
			liveMu.Lock()
			defer liveMu.Unlock()
			next, err := edit.Mutate(liveSettings)
			if err != nil {
				return err
			}
			applyCalls.Add(1)
			liveSettings = next
			return nil
		},
		func(_ context.Context, expectedAfter []string) error {
			liveMu.Lock()
			defer liveMu.Unlock()
			return CheckTrustAfter(liveTrust, expectedAfter)
		},
		func(_ context.Context, expectedAfter, restoreBefore []string) error {
			liveMu.Lock()
			defer liveMu.Unlock()
			return RestoreTrustSet(liveTrust, expectedAfter, restoreBefore)
		},
		nil, nil, nil, nil,
	)

	// 2. Dirty-write protection: concurrent edit to max_rework_rounds MUST reject rollback without mutating state.
	liveMu.Lock()
	liveSettings = []byte(`{"orchestration_policy":"autonomous","max_rework_rounds":5,"task_lessons":true}`)
	liveMu.Unlock()
	if _, err := eng.Rollback(ctx, st, entry.ID, hooks); !errors.Is(err, ErrRollbackConflict) {
		t.Fatalf("expected ErrRollbackConflict on dirty write, got %v", err)
	}
	if applyCalls.Load() != 0 {
		t.Fatalf("dirty write should not commit rollback, applyCalls=%d", applyCalls.Load())
	}

	// Restore expected after state and verify clean exact rollback (including deleting unset key task_lessons).
	liveMu.Lock()
	liveSettings = append([]byte(nil), afterSettings...)
	liveMu.Unlock()

	resp, err := eng.Rollback(ctx, st, entry.ID, hooks)
	if err != nil {
		t.Fatalf("clean rollback failed: %v", err)
	}
	if resp.Entry.RollbackState != assistantwire.AutonomousRollbackRolledBack || resp.Entry.RolledBackAt.IsZero() {
		t.Fatalf("unexpected rollback entry state: %+v", resp.Entry)
	}
	var decoded map[string]any
	if err := json.Unmarshal(liveSettings, &decoded); err != nil {
		t.Fatal(err)
	}
	if _, stillHasTaskLessons := decoded["task_lessons"]; stillHasTaskLessons {
		t.Fatalf("expected unset field task_lessons to be deleted on rollback, got %s", string(liveSettings))
	}
	if decoded["max_rework_rounds"] != float64(2) {
		t.Fatalf("expected max_rework_rounds=2 after rollback, got %v", decoded["max_rework_rounds"])
	}
	if len(liveTrust) != 1 || !liveTrust["srv|/a|edit"] {
		t.Fatalf("expected trust restored to {/a}, got %+v", liveTrust)
	}

	// 3. Duplicate rollback MUST be idempotently refused with ErrAlreadyRolledBack and zero extra writes.
	if _, err := eng.Rollback(ctx, st, entry.ID, hooks); !errors.Is(err, ErrAlreadyRolledBack) {
		t.Fatalf("expected ErrAlreadyRolledBack on second rollback, got %v", err)
	}
	if applyCalls.Load() != 1 {
		t.Fatalf("duplicate rollback triggered extra mutation: applyCalls=%d", applyCalls.Load())
	}

	// 4. Downgrading autonomous -> model_led MUST NOT be reversible back into autonomous.
	downgradeSpec, _, _, err := NewSettingsRollbackSpec(
		[]byte(`{"orchestration_policy":"autonomous"}`),
		[]byte(`{"orchestration_policy":"model_led"}`),
		nil, nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	if downgradeSpec != nil {
		t.Fatal("downgrade from autonomous must produce nil RollbackSpec to prevent rollback self-escalation")
	}
	if _, err := applySettingsDeltasRollback(
		[]byte(`{"orchestration_policy":"model_led"}`),
		[]settingsFieldDelta{{Key: "orchestration_policy", HadBefore: true, Before: json.RawMessage(`"autonomous"`), HadAfter: true, After: json.RawMessage(`"model_led"`)}},
	); !errors.Is(err, ErrRollbackEscalationForbidden) {
		t.Fatalf("expected ErrRollbackEscalationForbidden, got %v", err)
	}
}

func TestConcurrentRollbackRaceSafety(t *testing.T) {
	ctx := context.Background()
	st := newMemSettingStore()
	eng := NewEngine()
	mainCaller := EvaluateCaller(NewCallerContext(settings.OrchestrationAutonomous, "srv", "main-1").WithRoles(true, false, false, false))

	before := []byte(`{"kb_topics":true}`)
	after := []byte(`{"kb_topics":false}`)
	spec, _, _, err := NewSettingsRollbackSpec(before, after, nil, nil)
	if err != nil || spec == nil {
		t.Fatal(err)
	}
	entry, err := eng.Record(ctx, st, NewAuditInput(mainCaller, assistantwire.AutonomousActionPersonaSettings, "persona_settings", "assistant.kb_topics", "disable kb_topics").WithRollback(spec))
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	cur := append([]byte(nil), after...)
	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	var execCount atomic.Int32

	hooks := NewRollbackHooks(func(_ context.Context, edit ProfileRollback) error {
		select {
		case started <- struct{}{}:
		default:
		}
		<-gate
		mu.Lock()
		defer mu.Unlock()
		next, err := edit.Mutate(cur)
		if err != nil {
			return err
		}
		execCount.Add(1)
		cur = next
		return nil
	}, nil, nil, nil, nil, nil, nil)

	const workers = 6
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := eng.Rollback(ctx, st, entry.ID, hooks)
			errs <- err
		}()
	}
	<-started
	close(gate)
	wg.Wait()
	close(errs)

	successes := 0
	for err := range errs {
		if err == nil {
			successes++
		} else if !errors.Is(err, ErrRollbackConflict) && !errors.Is(err, ErrAlreadyRolledBack) {
			t.Fatalf("unexpected concurrent rollback error: %v", err)
		}
	}
	if successes != 1 || execCount.Load() != 1 {
		t.Fatalf("expected exactly 1 rollback execution, got successes=%d execCount=%d", successes, execCount.Load())
	}
}

type fakeWatchStore struct {
	mu      sync.Mutex
	watches map[assistantwire.ExternalWatchID]assistantwire.ExternalWatch
}

func (f *fakeWatchStore) ExternalWatch(_ context.Context, id assistantwire.ExternalWatchID) (assistantwire.ExternalWatch, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w, ok := f.watches[id]
	return w, ok, nil
}
func (f *fakeWatchStore) DeleteExternalWatch(_ context.Context, id assistantwire.ExternalWatchID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.watches, id)
	return nil
}
func (f *fakeWatchStore) SetExternalWatchStatus(_ context.Context, id assistantwire.ExternalWatchID, status assistantwire.ExternalWatchStatus, _ time.Time) (assistantwire.ExternalWatch, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w := f.watches[id]
	w.Status = status
	f.watches[id] = w
	return w, nil
}

type fakeExtSourceStore struct {
	stale bool
	calls []string
}

func (f *fakeExtSourceStore) ExternalSourcePolicies(context.Context, []assistantwire.ExternalRef, assistantwire.ExternalBindingID) ([]assistantwire.ExternalScopedPolicy, *assistantwire.ExternalBinding, error) {
	return nil, nil, nil
}
func (f *fakeExtSourceStore) CreateExternalBinding(_ context.Context, in assistantwire.ExternalBindingInput) (assistantwire.ExternalBinding, error) {
	f.calls = append(f.calls, "create")
	return assistantwire.ExternalBinding{ID: "bind_restored", ExternalBindingInput: in}, nil
}
func (f *fakeExtSourceStore) ChangeExternalBinding(_ context.Context, _ assistantwire.ExternalBinding, next *assistantwire.ExternalBindingInput) error {
	if f.stale {
		return externalsourcestore.ErrChangeStale
	}
	if next == nil {
		f.calls = append(f.calls, "delete")
	} else {
		f.calls = append(f.calls, "update")
	}
	return nil
}
func (f *fakeExtSourceStore) ChangeExternalSourcePolicy(context.Context, assistantwire.ExternalScopedPolicy, assistantwire.ExternalPolicy) error {
	if f.stale {
		return externalsourcestore.ErrChangeStale
	}
	f.calls = append(f.calls, "set_policy")
	return nil
}

func TestWatchAndExternalSourceRollbackDirtyWrite(t *testing.T) {
	ctx := context.Background()
	ws := &fakeWatchStore{watches: map[assistantwire.ExternalWatchID]assistantwire.ExternalWatch{
		"watch_1": {ID: "watch_1", Title: "Alerts", Status: assistantwire.ExternalWatchActive, OnMatch: assistantwire.ExternalWatchActionNotify},
	}}
	digest, err := DigestWatch(ws.watches["watch_1"])
	if err != nil {
		t.Fatal(err)
	}
	// Dirty write on watch title rejects rollback.
	ws.watches["watch_1"] = assistantwire.ExternalWatch{ID: "watch_1", Title: "Edited", Status: assistantwire.ExternalWatchActive, OnMatch: assistantwire.ExternalWatchActionNotify}
	if err := RollbackWatch(ctx, ws, "create", "watch_1", digest); !errors.Is(err, ErrRollbackConflict) {
		t.Fatalf("expected conflict on edited watch, got %v", err)
	}
	// Matching watch rolls back resume -> paused cleanly.
	ws.watches["watch_1"] = assistantwire.ExternalWatch{ID: "watch_1", Title: "Alerts", Status: assistantwire.ExternalWatchActive, OnMatch: assistantwire.ExternalWatchActionNotify}
	if err := RollbackWatch(ctx, ws, "resume", "watch_1", digest); err != nil {
		t.Fatalf("resume rollback failed: %v", err)
	}
	if ws.watches["watch_1"].Status != assistantwire.ExternalWatchPaused {
		t.Fatalf("expected paused after resume rollback, got %q", ws.watches["watch_1"].Status)
	}

	// External source CAS stale translates to ErrRollbackConflict.
	es := &fakeExtSourceStore{stale: true}
	afterRaw, _ := json.Marshal(assistantwire.ExternalBinding{ID: "bind_1"})
	afterDigest, _ := CanonicalDigest(afterRaw)
	if err := RollbackExternalSources(ctx, es, "create_binding", nil, afterRaw, afterDigest); !errors.Is(err, ErrRollbackConflict) {
		t.Fatalf("expected ErrRollbackConflict on stale external binding, got %v", err)
	}
	es.stale = false
	if err := RollbackExternalSources(ctx, es, "create_binding", nil, afterRaw, afterDigest); err != nil || len(es.calls) != 1 || es.calls[0] != "delete" {
		t.Fatalf("create_binding rollback failed: err=%v calls=%v", err, es.calls)
	}
}

func TestAutonomyAuditHTTPRoutes(t *testing.T) {
	ctx := context.Background()
	st := newMemSettingStore()
	eng := NewEngine()
	mainCaller := EvaluateCaller(NewCallerContext(settings.OrchestrationAutonomous, "srv", "main-1").WithRoles(true, false, false, false))

	cur := []byte(`{"task_lessons":true}`)
	spec, bs, as, _ := NewSettingsRollbackSpec([]byte(`{"task_lessons":false}`), cur, nil, nil)
	revEntry, err := eng.Record(ctx, st, NewAuditInput(mainCaller, assistantwire.AutonomousActionPersonaSettings, "persona_settings", "assistant.task_lessons", "enable").WithBeforeAfter(bs, as).WithRollback(spec))
	if err != nil {
		t.Fatal(err)
	}
	nonRevEntry, err := eng.Record(ctx, st, NewAuditInput(mainCaller, assistantwire.AutonomousActionParkWatch, "park_watch", "srv:cmd", "admitted"))
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	RegisterRoutes(func(pattern string, fn http.HandlerFunc) { mux.HandleFunc(pattern, fn) }, eng, func() SettingStore { return st }, func() RollbackHooks {
		return NewRollbackHooks(func(_ context.Context, edit ProfileRollback) error {
			next, err := edit.Mutate(cur)
			if err != nil {
				return err
			}
			cur = next
			return nil
		}, nil, nil, nil, nil, nil, nil)
	})

	doReq := func(method, path, role string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		if role != "" {
			req.Header.Set(assistantwire.RoleHeader, role)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// Read-only watch role forbidden on both audit list and rollback.
	if rec := doReq(http.MethodGet, "/api/v1/assistant/autonomy/audit", "answer"); rec.Code != http.StatusForbidden {
		t.Fatalf("answer role list status=%d want 403", rec.Code)
	}
	if rec := doReq(http.MethodPost, "/api/v1/assistant/autonomy/audit/"+string(revEntry.ID)+"/rollback", "answer"); rec.Code != http.StatusForbidden {
		t.Fatalf("answer role rollback status=%d want 403", rec.Code)
	}

	// Invalid query params return 400.
	if rec := doReq(http.MethodGet, "/api/v1/assistant/autonomy/audit?action_kind=bogus", "full"); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad action_kind status=%d want 400", rec.Code)
	}

	// Valid list returns 2 entries.
	rec := doReq(http.MethodGet, "/api/v1/assistant/autonomy/audit?limit=10", "full")
	if rec.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", rec.Code, rec.Body.String())
	}
	var list assistantwire.AutonomousAuditList
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || list.Total != 2 {
		t.Fatalf("list decode: %+v err=%v", list, err)
	}

	// Missing ID -> 404, non-reversible -> 400.
	if rec := doReq(http.MethodPost, "/api/v1/assistant/autonomy/audit/aut_missing/rollback", "full"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing id status=%d want 404", rec.Code)
	}
	if rec := doReq(http.MethodPost, "/api/v1/assistant/autonomy/audit/"+string(nonRevEntry.ID)+"/rollback", "full"); rec.Code != http.StatusBadRequest {
		t.Fatalf("non-reversible status=%d want 400", rec.Code)
	}

	// First rollback -> 200; duplicate rollback -> 409 Conflict.
	rec = doReq(http.MethodPost, "/api/v1/assistant/autonomy/audit/"+string(revEntry.ID)+"/rollback", "full")
	if rec.Code != http.StatusOK {
		t.Fatalf("first rollback status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPost, "/api/v1/assistant/autonomy/audit/"+string(revEntry.ID)+"/rollback", "full"); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate rollback status=%d want 409", rec.Code)
	}
}
