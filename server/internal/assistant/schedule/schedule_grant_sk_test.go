package schedule

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
)

// grantFixture is the part of the root's (testkit_schedule_test.go) the test below uses: the schedule of a Service on
// the assistant's machine "server" and the computer "box", with its tasks ("deps", depsTask, when none is given)
// saved. The root's store also kept task plans (profileTaskStore, testkit_models_test.go), its machines answered
// worktree.status (repoMachine, testkit_task_test.go) and session.items the fixture's items, for its tests of a
// round; this test reaches none of them, and the schedule reads no task plan.
type grantFixture struct {
	s *Component
}

func newGrantFixture(t *testing.T, tasks ...Task) *grantFixture {
	t.Helper()
	st := &platformtest.MemStore{}
	f := newFakeHubST().withMachine() // the assistant's own machine, where a round's conversation starts
	f.sessions["box"] = nil
	f.settings = &settingsL4{Timezone: "Asia/Shanghai"}
	s := newServiceOnSK(t, f, st)
	if len(tasks) == 0 {
		tasks = []Task{depsTask()}
	}
	setTasks(s, tasks...)
	return &grantFixture{s: s}
}

// A grant holds for the schedule it was given under: an edit of its prompt, its target or what the hub adds to its
// prompt drops it, the schedule's page removes it, and no app body sets it.
func TestScheduleGrantDropsWhenTheScheduleChanges(t *testing.T) {
	two := func() Task {
		t := granted(depsTask())
		t.StartGrant.Kinds = []string{"box|/code/app|edit", "box|/code/other|edit"}
		return t
	}
	keep := `{"title":"Dependency update","prompt":"Update the app's dependencies and open a PR","repeat":"daily","time":"10:00","enabled":true,"start_grant":{"kinds":["box|/|edit"]}}`
	put := func(g *grantFixture, body string) {
		t.Helper()
		if w := scheduleRequest(g.s, "PUT", "tasks/deps", body); w.Code != http.StatusOK {
			t.Fatalf("PUT: %d %s", w.Code, w.Body)
		}
	}
	legacy := two()
	// The persisted basis before task-local execution options existed.
	legacy.StartGrant.Basis = "3b456559ae474d2a197c2945636b3c1545a69e8165db3e811969db697fa3ca44"
	g := newGrantFixture(t, legacy)
	put(g, keep)
	if task, _ := taskByID(g.s, "deps"); task.LiveGrant() == nil || len(task.StartGrant.Kinds) != 2 {
		t.Fatalf("a time change (or the body's start_grant) changed the grant: %+v", task.StartGrant)
	}
	for name, body := range map[string]string{
		"prompt":              strings.Replace(keep, "open a PR", "merge it", 1),
		"facts":               strings.Replace(keep, `"enabled":true`, `"enabled":true,"facts":true`, 1),
		"report":              strings.Replace(keep, `"enabled":true`, `"enabled":true,"report":true`, 1),
		"execution computer":  strings.Replace(keep, `"enabled":true`, `"enabled":true,"execution_machine_id":"box"`, 1),
		"execution directory": strings.Replace(keep, `"enabled":true`, `"enabled":true,"cwd":"/code/other"`, 1),
		"prompt with model":   strings.Replace(strings.Replace(keep, "open a PR", "merge it", 1), `"enabled":true`, `"enabled":true,"model":"test-model"`, 1),
	} {
		g := newGrantFixture(t, two())
		put(g, body)
		if task, _ := taskByID(g.s, "deps"); task.StartGrant != nil {
			t.Fatalf("a %s change kept the grant: %+v", name, task.StartGrant)
		}
	}

	g = newGrantFixture(t, two())
	if w := scheduleRequest(g.s, "DELETE", "tasks/deps/start-grant", `{"kind":"box|/code/other|edit"}`); w.Code != http.StatusOK {
		t.Fatalf("revoke one kind: %d %s", w.Code, w.Body)
	}
	if task, _ := taskByID(g.s, "deps"); task.LiveGrant() == nil || !slices.Equal(task.StartGrant.Kinds, []string{"box|/code/app|edit"}) {
		t.Fatalf("revoking one kind: %+v", task.StartGrant)
	}
	if w := scheduleRequest(g.s, "DELETE", "tasks/deps/start-grant", ``); w.Code != http.StatusOK {
		t.Fatalf("revoke: %d %s", w.Code, w.Body)
	}
	if task, _ := taskByID(g.s, "deps"); task.StartGrant != nil {
		t.Fatalf("the page's Remove kept the grant: %+v", task.StartGrant)
	}
	if w := scheduleRequest(g.s, "DELETE", "tasks/gone/start-grant", ``); w.Code != http.StatusNotFound {
		t.Fatalf("revoke on a deleted task: %d", w.Code)
	}
	created := scheduleRequest(g.s, "POST", "tasks", `{"title":"New","prompt":"x","repeat":"daily","time":"09:00","enabled":true,"start_grant":{"kinds":["box|/code/app|edit"]}}`)
	var v struct{ Task Task }
	if created.Code != http.StatusOK || json.Unmarshal(created.Body.Bytes(), &v) != nil || v.Task.StartGrant != nil {
		t.Fatalf("an app's new task carried a grant: %d %s", created.Code, created.Body)
	}
}
