package schedule

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
)

// casTestStore is the part of the root's (writer_lease_cas_drain_test.go) the tests below use: a memory store with
// row-level setting revision tracking matching *db.DB, so concurrent writers can be verified deterministically. The
// root's also has the single-writer epoch lease (casTestClient, which fences each write by its bound lease), which
// only its lease tests take: every write here is one with no lease, which the root's checkLeaseLocked lets through.
// The batch writes stay though no test here makes one: the schedule picks its way of saving by the store's interfaces.
type casTestStore struct {
	platformtest.MemStore
	mu   sync.Mutex
	revs map[string]int64
}

func newCASTestStore() *casTestStore {
	return &casTestStore{revs: map[string]int64{}}
}

func (s *casTestStore) bumpLocked(key string) int64 {
	if s.revs == nil {
		s.revs = map[string]int64{}
	}
	s.revs[key]++
	return s.revs[key]
}

func (s *casTestStore) PutSetting(_ context.Context, key string, v any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.MemStore.PutSetting(context.Background(), key, v); err != nil {
		return err
	}
	s.bumpLocked(key)
	return nil
}

func (s *casTestStore) PutSettings(ctx context.Context, values map[string]any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.MemStore.PutSettings(ctx, values); err != nil {
		return err
	}
	for k := range values {
		s.bumpLocked(k)
	}
	return nil
}

func (s *casTestStore) SettingWithRevision(ctx context.Context, key string, out any) (int64, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ok, err := s.MemStore.Setting(ctx, key, out)
	if !ok {
		return 0, false, err
	}
	return s.revs[key], true, err
}

