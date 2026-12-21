package nodekit

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestOpencodeTitle(t *testing.T) {
	for in, want := range map[string]string{
		"OC | Fix the parser": "Fix the parser",
		"oc | lower":          "lower",
		"OC |   spaced  ":     "spaced",
		"OC | ":               "",
		"OpenCode":            "",
		"OC":                  "",
		"No prefix":           "No prefix",
		"":                    "",
	} {
		if got := OpencodeTitle(in); got != want {
			t.Errorf("OpencodeTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMergeOpencodeRowBackgroundShells(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	started := now.Add(-10 * time.Minute)
	endedRecent := now.Add(-2 * time.Minute)
	endedStale := now.Add(-25 * time.Hour)
	stalledAt := now.Add(-4 * time.Minute)
	recentOnly := func(tasks []proto.BackgroundTask) []proto.BackgroundTask {
		var out []proto.BackgroundTask
		for _, task := range tasks {
			if task.EndedAt != nil && now.Sub(*task.EndedAt) < 24*time.Hour {
				out = append(out, task)
			}
		}
		return out
	}

	rtRow := proto.Session{
		SessionID:              "ses_oc_bg",
		Title:                  "Background shell test",
		Status:                 proto.StatusDone,
		Background:             []proto.BackgroundTask{{ID: "sh_run_1", Kind: proto.BackgroundTaskKindShell, Description: "Run tests", Command: "npm test", StartedAt: started}},
		BackgroundWaiting:      true,
		BackgroundStalledSince: proto.UnixTime32Of(stalledAt),
	}
	rtRow.SetBackgroundEnded([]proto.BackgroundTask{
		{ID: "sh_stale_1", Kind: proto.BackgroundTaskKindShell, Status: proto.BackgroundTaskStatusCompleted, StartedAt: endedStale.Add(-time.Minute), EndedAt: &endedStale},
		{ID: "sh_done_1", Kind: proto.BackgroundTaskKindShell, Description: "Build", Command: "npm run build", Status: proto.BackgroundTaskStatusCompleted, StartedAt: started, EndedAt: &endedRecent},
	})

	pane := proto.Session{SessionID: "ses_oc_bg", Agent: "opencode", Status: proto.StatusDone}
	MergeOpencodeRow(&pane, rtRow, recentOnly)
	if len(pane.Background) != 1 || pane.Background[0].ID != "sh_run_1" || pane.Background[0].Description != "Run tests" || pane.Background[0].Command != "npm test" {
		t.Fatalf("merged Background = %+v", pane.Background)
	}
	if !pane.BackgroundWaiting || pane.BackgroundStalledSince != proto.UnixTime32Of(stalledAt) {
		t.Fatalf("merged wait/stall = (%v, %v)", pane.BackgroundWaiting, pane.BackgroundStalledSince)
	}
	if got := pane.BackgroundEnded(); len(got) != 1 || got[0].ID != "sh_done_1" || got[0].Status != proto.BackgroundTaskStatusCompleted {
		t.Fatalf("merged BackgroundEnded = %+v", got)
	}

	// Clearing running tasks on the runtime clears Background, waiting, and stall on the merged pane.
	finishedAt := now.Add(-10 * time.Second)
	rtCleared := proto.Session{SessionID: "ses_oc_bg", Title: "Background shell test", Status: proto.StatusDone}
	rtCleared.SetBackgroundEnded([]proto.BackgroundTask{
		{ID: "sh_done_1", Kind: proto.BackgroundTaskKindShell, Status: proto.BackgroundTaskStatusCompleted, StartedAt: started, EndedAt: &endedRecent},
		{ID: "sh_run_1", Kind: proto.BackgroundTaskKindShell, Status: proto.BackgroundTaskStatusFailed, StartedAt: started, EndedAt: &finishedAt},
	})
	MergeOpencodeRow(&pane, rtCleared, recentOnly)
	if len(pane.Background) != 0 || pane.BackgroundWaiting || pane.BackgroundStalledSince != 0 {
		t.Fatalf("cleared pane kept stale running fields: bg=%+v waiting=%v stalled=%v", pane.Background, pane.BackgroundWaiting, pane.BackgroundStalledSince)
	}
	if got := pane.BackgroundEnded(); len(got) != 2 || got[1].ID != "sh_run_1" || got[1].Status != proto.BackgroundTaskStatusFailed {
		t.Fatalf("cleared pane BackgroundEnded = %+v", got)
	}

	// Stopped panes (offline or interrupted) clear running tasks while retaining recent ended outcomes.
	for _, stopped := range []string{proto.StatusOffline, proto.StatusInterrupted} {
		s := proto.Session{SessionID: "ses_oc_bg", Agent: "opencode", Status: stopped}
		MergeOpencodeRow(&s, rtRow, recentOnly)
		if len(s.Background) != 0 || s.BackgroundWaiting || s.BackgroundStalledSince != 0 {
			t.Fatalf("%s pane kept running fields: bg=%+v waiting=%v stalled=%v", stopped, s.Background, s.BackgroundWaiting, s.BackgroundStalledSince)
		}
		if got := s.BackgroundEnded(); len(got) != 1 || got[0].ID != "sh_done_1" {
			t.Fatalf("%s pane dropped recent ended task: %+v", stopped, got)
		}
	}
}
