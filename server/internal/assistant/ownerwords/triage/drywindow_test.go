package triage_test

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords/triage"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/prompts"
)

// A dry window run (#28779) sorts every line of the window with the triage's own model, whatever its state, the lines
// typed into an Agent's terminal included, oldest first in batches of 20, a later batch offered what an earlier one
// would suggest; it writes nothing: no verdict, link, task or lease.
func TestADryWindowRunSortsEveryLineAndWritesNothing(t *testing.T) {
	w := newWorld(t, func(in prompts.OwnerWordsTriageInput) string {
		return each(func(i int, l prompts.OwnerWordsTriageLine) string {
			switch {
			case len(in.Tasks) == 0 && i == 0:
				return `{"id":"` + l.ID + `","decision":"new","title":"Plan the coast trip","project":"","reason":"New work."}`
			case len(in.Tasks) > 0 && i == 0:
				return `{"id":"` + l.ID + `","decision":"attach","task":"` + in.Tasks[0].ID + `","reason":"The trip again."}`
			}
			return notTask(i, l)
		})(in)
	})
	w.run(t)
	before := w.putAt(since.Add(-time.Second), "s", "Just before the window.")
	first := w.putAt(since, "s", "Plan a trip to the coast.")
	for i := range 20 {
		w.putAt(since.Add(time.Duration(i+1)*time.Hour), "s", fmt.Sprintf("line %d", i))
	}
	terminal := w.st.Put(db.OwnerUtteranceRow{At: since.Add(30 * time.Minute), Channel: db.UtteranceChannelTerminal, MachineID: "mac-1",
		SessionID: "agent-1", ItemID: "turn-1", Text: "Start the load test.", Source: db.UtteranceSourceOwnerTyped,
		Evidence: []byte(`{"rule":"node_report"}`), TabTitle: "load", Directory: "/work/load"})
	corrected := w.putAt(since.Add(40*time.Minute), "s", "The owner sorted this one.")
	w.st.Correct(corrected, "not_task")
	sorted := w.putAt(since.Add(50*time.Minute), "s", "A round sorted this one.")
	if err := w.st.SortOwnerUtterance(t.Context(), db.OwnerUtteranceTriage{ID: sorted, State: db.UtteranceStateSorted,
		Triage: "not_task", Reason: "earlier", Model: "m", PromptVersion: 1, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	stored := w.st.Rows()
	leases := w.st.LeaseRequests()

	if _, err := w.t.Window(t.Context(), modapi.OwnerUtteranceWindow{Since: since, Until: until, DryRun: true}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-triage.WindowDone(w.t):
	case <-time.After(10 * time.Second):
		t.Fatal("the dry window run did not end")
	}
	run, _ := w.t.LatestWindow(t.Context(), true)
	if run.State != modapi.OwnerUtteranceWindowDone || !run.Window.DryRun || run.Batches != 2 || run.Calls != 2 {
		t.Fatalf("run = %+v, want a dry run done in 2 batches and 2 calls", run)
	}
	if want := (modapi.OwnerUtteranceTriageReport{Attached: 1, Opened: 1, NotTask: 22}); run.Report != want {
		t.Errorf("report = %+v, want %+v (every line of the window, the sorted and corrected ones included)", run.Report, want)
	}
	if calls := w.model.calls(); len(calls) != 2 || len(calls[1].in.Tasks) != 1 || calls[1].in.Tasks[0].Title != "Plan the coast trip" {
		t.Errorf("the second batch was not offered what the first would suggest")
	}
	var sawTerminal, sawBefore bool
	for _, r := range run.Rows {
		sawTerminal = sawTerminal || r.Line == modapi.OwnerUtteranceID(lineID(terminal)) && r.Channel == db.UtteranceChannelTerminal &&
			r.Verdict == modapi.OwnerUtteranceVerdictNotTask
		sawBefore = sawBefore || r.Line == modapi.OwnerUtteranceID(lineID(before))
	}
	if len(run.Rows) != 24 || !sawTerminal || sawBefore || run.Rows[0].Line != modapi.OwnerUtteranceID(lineID(first)) {
		t.Errorf("%d rows (terminal line sorted %v, line before the window %v), want the window's 24 oldest first", len(run.Rows), sawTerminal, sawBefore)
	}
	if len(run.Opened) != 1 || run.Opened[0].Task != "" || run.Opened[0].Title != "Plan the coast trip" {
		t.Errorf("opened = %+v, want the one suggestion and no task", run.Opened)
	}
	after := w.st.Rows()
	for i := range stored {
		if !reflect.DeepEqual(after[i], stored[i]) {
			t.Errorf("the dry window run wrote line %d: %+v", stored[i].ID, after[i])
		}
	}
	if len(w.st.Links()) != 0 || len(w.host.Created()) != 0 || w.st.LeaseRequests() != leases {
		t.Errorf("the dry window run wrote: %d links, %d tasks, %d lease requests", len(w.st.Links()), len(w.host.Created()), w.st.LeaseRequests()-leases)
	}
}
