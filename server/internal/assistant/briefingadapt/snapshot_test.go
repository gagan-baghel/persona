package briefingadapt

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/modapi"
)

func TestSnapshotCountsAcrossDelivery(t *testing.T) {
	for _, size := range []int{RowsMax, RowsMax + 1, ModelRows, ModelRows + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			host := newFakeHost(t)
			now := time.Now()
			for index := range size {
				id := fmt.Sprintf("review-%d", index)
				host.tasks.board = append(host.tasks.board, modapi.BriefBoardRow{Blocking: true, Summary: "question"}, modapi.BriefBoardRow{ID: id, Summary: id})
				host.tasks.done = append(host.tasks.done, modapi.BriefDone{ID: id}, modapi.BriefDone{Title: "closed"})
			}
			run := newRunner(host)
			run.Start(t.Context(), modapi.BriefTaskInfo{ID: "morning"}, now)
			model := host.prompts.lastBrief
			if model.WaitingTotal != size || model.AcceptTotal != size || model.DoneTotal != size ||
				len(model.Waiting) != min(size, ModelRows) || len(model.Accept) != min(size, ModelRows) || len(model.Done) != RowsMax {
				t.Fatalf("model totals or prefixes disagree: %+v", model)
			}
			host.tasks.board, host.tasks.done = nil, nil
			run.Sent(modapi.BriefScheduleRun{RefID: "morning", SessionID: "chat", Due: now})
			claimed, _ := run.Claim("chat", "⏰ Morning", "turn", false)
			card, plain, shown := run.briefCardWithHeader(claimed.Facts, "Morning", "", "")
			push := run.Push("chat", "en", true)
			for key, heading := range map[string]string{"waiting": "Waiting for you (%d)", "accept": "To verify (%d)", "done": "%d done"} {
				if !strings.Contains(push, fmt.Sprintf("count_%s=%d", key, size)) || !strings.Contains(card.JSON(), fmt.Sprintf(heading, size)) {
					t.Fatalf("missing %s total: push %s, card %s", key, push, card.JSON())
				}
			}
			if len(shown) != RowsMax || !strings.Contains(plain, fmt.Sprintf("To verify (%d)", size)) {
				t.Fatalf("visible actions=%d, card=%s", len(shown), plain)
			}
			for _, text := range []string{plain, card.JSON()} {
				if size == RowsMax && strings.Contains(text, "more, see") || size > RowsMax && strings.Count(text, fmt.Sprintf("and %d more", size-RowsMax)) != 3 {
					t.Fatalf("incorrect card overflow: %s", text)
				}
			}
			body := host.feed.items[0].body.(modapi.BriefBody)
			if len(body.Waiting) != size || len(body.Accept) != size || body.DoneTotal != size {
				t.Fatalf("lost feed rows: %+v", body)
			}
		})
	}
}

func TestSnapshotBoundsBeforeRetention(t *testing.T) {
	for _, extra := range []int{0, 1} {
		host := newFakeHost(t)
		host.tasks.failures = []modapi.BriefFailure{{ID: "morning", Kind: "routine"}}
		for index := range RowsMax + extra {
			host.tasks.failures = append(host.tasks.failures, modapi.BriefFailure{ID: fmt.Sprint(index)})
			host.later.rows = append(host.later.rows, modapi.BriefBoardRow{Summary: "original"})
		}
		host.tasks.failTotal = len(host.tasks.failures)
		host.later.total = len(host.later.rows)
		run := newRunner(host)
		facts := run.FactsAt(t.Context(), time.Now(), "morning")
		host.later.rows[0].Summary = "changed"
		if len(facts.Failed) != RowsMax || facts.FailedTotal != RowsMax+extra || len(facts.Later) != RowsMax || facts.LaterTotal != RowsMax+extra || facts.Later[0].Summary != "original" {
			t.Fatalf("retained stale or unbounded source rows: failed %d/%d, later %d/%d %q", len(facts.Failed), facts.FailedTotal, len(facts.Later), facts.LaterTotal, facts.Later[0].Summary)
		}
	}
}

