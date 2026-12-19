package availability

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// The read: waits by what the conversation was doing, the main conversation's per day, round time by what started
// the round with the share the owner did not start, and queue waits by kind.
func TestSummarizeAvailability(t *testing.T) {
	day := time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)
	ev := func(at time.Time, session, kind string, detail map[string]any) db.WorkEvent {
		b, _ := json.Marshal(detail) // as the store returns them
		var d map[string]any
		_ = json.Unmarshal(b, &d)
		return db.WorkEvent{At: at, MachineID: "server", SessionID: session, Kind: kind, Detail: d}
	}
	events := []db.WorkEvent{
		ev(day, "main", ReplyWaitEvent, map[string]any{"state": WaitIdle, "wait": 2.0, "main": true, "open_tasks": 3}),
		ev(day, "main", ReplyWaitEvent, map[string]any{"state": WaitIdle, "wait": 4.0, "main": true, "open_tasks": 12}),
		ev(day, "main", ReplyWaitEvent, map[string]any{"state": WaitBackground, "wait": 90.0, "main": true}),
		ev(day.Add(24*time.Hour), "main", ReplyWaitEvent, map[string]any{"state": WaitIdle, "wait": 1800.0, "main": true, "unanswered": true}),
		ev(day, "side", ReplyWaitEvent, map[string]any{"state": waitOwnerRound, "wait": 7.0, "main": false}),
		ev(day, "main", RoundEvent, map[string]any{"source": RoundOwner, "seconds": 30.0, "main": true}),
		ev(day, "main", RoundEvent, map[string]any{"source": proto.SourceSupervision, "seconds": 60.0, "main": true}),
		ev(day, "main", RoundEvent, map[string]any{"source": proto.SourceSupervision, "seconds": 30.0, "main": true}),
		ev(day, "main", RoundEvent, map[string]any{"source": RoundOther, "seconds": 600.0, "main": true}),
		ev(day, "side", RoundEvent, map[string]any{"source": RoundOwner, "seconds": 5.0, "main": false}),
		ev(day, "main", QueueWaitEvent, map[string]any{"kind": proto.SourceSupervision, "wait": 600.0, "depth": 3, "main": true}),
		ev(day, "side", QueueWaitEvent, map[string]any{"kind": proto.SourceSupervision, "wait": 900.0, "depth": 4, "main": false}),
		ev(day, "main", QueueWaitEvent, map[string]any{"kind": proto.SourceNotice, "wait": 20.0, "depth": 1, "main": true}),
	}
	got := SummarizeAvailability(48, day.Add(-time.Hour), events, time.UTC, nil, []QueuedNow{{Conversation: "main", Main: true, Depth: 1, OldestSeconds: 5}})
	if w := got.ReplyWait.Main[WaitIdle]; w.N != 3 || w.Median != 4 || w.P90 != 1800 || w.Unanswered != 1 {
		t.Fatalf("main idle %+v", w)
	}
	if w := got.ReplyWait.Main[WaitBackground]; w.N != 1 || w.P90 != 90 {
		t.Fatalf("main background %+v", w)
	}
	if _, ok := got.ReplyWait.Main[waitOwnerRound]; ok || got.ReplyWait.All[waitOwnerRound].N != 1 {
		t.Fatalf("another conversation's wait: %+v", got.ReplyWait)
	}
	if d := got.ReplyWait.MainDays; len(d) != 2 || d[0].Day != "2026-03-03" || d[0].Unanswered != 1 || d[1].N != 3 || d[1].P90 != 90 ||
		d[0].OpenTasks != nil || d[1].OpenTasks == nil || *d[1].OpenTasks != 12 {
		t.Fatalf("main days %+v", d)
	}
	if len(got.BackgroundShare) != 2 {
		t.Fatalf("background share %+v", got.BackgroundShare)
	}
	main, side := got.BackgroundShare[0], got.BackgroundShare[1]
	if main.Conversation != "main" || !main.Main || main.Seconds[proto.SourceSupervision] != 90 || main.Rounds[proto.SourceSupervision] != 2 ||
		main.Rounds[RoundOwner] != 1 || main.Seconds[RoundOther] != 600 || main.BackgroundShare != 0.75 { // "other" is on neither side

		t.Fatalf("main rounds %+v", main)
	}
	if side.Conversation != "side" || side.Main || side.BackgroundShare != 0 {
		t.Fatalf("side rounds %+v", side)
	}
	if q := got.QueueWait.ByKind[proto.SourceSupervision]; q.N != 2 || q.MaxSeconds != 900 || q.MaxDepth != 4 {
		t.Fatalf("queue wait %+v", q)
	}
	if q := got.QueueWait.MainByKind[proto.SourceSupervision]; q.N != 1 || q.P90 != 600 || q.MaxSeconds != 600 || q.MaxDepth != 3 {
		t.Fatalf("the main conversation's queue wait %+v", q)
	}
	if len(got.QueueWait.QueuedNow) != 1 || got.QueueWait.ByKind[proto.SourceNotice].MaxDepth != 1 {
		t.Fatalf("queue %+v", got.QueueWait)
	}
	empty, err := json.Marshal(SummarizeAvailability(24, time.Time{}, nil, time.UTC, nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"hours":24,"reply_wait":{"all":{},"main":{},"main_days":[]},"background_share":[],"queue_wait":{"by_kind":{},"main_by_kind":{},"queued_now":[]},"ask_outcome":{},"supervision":{"by_model":[],"days":[]},"rework":{"by_tier_model":[]}}`; string(empty) != want {
		t.Fatalf("no events:\n%s\nwant\n%s", empty, want)
	}
}
