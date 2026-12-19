//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// The provenance is read back from the transcript: a new manager with no state of the earlier one decides the same,
// an error is never quiet, a completion judged on a session that moved on since is not quiet, and a conversation no
// asked task posts into is not read at all.
func TestQuietScheduledInputAfterRestart(t *testing.T) {
	ctx := context.Background()
	n := newFakeHub().withMachine()
	st := &memStore{}
	s := newServiceOn(t, n, st)
	setSettings(t, s, func(v *Settings) { v.Main, v.MachineID = "main-1", "server" })
	task := schedule.Task{ID: "fu_p", Title: "Patrol", Prompt: "Check the pending work", Repeat: schedule.RepeatInterval, EveryMinutes: 30,
		At: time.Now().Add(time.Hour), Enabled: true, MachineID: "server", SessionID: "lead1", Push: schedule.PushAsked}
	sc, err := s.schedule().LockedSchedule(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = s.schedule().SaveLocked(sc, []schedule.Task{task}) // stored, so the restarted manager reads it back
	sc.Mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	sess := proto.Session{SessionID: "lead1", Cwd: "/home/u/.persona/assistant", Assistant: true, Status: proto.StatusDone,
		LastText: "Nothing new", UpdatedAt: time.Now(), Rev: 7}
	n.setSessions("server", sess, proto.Session{SessionID: "other", Assistant: true, Status: proto.StatusDone, LastText: "x", UpdatedAt: sess.UpdatedAt})
	b, err := json.Marshal([]proto.Item{{Role: "user", Kind: proto.KindText, Text: prompts.MessageSourceText(task.Prompt, schedule.TaskMessageSource(task))},
		{Role: "assistant", Kind: proto.KindText, Text: "Nothing new"}})
	if err != nil {
		t.Fatal(err)
	}
	var restored []proto.Item
	if err := json.Unmarshal(b, &restored); err != nil {
		t.Fatal(err)
	}
	n.mu.Lock()
	n.items = restored
	n.mu.Unlock()
	again := newServiceOn(t, n, st)
	if !again.schedule().QuietScheduledInput(ctx, "server", sess) || !again.quietTaskTurn(ctx, "server", "lead1") {
		t.Fatal("a restarted manager does not read the asked input back")
	}
	failed := sess
	failed.TurnError = "model unavailable"
	if again.schedule().QuietScheduledInput(ctx, "server", failed) {
		t.Error("an error completion was suppressed")
	}
	stale := sess
	stale.Rev = 6 // the callback's copy is older than the session now: another turn may have run since
	if again.schedule().QuietScheduledInput(ctx, "server", stale) {
		t.Error("a completion judged on an older copy of the session was suppressed")
	}
	// A new turn starts while the items are read: the read may be that turn's, so nothing is hidden.
	n.hookReads(receiptHooks{after: func(int) {
		moved := sess
		moved.Status, moved.Rev, moved.UpdatedAt = proto.StatusWorking, sess.Rev+1, sess.UpdatedAt.Add(time.Second)
		n.setSessions("server", moved)
	}})
	if again.schedule().QuietScheduledInput(ctx, "server", sess) {
		t.Error("a completion was suppressed although a new turn started during the read")
	}
	n.hookReads(receiptHooks{})
	if again.schedule().QuietScheduledInput(ctx, "server", proto.Session{SessionID: "other", Assistant: true, Status: proto.StatusDone, LastText: "x"}) {
		t.Error("a conversation no asked task posts into was quiet")
	}
	n.mu.Lock()
	reads := n.itemReads
	n.mu.Unlock()
	if reads != 0 {
		t.Errorf("a conversation no asked task posts into had its items read %d times", reads)
	}
}

func TestQuietFollowupExplicitNotifyStillDelivers(t *testing.T) {
	ft := newFleetTestNoStore(t)
	ft.f.withMachine()
	setSettings(t, ft.s, func(v *Settings) { v.Main, v.MachineID = "main-1", "mac" })
	setTasks(ft.s, schedule.Task{ID: "fu_p", Title: "Patrol", Prompt: "Check", Repeat: schedule.RepeatInterval, EveryMinutes: 30,
		At: time.Now().Add(time.Hour), Enabled: true, MachineID: "mac", SessionID: "lead1", Push: schedule.PushAsked})
	sess := proto.Session{SessionID: "lead1", Cwd: "/home/u/.persona/assistant", Assistant: true, Status: proto.StatusDone, LastText: "Nothing new"}
	ft.sessions("mac", sess)
	ft.f.mu.Lock()
	ft.f.sessions["mac"] = []proto.Session{sess}
	ft.f.items = []proto.Item{
		{Role: "user", Kind: proto.KindText, Text: "Check", Source: schedule.TaskMessageSource(schedule.Task{SessionID: "lead1", Push: schedule.PushAsked})},
		{Role: "assistant", Kind: proto.KindText, Text: "Nothing new"},
	}
	ft.f.mu.Unlock()
	if !ft.s.quietTaskTurn(context.Background(), "mac", "lead1") {
		t.Fatal("fixture is not a quiet scheduled answer")
	}
	if _, err := ft.s.runTool(context.Background(), "mac", "lead1", "notify_user", json.RawMessage(`{"title":"Decision needed","body":"Please check the result"}`)); err != nil {
		t.Fatal(err)
	}
	got := ft.pushesOf(NotifyPush, 1, time.Second)
	if len(got) != 1 || !got[0].Asked || got[0].Title != "Decision needed" || got[0].Body != "Please check the result" {
		t.Fatal("explicit notify_user did not reach the fake hub intact")
	}
}

func TestQuietFollowupEscalatedAskStillDelivers(t *testing.T) {
	e := newRouteEnv(t, nil, true)
	e.f.mu.Lock()
	e.f.items = []proto.Item{
		{Role: "user", Kind: proto.KindText, Text: "Patrol", Source: schedule.TaskMessageSource(schedule.Task{SessionID: "lead1", Push: schedule.PushAsked})},
		{Role: "assistant", Kind: proto.KindText, Text: "Nothing new"},
	}
	e.f.mu.Unlock()
	got := e.raise(askPermission("ix-patrol", "worker-1"))
	e.noticeWith("lead1", "interaction_id=ix-patrol")
	if _, err := runJSON(t, e.s, "lead1", "ask_escalate", map[string]any{"prior_decision": "none in fixture", "new_context": "new fixture context", "todo_id": e.todo.ID, "reason": "User approval required", "recommend": "Approve"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the escalated push", func() bool { return e.pushesOf("ix-patrol") == 1 })
	shown := e.lastShown("ix-patrol")
	if shown.Delegating || shown.Delegate == nil || shown.Delegate.Reason != "User approval required" {
		t.Fatal("the escalation was not delivered to the user")
	}
	no := false
	if err := e.s.resolve("ix-patrol", proto.Resolution{Allow: &no}); err != nil {
		t.Fatal(err)
	}
	if r := answerOf(t, got); r.Allow == nil || *r.Allow {
		t.Fatal("the fake user's answer did not reach the agent")
	}
}