func TestKnownHiddenRowsSurviveFiltering(t *testing.T) {
	host := newFakeHost(t)
	host.tasks.failures = []modapi.BriefFailure{{Kind: "routine", ID: "morning"}, {Title: "failed"}}
	host.tasks.failTotal = 9
	host.later.rows = []modapi.BriefBoardRow{{Summary: "deferred"}}
	host.later.total = 6
	run := newRunner(host)
	run.Start(t.Context(), modapi.BriefTaskInfo{ID: "morning"}, time.Now())
	facts := run.ofTask("morning").Facts
	model := host.prompts.lastBrief
	if model.FailedTotal != 8 || len(model.Failed) != 1 || model.LaterTotal != 6 {
		t.Fatalf("model = %+v", model)
	}
	card, plain, _ := run.briefCardWithHeader(facts, "Morning", "", "")
	for _, text := range []string{plain, card.JSON()} {
		for _, want := range []string{"8 not through", "and 7 more", "Can wait (6)", "and 5 more"} {
			if !strings.Contains(text, want) {
				t.Fatalf("missing %q: %s", want, text)
			}
		}
	}
	if push := run.CountsIn(facts, "en"); !strings.Contains(push, "count_failed=8") || !strings.Contains(push, "count_later=6") {
		t.Fatalf("push = %s", push)
	}
}

func TestProgressAndFollowUpLimits(t *testing.T) {
	for _, extra := range []int{0, 1, 17} {
		host := newFakeHost(t)
		now := time.Now()
		host.tasks.board = []modapi.BriefBoardRow{{ID: "review"}}
		host.todos.open = []modapi.BriefTodoProgress{{ID: "review", Active: true}, {ID: "idle"}}
		for index := range ProgressMax + extra {
			id := fmt.Sprintf("active-%02d", ProgressMax+extra-index)
			host.todos.open = append(host.todos.open, modapi.BriefTodoProgress{ID: id, Active: true})
		}
		for index := range FollowingMax + extra {
			since := now.Add(-time.Duration(25+index) * time.Hour)
			id := fmt.Sprintf("follow-%02d", index)
			host.inbox.signals = append(host.inbox.signals, modapi.BriefInboxSignal{
				ID: id, Title: id, Open: true, Now: inboxNowWaiting, WaitingSince: &since, CheckAt: &now,
			})
		}
		run := newRunner(host)
		facts := run.FactsAt(t.Context(), now, "evening")
		run.ModelText(facts)
		model := host.prompts.lastBrief
		if len(model.Progress) != ProgressMax || model.ProgressTotal != ProgressMax+extra || facts.Progress[0].ID != "active-01" {
			t.Fatalf("progress = %+v, total %d", facts.Progress, model.ProgressTotal)
		}
		card, plain, _ := run.briefCardWithHeader(facts, "Evening", "", "")
		heading := fmt.Sprintf("In progress (%d)", ProgressMax+extra)
		if !strings.Contains(card.JSON(), heading) || !strings.Contains(plain, heading) {
			t.Fatalf("missing progress count: %s", plain)
		}
		if len(model.InboxWaiting) != FollowingMax || len(model.InboxDue) != FollowingMax ||
			model.InboxWaiting[0].Title != fmt.Sprintf("follow-%02d", FollowingMax+extra-1) || model.InboxDue[0].Title != "follow-00" {
			t.Fatalf("follow-up lists = %v / %v", model.InboxWaiting, model.InboxDue)
		}
		for _, text := range []string{card.JSON(), plain, fmt.Sprint(model.InboxWaiting), fmt.Sprint(model.InboxDue)} {
			if extra == 0 && strings.Contains(text, "more, see") || extra > 0 && !strings.Contains(text, fmt.Sprintf("and %d more", extra)) {
				t.Fatalf("wrong tail for %d omitted: %s", extra, text)
			}
		}
		if strings.Contains(plain, "follow-") || strings.Contains(card.JSON(), "follow-") {
			t.Fatal("model-only follow-ups leaked to delivery")
		}
	}
}

type partialSource struct{ factSource }

func (source partialSource) read(ctx context.Context, now time.Time, self string) factRead {
	read := source.factSource.read(ctx, now, self)
	read.truncated = true
	return read
}

func TestSourceTruncationIsNotAnExactCount(t *testing.T) {
	for _, size := range []int{0, 1, RowsMax, ModelRows} {
		host := newFakeHost(t)
		host.tasks.board = make([]modapi.BriefBoardRow, size)
		run := newRunner(host)
		run.source = partialSource{run.source}
		model, skipped := run.StartUnlessQuiet(t.Context(), modapi.BriefTaskInfo{ID: "morning"}, time.Now(), func() bool { return true })
		if skipped || host.tasks.digestMarked {
			t.Fatal("an incomplete read was treated as a complete digest")
		}
		run.Sent(modapi.BriefScheduleRun{RefID: "morning", SessionID: "chat"})
		facts := run.SessionRun("chat").Facts
		card, plain, _ := run.briefCardWithHeader(facts, "Morning", "", "")
		for _, text := range []string{model, card.JSON(), plain, run.Push("chat", "en", true)} {
			if !strings.Contains(text, "This review is incomplete") || strings.Contains(text, "count_none") || size <= RowsMax && strings.Contains(text, "more, see") {
				t.Fatalf("invented or dropped an unknown remainder at %d: %s", size, text)
			}
		}
	}
}

