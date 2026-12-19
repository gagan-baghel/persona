package briefingadapt

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/modapi"
)

func TestBriefingPreflightReportableFacts(t *testing.T) {
	now := time.Now()
	zero := 0
	metadata := modapi.BriefSnapshot{
		At: now, Loc: time.UTC, Lang: "en", Web: "https://example.com", Card: true,
		NorthStar:        modapi.BriefNorthStar{HasStore: true, Interruptions: &zero, Lines: []string{"No activity yet"}},
		NorthStarLines:   []string{"No activity yet"},
		Confirmations:    modapi.BriefConfirmations{Since: now, Summary: "No confirmations"},
		Directions:       []modapi.BriefDirection{{ID: "main", Name: "Main", Owner: true}},
		Leaders:          []modapi.BriefLeader{{Name: "Project", Stale: true, UpdatedAt: "12-01 09:00"}},
		DisabledRoutines: []modapi.BriefDisabledRoutine{{ID: "evening"}},
		Setup:            &modapi.BriefSetup{Week: "2026-12-01"},
	}
	if !testPlan(t, &metadata).Quiet {
		t.Fatal("metadata and routine explanatory lines should allow a quiet skip")
	}
	for _, tc := range []struct {
		name string
		fact modapi.BriefSnapshot
	}{
		{"fleet not loaded", modapi.BriefSnapshot{WaitingUnknown: true}},
		{"blocking decision", modapi.BriefSnapshot{Waiting: []modapi.BriefBoardRow{{Blocking: true}}}},
		{"awaiting verification", modapi.BriefSnapshot{Accept: []modapi.BriefBoardRow{{ID: "review"}}}},
		{"changed review", modapi.BriefSnapshot{Changed: map[string]string{"review": "new"}}},
		{"pending ask", modapi.BriefSnapshot{Asks: map[string]modapi.BriefAsk{"review": {}}}},
		{"deferred question", modapi.BriefSnapshot{Later: []modapi.BriefBoardRow{{ID: "question"}}}},
		{"deferred question count", modapi.BriefSnapshot{LaterTotal: 1}},
		{"closed work", modapi.BriefSnapshot{Done: []modapi.BriefDone{{Title: "Finished"}}}},
		{"completed count", modapi.BriefSnapshot{DoneTotal: 1}},
		{"failed run", modapi.BriefSnapshot{Failed: []modapi.BriefFailure{{Why: "Did not start"}}}},
		{"failure count", modapi.BriefSnapshot{FailedTotal: 1}},
		{"progress", modapi.BriefSnapshot{Progress: []modapi.BriefTaskProgress{{Stage: "testing"}}}},
		{"progress count", modapi.BriefSnapshot{ProgressTotal: 1}},
		{"unreadable metrics", modapi.BriefSnapshot{NorthStar: modapi.BriefNorthStar{Attention: true}}},
		{"partial metrics", modapi.BriefSnapshot{NorthStar: modapi.BriefNorthStar{Partial: true}}},
		{"recent model attempts", modapi.BriefSnapshot{NorthStar: modapi.BriefNorthStar{Attempts: 1}}},
		{"confirmation not known", modapi.BriefSnapshot{Confirmations: modapi.BriefConfirmations{Unknown: true}}},
		{"confirmation activity", modapi.BriefSnapshot{Confirmations: modapi.BriefConfirmations{AutoAuthorized: 1}}},
		{"confirmation lines", modapi.BriefSnapshot{ConfirmationLines: []string{"Permission was held"}}},
		{"leader decision", modapi.BriefSnapshot{Leaders: []modapi.BriefLeader{{NeedsYou: "Choose a date"}}}},
		{"leader progress", modapi.BriefSnapshot{Leaders: []modapi.BriefLeader{{Doing: "Testing"}}}},
		{"direction wait", modapi.BriefSnapshot{Directions: []modapi.BriefDirection{{Waits: []modapi.BriefWait{{Kind: "review"}}}}}},
		{"folded direction wait", modapi.BriefSnapshot{Directions: []modapi.BriefDirection{{More: 1}}}},
		{"newly disabled routine", modapi.BriefSnapshot{At: now, DisabledRoutines: []modapi.BriefDisabledRoutine{{ID: "evening", DisabledAt: &now}}}},
		{"deferred supervision", modapi.BriefSnapshot{DeferredSupervision: []modapi.BriefDeferredSupervision{{Reason: "Needs review"}}}},
		{"source alert", modapi.BriefSnapshot{SourceSync: []string{"Reconnect mail"}}},
		{"extension contribution", modapi.BriefSnapshot{Contributions: []modapi.RoutineContribution{{}}}},
		{"inbox waiting", modapi.BriefSnapshot{InboxWaiting: []modapi.BriefFollow{{Title: "Waiting"}}}},
		{"due follow-up", modapi.BriefSnapshot{InboxDue: []modapi.BriefFollow{{Title: "Due today"}}}},
		{"changed task brief", modapi.BriefSnapshot{Briefs: []modapi.BriefTask{{}}}},
		{"completed task brief", modapi.BriefSnapshot{BriefsDone: []modapi.BriefTask{{}}}},
		{"recording to recap", modapi.BriefSnapshot{Day: &modapi.BriefDay{Date: "2026-12-02"}}},
		{"setup recommendation", modapi.BriefSnapshot{Setup: &modapi.BriefSetup{Suggestions: []modapi.BriefSetupSuggestion{{Text: "Try this"}}}}},
		{"new capture", modapi.BriefSnapshot{Captures: []string{"Follow up after lunch"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if testPlan(t, &tc.fact).Quiet {
				t.Fatal("signal would have been skipped")
			}
		})
	}
}

func TestBriefingPreflightKeepsDigestUntilItRuns(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	task := modapi.BriefTaskInfo{ID: "morning", Facts: true}
	for _, tc := range []struct {
		name          string
		waiting       bool
		digest        []modapi.BriefTask
		allow         bool
		wantSkip      bool
		wantSkipCheck bool
	}{
		{name: "empty", allow: true, wantSkip: true, wantSkipCheck: true},
		{name: "skip receipt unavailable", wantSkipCheck: true},
		{name: "waiting decision", waiting: true, allow: true},
		{name: "new task brief", digest: []modapi.BriefTask{{}}, allow: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := newFakeHost(t)
			tasks := host.tasks
			tasks.digest = tc.digest
			if tc.waiting {
				tasks.board = []modapi.BriefBoardRow{{Blocking: true}}
			}
			r := newRunner(host)
			checked := false
			_, skipped := r.StartUnlessQuiet(ctx, task, now, func() bool {
				checked = true
				if tasks.digestMarked {
					t.Error("digest advanced before the decision")
				}
				return tc.allow
			})
			if skipped != tc.wantSkip || checked != tc.wantSkipCheck || tasks.digestMarked == skipped || (r.TaskRunCount() == 0) != skipped {
				t.Fatalf("skipped=%v, checked=%v, digest marked=%v, retained=%d", skipped, checked, tasks.digestMarked, r.TaskRunCount())
			}
		})
	}
}
