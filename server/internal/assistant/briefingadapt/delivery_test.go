package briefingadapt

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/modapi"
)

func TestUnsentRetryReusesPendingFacts(t *testing.T) {
	for _, report := range []bool{false, true} {
		host := newFakeHost(t)
		runner := newRunner(host)
		start := runner.Start
		if report {
			start = runner.StartReport
		}
		at := time.Now().UTC()
		task := modapi.BriefTaskInfo{ID: "evening", Facts: !report, Report: report}
		first := start(t.Context(), task, at)
		facts := runner.ofTask(task.ID).Facts
		host.tasks.board = []modapi.BriefBoardRow{{ID: "new"}}
		if got := start(t.Context(), task, at.In(time.FixedZone("other", 3600))); got != first || runner.ofTask(task.ID).Facts != facts {
			t.Fatal("a confirmed-unsent retry advanced the digest or changed its facts")
		}
		start(t.Context(), task, at.Add(time.Minute))
		if runner.ofTask(task.ID).Facts == facts {
			t.Fatal("a later occurrence inherited the previous snapshot")
		}
	}
}

func TestLostFeedReplyAndConcurrentFailure(t *testing.T) {
	host := newFakeHost(t)
	runner := newRunner(host)
	ctx := t.Context()
	due := time.Now().UTC()
	task := modapi.BriefTaskInfo{ID: "morning", Facts: true}
	trigger := modapi.BriefScheduleRun{ID: "first", RefID: task.ID, SessionID: "chat", Due: due}
	committed := map[string]int{}
	runner.delivery.appendOnce = func(_ context.Context, id, session, kind, ref string, body any) error {
		committed[id]++
		return context.DeadlineExceeded
	}
	runner.SetTaskRun(task.ID, &modapi.BriefRun{Facts: &modapi.BriefSnapshot{At: due, Lang: "en", SourceSync: []string{"Source delayed"}}})
	runner.Sent(trigger)
	trigger.Due = due.In(time.FixedZone("offset", 5*3600))
	var group sync.WaitGroup
	for range 16 {
		group.Go(func() { runner.Fallback(ctx, trigger, task, modapi.BriefDevice{}) })
	}
	group.Wait()
	id := FallbackID(task.ID, due)
	if len(committed) != 2 || committed["feed_brief_run_"+id] != 2 || committed["feed_brief_source_sync_"+id] != 2 || len(host.delivery.fallbacks) != 1 {
		t.Fatalf("response loss forked the feed or repeated notification: %v, %d sends", committed, len(host.delivery.fallbacks))
	}
	if !host.schedule.claimed[task.ID+"@"+due.Format(time.RFC3339Nano)] || host.delivery.fallbacks[0].ID != id {
		t.Fatal("legacy receipt and notification IDs changed")
	}
}

func TestDeliveryClaimsSurviveRestartAndOffsetChange(t *testing.T) {
	host := newFakeHost(t)
	ctx := t.Context()
	due := time.Now().UTC()
	for index, trigger := range []modapi.BriefScheduleRun{
		{RefID: "morning", SessionID: "chat", Due: due},
		{RefID: "morning", SessionID: "new-chat", Due: due.In(time.FixedZone("owner", -7*3600)), Retried: true},
		{RefID: "morning", SessionID: "chat", Due: due.AddDate(0, 0, 1)},
		{RefID: "other", SessionID: "chat", Due: due},
	} {
		runner := newRunner(host)
		runner.Start(ctx, modapi.BriefTaskInfo{ID: trigger.RefID, Facts: true}, time.Now())
		runner.Sent(trigger)
		card, mirrorKey, claimed := runner.ClaimMirror(trigger.SessionID, "⏰ Brief", "turn", false)
		push, pushKey, suppress := runner.ClaimPush(trigger.SessionID, "en", true)
		if duplicate := index == 1; claimed != duplicate || suppress != duplicate || (card == nil) != duplicate || (push == "") != duplicate {
			t.Fatalf("occurrence %d: card=%t claimed=%t push=%q", index, card != nil, claimed, push)
		}
		if index == 0 {
			id := FallbackID(trigger.RefID, due)
			if mirrorKey != "sent:mirror:"+id || pushKey != "sent:push:"+id {
				t.Fatalf("receipt keys changed: %q %q", mirrorKey, pushKey)
			}
		}
	}
	if host.delivery.listed != 3 || len(host.feed.items) != 3 {
		t.Fatalf("listed=%d feed=%d", host.delivery.listed, len(host.feed.items))
	}
}

func TestLateFailureCannotDeliverNextBriefing(t *testing.T) {
	host := newFakeHost(t)
	runner := newRunner(host)
	now := time.Now().UTC()
	task := modapi.BriefTaskInfo{ID: "daily", Report: true}
	trigger := modapi.BriefScheduleRun{ID: "new", RefID: task.ID, SessionID: "chat", Due: now}
	runner.StartReport(t.Context(), task, now)
	runner.Sent(trigger)
	old := trigger
	old.ID = "old"
	old.Due = now.AddDate(0, 0, -1)
	runner.Fallback(t.Context(), old, task, modapi.BriefDevice{})
	if len(host.delivery.fallbacks) != 0 || len(host.schedule.claimed) != 0 {
		t.Fatal("late watcher consumed a different occurrence's facts")
	}
}

func TestUnboundSnapshotCannotAuthorizeDelivery(t *testing.T) {
	host := newFakeHost(t)
	runner := newRunner(host)
	runner.SetSessionRun("chat", &modapi.BriefRun{Facts: &modapi.BriefSnapshot{At: time.Now()}})
	if card, claimed := runner.Claim("chat", "⏰ Morning", "turn", false); card != nil || !claimed {
		t.Fatal("unbound facts authorized a mirror")
	}
	if text, _, blocked := runner.ClaimPush("chat", "en", true); !blocked || text != "" || host.delivery.listed != 0 || len(host.schedule.claimed) != 0 {
		t.Fatal("unbound facts were listed or consumed a receipt")
	}
}