func TestFleetWaitCanceledAndPartialSources(t *testing.T) {
	host := newFakeHost(t)
	host.tasks.fleetReady = false
	host.tasks.loc = nil
	host.tasks.overviewErr = errors.New("offline")
	host.tasks.board = []modapi.BriefBoardRow{{Blocking: true}, {ID: "review"}}
	run := newRunner(host)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	run.Start(ctx, modapi.BriefTaskInfo{ID: "morning"}, time.Now())
	facts := run.ofTask("morning").Facts
	if facts.Overview != nil || facts.Loc != time.UTC || !facts.WaitingUnknown || len(facts.Waiting) != 0 || len(facts.Accept) != 1 || !host.prompts.lastBrief.WaitingUnknown {
		t.Fatalf("restart dropped independent facts or reported an empty board: %+v", facts)
	}
	host.tasks.board = nil
	if got := run.CountsIn(run.FactsAt(ctx, time.Now(), "morning"), "en"); !strings.Contains(got, "waiting_unknown") {
		t.Fatalf("unread fleet reported as clear: %q", got)
	}
}

type warmingTasks struct {
	*fakeTasks
	readyAt time.Time
}

func (tasks warmingTasks) FleetReady() bool { return !time.Now().Before(tasks.readyAt) }

func TestFleetWaitAndEmptySources(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newFakeHost(t)
		host.tasks.fleetReady = false
		run := newRunner(host)
		start := time.Now()
		run.Start(t.Context(), modapi.BriefTaskInfo{ID: "morning"}, start)
		if time.Since(start) != time.Duration(FleetWait)*time.Second || !run.ofTask("morning").Facts.WaitingUnknown {
			t.Fatalf("fleet timeout = %v, facts = %+v", time.Since(start), run.ofTask("morning").Facts)
		}
		start = time.Now()
		run.source = hostFacts{tasks: warmingTasks{host.tasks, start.Add(time.Second / 2)}}
		run.Start(t.Context(), modapi.BriefTaskInfo{ID: "evening"}, start)
		if time.Since(start) != time.Second || run.ofTask("evening").Facts.WaitingUnknown {
			t.Fatalf("did not stop at the first ready poll: %v", time.Since(start))
		}
	})
	empty := newRunner(nil)
	now := time.Now()
	if facts := empty.FactsAt(t.Context(), now, "evening"); facts.At != now || facts.Loc != time.UTC || facts.Day != nil || empty.ModelText(facts) != "" {
		t.Fatalf("empty sources = %+v", facts)
	}
	partial := newRunner(nil)
	partial.source = hostFacts{later: &fakeLater{total: 3}}
	if facts := partial.FactsAt(t.Context(), now, "morning"); facts.LaterTotal != 3 || facts.Loc != time.UTC {
		t.Fatalf("unrelated port loss dropped later count: %+v", facts)
	}
}

func TestBookDropsExpiredTasksAndSessions(t *testing.T) {
	run := newRunner(nil)
	old := &modapi.BriefRun{Facts: &modapi.BriefSnapshot{At: time.Now().Add(-Keep)}, MirrorTurn: "old"}
	run.SetTaskRun("stale", old)
	run.SetSessionRun("chat", old)
	if run.TaskRunCount() != 0 || run.attach(modapi.BriefScheduleRun{RefID: "stale", SessionID: "late"}) != nil || run.HasSession("chat") {
		t.Fatal("expired runs can still attach or remain in the task count")
	}
	if _, duplicate := run.Claim("chat", "⏰ Morning", "old", false); duplicate {
		t.Fatal("an expired claim still owns the turn")
	}
}

func TestBookConcurrentRetentionBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := newRunner(nil)
		started := time.Now()
		var group sync.WaitGroup
		for index := range 32 {
			group.Go(func() {
				key := fmt.Sprint(index)
				input := &modapi.BriefRun{Facts: &modapi.BriefSnapshot{At: started, DoneTotal: index}}
				run.SetTaskRun(key, input)
				run.SetSessionRun(key, input)
				if got := run.ofTask(key); got == nil || got.Facts.DoneTotal != index {
					t.Errorf("lost task %s", key)
				}
				if got := run.SessionRun(key); got == nil || got.Facts.DoneTotal != index {
					t.Errorf("lost session %s", key)
				}
			})
		}
		group.Wait()
		<-time.After(Keep - time.Nanosecond)
		if run.TaskRunCount() != 32 || !run.HasSession("0") {
			t.Fatal("fresh entries expired early")
		}
		run.SetTaskRun("new", &modapi.BriefRun{Facts: &modapi.BriefSnapshot{At: time.Now()}})
		<-time.After(time.Nanosecond)
		for index := range 32 {
			group.Go(func() {
				key := fmt.Sprint(index)
				if run.attach(modapi.BriefScheduleRun{RefID: key, SessionID: "late"}) != nil || run.HasSession(key) || run.ofTask(key) != nil {
					t.Errorf("stale entry %s was retained", key)
				}
			})
		}
		group.Wait()
		if run.TaskRunCount() != 1 || run.ofTask("new") == nil || len(run.book.bySession) != 0 {
			t.Fatal("expiry did not prune both indexes or removed a fresh run")
		}
	})
}

func TestClaimReceiptOutlivesFactsButNotItsOwnKeep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := newRunner(newFakeHost(t))
		run.SetTaskRun("morning", &modapi.BriefRun{Facts: &modapi.BriefSnapshot{At: time.Now()}})
		run.attach(modapi.BriefScheduleRun{RefID: "morning", SessionID: "chat", Due: time.Now()})
		<-time.After(time.Minute)
		if claimed, _ := run.Claim("chat", "⏰ Morning", "turn", false); claimed == nil {
			t.Fatal("did not claim live facts")
		}
		<-time.After(Keep - time.Minute)
		if run.HasSession("chat") || run.Push("chat", "en", true) != "" || len(run.book.bySession) != 0 {
			t.Fatal("the receipt retained expired facts")
		}
		if claimed, duplicate := run.Claim("chat", "⏰ Morning", "turn", false); claimed != nil || !duplicate {
			t.Fatal("replayed completion would send an ordinary card")
		}
		if _, duplicate := run.Claim("chat", "Follow up", "other", false); duplicate {
			t.Fatal("the receipt swallowed a later turn")
		}
		<-time.After(time.Minute)
		if _, duplicate := run.Claim("chat", "⏰ Morning", "turn", false); duplicate || len(run.book.mirrors) != 0 {
			t.Fatal("receipt was not released")
		}
	})
}

func TestConcurrentRunClaimsAndPushes(t *testing.T) {
	run := newRunner(newFakeHost(t))
	input := &modapi.BriefRun{Facts: &modapi.BriefSnapshot{At: time.Now(), DoneTotal: 17}}
	testPlan(t, input.Facts)
	run.SetTaskRun("morning", input)
	var attached, claimed, pushed atomic.Int32
	var group sync.WaitGroup
	for range 32 {
		group.Go(func() {
			if run.attach(modapi.BriefScheduleRun{RefID: "morning", SessionID: "chat"}) != nil {
				attached.Add(1)
			}
			if got, duplicate := run.Claim("chat", "⏰ Morning", "turn", false); got != nil {
				claimed.Add(1)
			} else if !duplicate {
				t.Error("lost the claimed turn")
			}
			if text := run.Push("chat", "en", true); text != "" {
				pushed.Add(1)
				if !strings.Contains(text, "count_done=17") {
					t.Errorf("push = %q", text)
				}
			}
		})
	}
	group.Wait()
	if attached.Load() != 1 || claimed.Load() != 1 || pushed.Load() != 1 || run.TaskRunCount() != 0 {
		t.Fatalf("attached=%d claimed=%d pushed=%d", attached.Load(), claimed.Load(), pushed.Load())
	}
	if input.Pushed || input.MirrorTurn != "" {
		t.Fatal("book updates escaped to the caller's run")
	}
	observed := run.SessionRun("chat")
	observed.Pushed = false
	if run.Push("chat", "en", true) != "" {
		t.Fatal("inspection reset the delivery state")
	}
}

