package reconcile

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestConditionPostgresRoutesConcurrentCrossingAndRestart(t *testing.T) {
	f := newCompatFixture(t)
	ctx := context.Background()
	id := "todo_ask_condition"
	now := f.now
	if err := f.first.CreateTodo(ctx, db.TodoRow{ID: id, Title: "Disk decision", CreatedAt: now.Add(-time.Hour), UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	machines := &conditionMachines{sample: &proto.MetricSample{T: now.Unix(), Disks: []proto.DiskSpace{{Mount: "/data", Free: 20, Total: 1000}}}}
	first := newReconciler(f.first, config{Now: func() time.Time { return now }})
	first.machines = machines
	mux := http.NewServeMux()
	RegisterRoutes(func(pattern string, handler http.HandlerFunc) { mux.HandleFunc(pattern, handler) }, first, func(*http.Request) bool { return true }, nil, nil)
	payload, _ := json.Marshal(diskCondition())
	request := func(method, path, body string) *httptest.ResponseRecorder {
		q := httptest.NewRequest(method, path, strings.NewReader(body))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, q)
		return w
	}
	if w := request("PUT", "/api/v1/todos/"+id+"/condition", string(payload)); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	second := newReconciler(f.two, config{Now: func() time.Time { return now }})
	second.machines = machines
	now = now.Add(time.Second)
	machines.sample = &proto.MetricSample{T: now.Unix(), Disks: []proto.DiskSpace{{Mount: "/data", Free: 200, Total: 1000}}}
	var wg sync.WaitGroup
	for _, r := range []*Reconciler{first, second} {
		wg.Add(1)
		go func(r *Reconciler) {
			defer wg.Done()
			if _, err := r.EvaluateCondition(ctx, id); err != nil {
				t.Error(err)
			}
		}(r)
	}
	wg.Wait()
	proposed, err := ListProposals(ctx, f.first, id)
	if err != nil || len(proposed) != 1 {
		t.Fatalf("crossing: %+v %v", proposed, err)
	}
	p := proposed[0]
	decision := `{"proposal_id":"` + string(p.ID) + `"}`
	if w := request("POST", "/api/v1/todos/"+id+"/reconcile/confirm", decision); w.Code != 409 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request("POST", "/api/v1/todos/"+id+"/reconcile/dismiss", decision); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if _, err := second.EvaluateCondition(ctx, id); err != nil {
		t.Fatal(err)
	}
	brief, err := f.first.ListClearedTodoConditions(ctx)
	if err != nil || len(brief) != 0 {
		t.Fatalf("dismissed brief: %+v %v", brief, err)
	}
	for _, free := range []int64{20, 200} {
		now = now.Add(time.Second)
		machines.sample = &proto.MetricSample{T: now.Unix(), Disks: []proto.DiskSpace{{Mount: "/data", Free: free, Total: 1000}}}
		if _, err := second.EvaluateCondition(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	proposed, err = ListProposals(ctx, f.first, id)
	if err != nil || len(proposed) != 1 || proposed[0].ID == p.ID {
		t.Fatalf("re-clear: %+v %v", proposed, err)
	}
	brief, err = f.first.ListClearedTodoConditions(ctx)
	if err != nil || len(brief) != 1 {
		t.Fatalf("current brief: %+v %v", brief, err)
	}
	row, err := f.first.GetTodo(ctx, id)
	if err != nil || row.DoneAt != nil {
		t.Fatalf("owner task changed: %+v %v", row, err)
	}
	stored, err := f.first.TodoReconcileProposalByID(ctx, id, string(p.ID))
	if err != nil || stored.State != db.TodoReconcileProposalDismissed {
		t.Fatalf("dismissed history: %+v %v", stored, err)
	}
	if !assistantwire.ReconcileEvidenceConditionCleared.Valid() {
		t.Fatal("wire kind rejected")
	}
}
