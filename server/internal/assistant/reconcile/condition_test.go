package reconcile

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

func diskCondition() assistantwire.TodoCondition {
	limit := int64(100)
	return assistantwire.TodoCondition{Kind: "machine_disk", MachineID: "m-test", Mount: "/data", Comparison: "lt", FreeBytes: &limit}
}

func TestDiskConditionExactMountBoundariesAndFreshness(t *testing.T) {
	now := time.Unix(2000000000, 0)
	for _, op := range []assistantwire.TodoConditionComparison{assistantwire.TodoConditionComparisonLT, assistantwire.TodoConditionComparisonLTE, assistantwire.TodoConditionComparisonGT, assistantwire.TodoConditionComparisonGTE} {
		for _, free := range []int64{99, 100, 101} {
			c := diskCondition()
			c.Comparison = op
			sample := &proto.MetricSample{T: now.Unix(), Disks: []proto.DiskSpace{{Mount: "/", Free: 0, Total: 1000}, {Mount: "/data", Free: free, Total: 1000}}}
			want := assistantwire.TodoConditionStateCleared
			if compareCondition(free, int64(100), op) {
				want = "active"
			}
			if got, _ := evaluateCondition(c, sample, now); got != want {
				t.Fatalf("%s %d: %s, want %s", op, free, got, want)
			}
		}
	}
	percent := 90.0
	c := diskCondition()
	c.FreeBytes = nil
	c.UsedPercent = &percent
	c.Comparison = "gte"
	for _, free := range []int64{99, 100, 101} {
		sample := &proto.MetricSample{T: now.Unix(), Disks: []proto.DiskSpace{{Mount: "/data", Free: free, Total: 1000}}}
		got, _ := evaluateCondition(c, sample, now)
		want := assistantwire.TodoConditionStateActive
		if free > 100 {
			want = "cleared"
		}
		if got != want {
			t.Fatalf("percent boundary %d: %s", free, got)
		}
	}
	for _, tc := range []struct {
		name   string
		sample *proto.MetricSample
	}{
		{"missing", nil}, {"missing mount", &proto.MetricSample{T: now.Unix(), Disks: []proto.DiskSpace{{Mount: "/data/", Free: 200, Total: 1000}}}},
		{"old", &proto.MetricSample{T: now.Add(-31 * time.Second).Unix(), Disks: []proto.DiskSpace{{Mount: "/data", Free: 200, Total: 1000}}}},
		{"future", &proto.MetricSample{T: now.Add(time.Second).Unix(), Disks: []proto.DiskSpace{{Mount: "/data", Free: 200, Total: 1000}}}},
		{"ambiguous", &proto.MetricSample{T: now.Unix(), Disks: []proto.DiskSpace{{Mount: "/data", Free: 200, Total: 1000}, {Mount: "/data", Free: 20, Total: 1000}}}},
		{"invalid total", &proto.MetricSample{T: now.Unix(), Disks: []proto.DiskSpace{{Mount: "/data", Free: 200, Total: 0}}}},
		{"invalid free", &proto.MetricSample{T: now.Unix(), Disks: []proto.DiskSpace{{Mount: "/data", Free: 1001, Total: 1000}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := evaluateCondition(diskCondition(), tc.sample, now); got != "inconclusive" {
				t.Fatal(got)
			}
		})
	}
	sample := &proto.MetricSample{T: now.Add(-30 * time.Second).Unix(), Disks: []proto.DiskSpace{{Mount: "/data", Free: 200, Total: 1000}}}
	if got, _ := evaluateCondition(diskCondition(), sample, now); got != "cleared" {
		t.Fatal("freshness boundary", got)
	}
	huge := int64(1<<53) + 1
	c = diskCondition()
	c.FreeBytes = &huge
	sample.T = now.Unix()
	sample.Disks[0].Free = huge - 1
	sample.Disks[0].Total = huge + 100
	if got, _ := evaluateCondition(c, sample, now); got != "active" {
		t.Fatal("integer precision lost", got)
	}
}

func TestDiskConditionValidation(t *testing.T) {
	for _, mutate := range []func(*assistantwire.TodoCondition){
		func(c *assistantwire.TodoCondition) { c.Kind = "shell" }, func(c *assistantwire.TodoCondition) { c.Mount = "" }, func(c *assistantwire.TodoCondition) { c.MachineID = "m\n" },
		func(c *assistantwire.TodoCondition) { c.Comparison = "eq" }, func(c *assistantwire.TodoCondition) { c.FreeBytes = nil },
		func(c *assistantwire.TodoCondition) { v := 90.0; c.UsedPercent = &v }, func(c *assistantwire.TodoCondition) { v := int64(-1); c.FreeBytes = &v },
		func(c *assistantwire.TodoCondition) { v := math.NaN(); c.FreeBytes = nil; c.UsedPercent = &v },
	} {
		c := diskCondition()
		mutate(&c)
		if validateCondition(c) == nil {
			t.Fatalf("accepted %+v", c)
		}
	}
}

type conditionFake struct {
	*fakeStore
	conditionMu sync.Mutex
	binding     assistantwire.TodoConditionBinding
}

func (f *conditionFake) GetTodoCondition(context.Context, string) (*assistantwire.TodoConditionBinding, error) {
	f.conditionMu.Lock()
	defer f.conditionMu.Unlock()
	b := f.binding
	return &b, nil
}
func (f *conditionFake) PutTodoCondition(_ context.Context, id string, c assistantwire.TodoCondition, at time.Time) (*assistantwire.TodoConditionBinding, error) {
	f.conditionMu.Lock()
	defer f.conditionMu.Unlock()
	f.binding = assistantwire.TodoConditionBinding{TodoID: wireids.TodoID(id), Condition: c, Generation: f.binding.Generation + 1, Revision: f.binding.Revision + 1, State: "inconclusive", CheckedAt: at}
	b := f.binding
	return &b, nil
}
func (f *conditionFake) CommitTodoCondition(ctx context.Context, b, a assistantwire.TodoConditionBinding, _ *time.Time, p *db.TodoReconcileProposal) error {
	f.conditionMu.Lock()
	defer f.conditionMu.Unlock()
	if b.Revision != f.binding.Revision {
		return db.ErrTodoConditionConflict
	}
	if p != nil {
		if _, err := f.CreateTodoReconcileProposal(ctx, *p); err != nil {
			return err
		}
	}
	a.Revision++
	f.binding = a
	return nil
}

type conditionMachines struct{ sample *proto.MetricSample }

func (m *conditionMachines) MachineResources(id string) (*proto.Machine, *proto.MetricSample, *bool) {
	if id != "m-test" {
		return nil, nil, nil
	}
	return nil, m.sample, nil
}

func conditionHarness(id string) (*Reconciler, *conditionFake, *conditionMachines, *time.Time) {
	now := time.Unix(2000000000, 0).UTC()
	row := db.TodoRow{ID: id, Title: "Disk decision", CreatedAt: now.Add(-time.Hour)}
	st := &conditionFake{fakeStore: newFakeStore(row), binding: assistantwire.TodoConditionBinding{TodoID: wireids.TodoID(id), Condition: diskCondition(), Generation: 1, Revision: 1, State: "inconclusive"}}
	m := &conditionMachines{}
	r := newReconciler(st, config{Now: func() time.Time { return now }})
	r.machines = m
	return r, st, m, &now
}

func TestConditionCrossingsProposalOnlyAndDismissal(t *testing.T) {
	for _, id := range []string{"todo_ask_disk", "todo_od_disk", "todo_disk"} {
		t.Run(id, func(t *testing.T) {
			r, st, m, now := conditionHarness(id)
			ctx := context.Background()
			r.close = func(context.Context, string, string, time.Time, db.TodoProtectionGuard) (bool, error) {
				t.Fatal("condition evidence closed a todo")
				return false, nil
			}
			sample := func(free int64) {
				*now = now.Add(time.Second)
				m.sample = &proto.MetricSample{T: now.Unix(), Disks: []proto.DiskSpace{{Mount: "/data", Free: free, Total: 1000}}}
			}
			sweep := func() {
				t.Helper()
				if err := r.Reconcile(ctx, st.todos[id], ModeAuto, true); err != nil {
					t.Fatal(err)
				}
			}
			sample(200)
			sweep()
			if len(st.proposals) != 0 {
				t.Fatal("initial clear created proposal")
			}
			sample(20)
			sweep()
			m.sample = nil
			sweep()
			if st.binding.State != "inconclusive" || !st.binding.Armed {
				t.Fatal(st.binding)
			}
			sample(200)
			sweep()
			first := string(st.binding.ProposalID)
			for i := 0; i < 5; i++ {
				sample(200)
				sweep()
			}
			if len(st.proposals) != 1 {
				t.Fatalf("repeated clear: %d", len(st.proposals))
			}
			proposals, err := ListProposals(ctx, st, id)
			if err != nil || len(proposals) != 1 || proposals[0].EvidenceKind != assistantwire.ReconcileEvidenceConditionCleared {
				t.Fatalf("detail: %+v %v", proposals, err)
			}
			full := func(*http.Request) bool { return true }
			req := func(action http.HandlerFunc) *httptest.ResponseRecorder {
				q := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"proposal_id":"`+first+`"}`))
				q.SetPathValue("id", id)
				w := httptest.NewRecorder()
				action(w, q)
				return w
			}
			confirm := ConfirmHandler(st, full, func(context.Context, db.TodoDecisionRow) error { t.Fatal("changed owner decision"); return nil }, func(context.Context, string, string) error { t.Fatal("closed owner task"); return nil })
			if w := req(confirm); w.Code != http.StatusConflict {
				t.Fatal(w.Code, w.Body.String())
			}
			if w := req(DismissHandler(st, full)); w.Code != http.StatusOK {
				t.Fatal(w.Code, w.Body.String())
			}
			sample(200)
			sweep()
			if len(st.proposals) != 1 {
				t.Fatal("dismissal did not suppress crossing")
			}
			proposals, err = ListProposals(ctx, st, id)
			if err != nil || len(proposals) != 0 {
				t.Fatalf("dismissed detail: %+v %v", proposals, err)
			}
			sample(20)
			sweep()
			sample(200)
			sweep()
			if len(st.proposals) != 2 || string(st.binding.ProposalID) == first {
				t.Fatal("did not re-arm")
			}
			if st.todos[id].DoneAt != nil {
				t.Fatal("closed")
			}
		})
	}
}

func TestConditionRoutesFullCredentialsAndValidation(t *testing.T) {
	r, st, m, now := conditionHarness("todo_ask_disk")
	m.sample = &proto.MetricSample{T: now.Unix(), Disks: []proto.DiskSpace{{Mount: "/data", Free: 20, Total: 1000}}}
	valid, _ := json.Marshal(diskCondition())
	for _, tc := range []struct {
		action, body string
		full         bool
		want         int
	}{
		{"write", string(valid), false, 403}, {"read", "", false, 403}, {"evaluate", "", false, 403},
		{"write", string(valid), true, 200}, {"read", "", true, 200}, {"evaluate", "", true, 200},
		{"write", string(valid) + " {}", true, 400}, {"write", `{"kind":"shell"}`, true, 400}, {"write", `{"unexpected":1}`, true, 400},
	} {
		q := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
		q.SetPathValue("id", string(st.binding.TodoID))
		w := httptest.NewRecorder()
		r.conditionHandler(func(*http.Request) bool { return tc.full }, tc.action)(w, q)
		if w.Code != tc.want {
			t.Fatalf("%+v: %d %s", tc, w.Code, w.Body.String())
		}
	}
}

func TestConditionSampleOrderingAndReconcileModes(t *testing.T) {
	r, st, m, now := conditionHarness("todo_disk")
	ctx := context.Background()
	m.sample = &proto.MetricSample{T: now.Unix(), Disks: []proto.DiskSpace{{Mount: "/data", Free: 20, Total: 1000}}}
	for _, mode := range []string{ModeOff, ModeObserve} {
		if err := r.Reconcile(ctx, st.todos[string(st.binding.TodoID)], mode, true); err != nil {
			t.Fatal(err)
		}
	}
	if st.binding.Revision != 1 {
		t.Fatal("disabled sweep wrote")
	}
	if _, err := r.EvaluateCondition(ctx, string(st.binding.TodoID)); err != nil {
		t.Fatal(err)
	}
	m.sample = &proto.MetricSample{T: now.Add(-time.Second).Unix(), Disks: []proto.DiskSpace{{Mount: "/data", Free: 200, Total: 1000}}}
	if _, err := r.EvaluateCondition(ctx, string(st.binding.TodoID)); err != nil {
		t.Fatal(err)
	}
	if st.binding.State != "active" || len(st.proposals) != 0 {
		t.Fatal("older sample caused crossing")
	}
	*now = now.Add(time.Second)
	m.sample.T = now.Unix()
	id := string(st.binding.TodoID)
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := r.EvaluateCondition(ctx, id); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if len(st.proposals) != 1 {
		t.Fatal("concurrent crossing", len(st.proposals))
	}
}

func TestConditionReopenRequiresNewActiveObservation(t *testing.T) {
	r, st, m, now := conditionHarness("todo_ask_disk")
	ctx := context.Background()
	id := string(st.binding.TodoID)
	evaluate := func(free int64) {
		t.Helper()
		*now = now.Add(time.Second)
		m.sample = &proto.MetricSample{T: now.Unix(), Disks: []proto.DiskSpace{{Mount: "/data", Free: free, Total: 1000}}}
		if _, err := r.EvaluateCondition(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	evaluate(20)
	row := st.todos[id]
	reopened := *now
	row.ReopenedAt = &reopened
	st.todos[id] = row
	evaluate(200)
	if len(st.proposals) != 0 || st.binding.Armed {
		t.Fatal("old round armed new round")
	}
	evaluate(20)
	evaluate(200)
	if len(st.proposals) != 1 {
		t.Fatal("new round did not re-arm")
	}
}