func TestBookConcurrentReplacement(t *testing.T) {
	run := newRunner(nil)
	var group sync.WaitGroup
	for index := range 32 {
		group.Go(func() {
			input := &modapi.BriefRun{Label: fmt.Sprint(index), Facts: &modapi.BriefSnapshot{At: time.Now(), DoneTotal: index}}
			for range 16 {
				run.SetTaskRun("task", input)
				run.attach(modapi.BriefScheduleRun{RefID: "task", SessionID: "chat"})
				run.SetSessionRun("chat", input)
				run.Claim("chat", "⏰ Morning", "turn", false)
				run.Push("chat", "en", true)
				if current := run.SessionRun("chat"); current != nil {
					if current.Label != fmt.Sprint(current.Facts.DoneTotal) || current.MirrorTurn != "" && current.MirrorTurn != "turn" {
						t.Errorf("mixed snapshots: %+v", current)
					}
					current.Pushed = false
				}
				run.SetSessionRun("chat", nil)
			}
		})
	}
	group.Wait()
	if run.HasSession("chat") || run.TaskRunCount() != 0 {
		t.Fatal("deleted or attached run was retained")
	}
}

func TestFollowUpTimeAndIDOrder(t *testing.T) {
	now := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-24 * time.Hour)
	old := cutoff.Add(-time.Nanosecond)
	items := []modapi.BriefInboxSignal{
		{ID: "d", Title: "d", Open: true, Now: inboxNowCheckDue},
		{ID: "b", Title: "b", Open: true, Now: inboxNowWaiting, WaitingSince: &old, CheckAt: &now},
		{ID: "c", Title: "c", Open: true, Now: inboxNowFollowUpAsk},
		{ID: "a", Title: "a", Open: true, Now: inboxNowWaiting, WaitingSince: &old, CheckAt: &now},
		{ID: "z", Title: "z", Open: true, Now: inboxNowWaiting, WaitingSince: &cutoff},
	}
	waiting, due := Following(items, now, nil)
	want := []modapi.BriefFollow{{Title: "a"}, {Title: "b"}, {Title: "c"}, {Title: "d"}}
	if !slices.Equal(waiting, want[:2]) || !slices.Equal(due, want) {
		t.Fatalf("waiting = %v, due = %v", waiting, due)
	}
}

func TestDayKeepsLongestGapsInLocalTimeOrder(t *testing.T) {
	loc := time.FixedZone("owner", 2*60*60)
	start := time.Date(2026, 12, 31, 21, 50, 0, 0, time.UTC)
	now := start.Add(2 * time.Hour)
	rec := modapi.BriefDayRecording{StartedAt: start, SpanStart: start, SpanEnd: now, HasCoverage: true,
		Gaps: []modapi.BriefDayCoverageGap{
			{From: 3000, To: 3060}, {From: 2400, To: 2460}, {From: 1800, To: 1920}, {From: 1800, To: 1980},
			{From: 1200, To: 1260}, {From: 600, To: 720}, {From: 0, To: 60},
		},
	}
	day := dayFrom([]modapi.BriefDayRecording{rec}, now, loc)
	want := []string{"12-31 23:50–12-31 23:51", "00:00–00:02", "00:10–00:11", "00:20–00:23", "00:20–00:22"}
	if day.Date != "2027-01-01" || len(day.Gaps) != 1 || !slices.Equal(day.Gaps[0].Ranges, want) ||
		day.Gaps[0].Count != 7 || !day.Gaps[0].More || day.Gaps[0].Minutes != 11 {
		t.Fatalf("day = %+v", day)
	}
}

func TestDayOrdersRecapRowsByInstantAndKeepsTiesStable(t *testing.T) {
	start := time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)
	rec := func(at time.Time, label string) modapi.BriefDayRecording {
		return modapi.BriefDayRecording{StartedAt: at, SpanStart: at, SpanEnd: at.Add(time.Hour),
			Recap: &modapi.BriefDayRecap{
				Timeline: []modapi.BriefDayTimelineEntry{{Title: label}},
				Actions:  []modapi.BriefDayRecapAction{{What: label}},
			}}
	}
	recs := []modapi.BriefDayRecording{rec(start.Add(time.Second), "later"), rec(start, "first"), rec(start, "second")}
	day := dayFrom(recs, start.Add(time.Hour), time.UTC)
	for i, want := range []string{"first", "second", "later"} {
		if day.Timeline[i].Title != want || day.Actions[i].What != want {
			t.Fatalf("timeline = %v, actions = %v", day.Timeline, day.Actions)
		}
	}
}