func (s *casTestStore) CompareSettingRevision(_ context.Context, key string, expectedRev int64, v any) (int64, bool, error) {
	if _, err := json.Marshal(v); err != nil {
		return 0, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, write := s.Failures(); write != nil {
		return 0, false, write
	}
	if s.revs[key] != expectedRev {
		return 0, false, nil
	}
	if err := s.MemStore.PutSetting(context.Background(), key, v); err != nil {
		return 0, false, err
	}
	return s.bumpLocked(key), true, nil
}

func (s *casTestStore) CompareSettingsRevisions(ctx context.Context, expected map[string]int64, values map[string]any) (map[string]int64, bool, error) {
	for _, v := range values {
		if _, err := json.Marshal(v); err != nil {
			return nil, false, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if _, write := s.Failures(); write != nil {
		return nil, false, write
	}
	for k, want := range expected {
		if want >= 0 && s.revs[k] != want {
			return nil, false, nil
		}
	}
	if err := s.MemStore.PutSettings(ctx, values); err != nil {
		return nil, false, err
	}
	out := make(map[string]int64, len(values))
	for k := range values {
		out[k] = s.bumpLocked(k)
	}
	return out, true, nil
}

func TestConcurrentScheduleWritersPreserveIndependentTaskEdits(t *testing.T) {
	st := newCASTestStore()
	seed := []Task{
		{ID: "task-a", Title: "Alpha v1", Prompt: "Prompt A", Repeat: RepeatDaily, Time: "09:00", Weekdays: []int{1, 2, 3, 4, 5}, Enabled: true},
		{ID: "task-b", Title: "Beta v1", Prompt: "Prompt B", Repeat: RepeatDaily, Time: "18:00", Weekdays: []int{1, 2, 3, 4, 5}, Enabled: true},
	}
	if err := st.PutSetting(t.Context(), TasksKey, seed); err != nil {
		t.Fatal(err)
	}

	s1 := newServiceOnSK(t, readyHubST(), st)
	s2 := newServiceOnSK(t, readyHubST(), st)
	s1.LoadSchedule(t.Context())
	s2.LoadSchedule(t.Context())

	w1 := scheduleRequest(s1, http.MethodPut, "tasks/task-a", `{"title":"Alpha v2","prompt":"Prompt A2","repeat":"daily","time":"09:30","weekdays":[1,2,3,4,5],"enabled":true}`)
	if w1.Code != http.StatusOK {
		t.Fatalf("writer 1 edit task-a failed: %d %s", w1.Code, w1.Body.String())
	}

	w2 := scheduleRequest(s2, http.MethodPut, "tasks/task-b", `{"title":"Beta v2","prompt":"Prompt B2","repeat":"daily","time":"19:00","weekdays":[1,2,3,4,5],"enabled":true}`)
	if w2.Code != http.StatusOK {
		t.Fatalf("writer 2 edit task-b failed: %d %s", w2.Code, w2.Body.String())
	}

	var stored []Task
	if ok, err := st.Setting(t.Context(), TasksKey, &stored); err != nil || !ok {
		t.Fatalf("read stored tasks: ok=%v err=%v", ok, err)
	}
	idxA := slices.IndexFunc(stored, func(x Task) bool { return x.ID == "task-a" })
	idxB := slices.IndexFunc(stored, func(x Task) bool { return x.ID == "task-b" })
	if idxA < 0 || idxB < 0 {
		t.Fatalf("missing tasks in stored state: %+v", stored)
	}
	if stored[idxA].Title != "Alpha v2" || stored[idxA].Time != "09:30" {
		t.Fatalf("writer 1 edit to task-a was clobbered: got title=%q time=%q", stored[idxA].Title, stored[idxA].Time)
	}
	if stored[idxB].Title != "Beta v2" || stored[idxB].Time != "19:00" {
		t.Fatalf("writer 2 edit to task-b was lost: got title=%q time=%q", stored[idxB].Title, stored[idxB].Time)
	}
}

func TestConcurrentScheduleSameTaskFieldMergeAndFallbackReceiptIdempotency(t *testing.T) {
	st := newCASTestStore()
	seed := []Task{
		{ID: "task-a", Title: "Alpha v1", Prompt: "Prompt A", Repeat: RepeatDaily, Time: "09:00", Weekdays: []int{1, 2, 3, 4, 5}, Enabled: true},
	}
	if err := st.PutSetting(t.Context(), TasksKey, seed); err != nil {
		t.Fatal(err)
	}

	s1 := newServiceOnSK(t, readyHubST(), st)
	s2 := newServiceOnSK(t, readyHubST(), st)
	s1.LoadSchedule(t.Context())
	s2.LoadSchedule(t.Context())

	// Writer 1 updates Title/Time while Writer 2 (on stale snapshot) records a run outcome for the same task.
	w1 := scheduleRequest(s1, http.MethodPut, "tasks/task-a", `{"title":"Alpha v2","prompt":"Prompt A","repeat":"daily","time":"10:15","weekdays":[1,2,3,4,5],"enabled":true}`)
	if w1.Code != http.StatusOK {
		t.Fatalf("writer 1 edit failed: %d %s", w1.Code, w1.Body.String())
	}
	now := time.Now().UTC()
	s2.RecordRun(ScheduleRun{ID: "run-same", Kind: "routine", RefID: "task-a", Title: "Alpha v1", At: now, Status: RunOK, SessionID: "sess-1", Of: now})

	var stored []Task
	if ok, err := st.Setting(t.Context(), TasksKey, &stored); err != nil || !ok || len(stored) != 1 {
		t.Fatalf("read stored tasks: ok=%v err=%v tasks=%+v", ok, err, stored)
	}
	if stored[0].Title != "Alpha v2" || stored[0].Time != "10:15" {
		t.Fatalf("title/time edit lost during same-task run outcome replay: %+v", stored[0])
	}
	if stored[0].LastStatus != RunOK || stored[0].LastSessionID != "sess-1" {
		t.Fatalf("run outcome lost during same-task replay: %+v", stored[0])
	}

	// Fallback receipt claim must remain idempotent across stale concurrent managers.
	p1 := s1
	p2 := s2
	if !p1.ClaimFallbackReceipt(t.Context(), "morning:2026-12-04") {
		t.Fatal("first fallback receipt claim should succeed")
	}
	if p2.ClaimFallbackReceipt(t.Context(), "morning:2026-12-04") {
		t.Fatal("second concurrent fallback receipt claim on stale snapshot should be rejected after CAS conflict re-read")
	}
}
