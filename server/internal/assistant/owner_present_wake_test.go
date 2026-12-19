//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// When a supervisor's owner-only card expires while the user is away, the hub wakes that
// supervisor once as soon as the user's app comes online, and never repeats for the same matter
// across reconnects or subsequent chat messages.
func TestOwnerPresentWakesSupervisorOnAppOnlineAndDedupes(t *testing.T) {
	oldMax := ownerCardMaxWait
	ownerCardMaxWait = 80 * time.Millisecond
	t.Cleanup(func() { ownerCardMaxWait = oldMax })

	s, f := newQuietServiceOn(t, nil)
	presenceTimes(t, 0, 0)
	ownerTurnTimes(t, 0, 0)
	f.mu.Lock()
	f.known["sup1"] = true
	f.mu.Unlock()
	f.setSessions("server", proto.Session{MachineID: "server", SessionID: "conv1", Assistant: true, Status: proto.StatusIdle},
		proto.Session{MachineID: "server", SessionID: "sup1", Assistant: true, Status: proto.StatusIdle})

	// Simulate two expired secret_run cards in the same supervisor conversation (same matter).
	for _, id := range []string{"ix_exp_1", "ix_exp_2"} {
		ix := proto.Interaction{ID: id, MachineID: "server", SessionID: "sup1", Kind: proto.IxPermission, ToolName: proto.SecretRunTool,
			Summary: "Run sudo backup on box-a", Fields: []proto.Field{{Key: "password", Label: "Password", Secret: true}}}
		r, err := s.waitInteraction(context.Background(), ix)
		if err != nil || !r.Dismiss || r.Outcome() != proto.OutcomeExpired {
			t.Fatalf("card %s waitInteraction = %+v, %v; want expired", id, r, err)
		}
	}
	// User opens the app -> hub emits fleet.clients with AppOnline=true.
	onlineRaw, _ := json.Marshal(assistantwire.Clients{AppOnline: true})
	if !s.FleetEvent(context.Background(), assistantwire.EventClients, onlineRaw) {
		t.Fatal("FleetEvent(EventClients) not handled")
	}

	waitFor(t, "supervisor woken on app online", func() bool { return len(sentTextsTo(f, "sup1")) == 1 })
	first := sentTextsTo(f, "sup1")[0]
	if !strings.Contains(first, "<persona-supervision") || !strings.Contains(first, "重新发卡") {
		t.Fatalf("unexpected wake message: %q", first)
	}

	// App reconnects (offline -> online) and user speaks in another conversation: must NOT nudge twice.
	offlineRaw, _ := json.Marshal(assistantwire.Clients{AppOnline: false})
	s.FleetEvent(context.Background(), assistantwire.EventClients, offlineRaw)
	s.FleetEvent(context.Background(), assistantwire.EventClients, onlineRaw)
	s.ownerAppeared(context.Background(), "user_spoke", "other_chat")
	<-time.After(100 * time.Millisecond)
	if got := len(sentTextsTo(f, "sup1")); got != 1 {
		t.Fatalf("supervisor nudged %d times for the same matter, want 1", got)
	}
}

// When a supervised task is waiting on an owner-only action (only_owner_knows or judge Waits)
// and the user speaks in any conversation, the hub sends one supervision digest entry to the
// task's supervisor and does not duplicate it on repeated presence signals.
func TestOwnerPresentWakesSupervisedTaskOnUserSpokeAndDedupes(t *testing.T) {
	s, f, todo := newSupervisedService(t)
	presenceTimes(t, 0, 0)
	ownerTurnTimes(t, 0, 0)
	ctx := context.Background()
	now := time.Now().UTC()
	if _, _, err := s.updateSupervision(ctx, todo.ID, func(v *Supervision) bool {
		v.State = reviewNeedsUser
		v.Reviews = append(v.Reviews, TaskReview{At: now, Verdict: reviewNeedsUser, WhyOwner: whyOnlyOwnerKnow,
			Reason: "Need owner sudo password to finish install"})
		return true
	}); err != nil {
		t.Fatal(err)
	}

	before := len(sentTextsTo(f, "conv1"))
	// User speaks in an unrelated conversation.
	s.UserSpoke(ctx, SessionRef{MachineID: "server", SessionID: "other_chat"})

	waitFor(t, "supervisor receives owner_present supervision message", func() bool { return len(sentTextsTo(f, "conv1")) == before+1 })
	sent := sentTextsTo(f, "conv1")
	msg := sent[len(sent)-1]
	if !strings.Contains(msg, "signal=owner_present") || !strings.Contains(msg, todo.ID) {
		t.Fatalf("supervision message = %q, want owner_present for %s", msg, todo.ID)
	}

	// Speaking again or app coming online must not repeat the nudge for the same waiting round.
	s.UserSpoke(ctx, SessionRef{MachineID: "server", SessionID: "other_chat"})
	s.ownerAppeared(ctx, "app_online", "")
	<-time.After(150 * time.Millisecond)
	if got := len(sentTextsTo(f, "conv1")); got != before+1 {
		t.Fatalf("supervisor got %d messages for same task wait, want %d", got, before+1)
	}
}

// If a live owner-only card is already pending in "Needs you" for the task, user presence must not
// redundantly nudge the supervisor to issue another card.
func TestOwnerPresentSkipsWhenLiveOwnerCardAlreadyPending(t *testing.T) {
	s, f, todo := newSupervisedService(t)
	presenceTimes(t, 0, 0)
	ownerTurnTimes(t, 0, 0)
	ctx := context.Background()

	if _, _, err := s.updateSupervision(ctx, todo.ID, func(v *Supervision) bool {
		v.Waits = &OwnerWait{Work: time.Now().UTC(), At: time.Now().UTC(), Reason: "Waiting on password"}
		return true
	}); err != nil {
		t.Fatal(err)
	}

	before := len(sentTextsTo(f, "conv1"))
	// Put a live secret_run card on the supervisor conversation.
	cardCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		_, _ = s.waitInteraction(cardCtx, proto.Interaction{ID: "ix_live", MachineID: "server", SessionID: "conv1", Kind: proto.IxPermission,
			ToolName: proto.SecretRunTool, Fields: []proto.Field{{Key: "password", Label: "Password", Secret: true}}})
	}()
	waitFor(t, "live secret_run card pending", func() bool {
		_, ok := s.pendingIx("ix_live")
		return ok
	})

	s.ownerAppeared(ctx, "app_online", "")
	<-time.After(150 * time.Millisecond)
	if got := len(sentTextsTo(f, "conv1")); got != before {
		t.Fatalf("expected no extra nudges while live owner card is pending, got %d (before=%d)", got, before)
	}
}

func TestOwnerPresentAndIdleKeepTheCurrentDecisionCard(t *testing.T) {
	s, _, todo := newSupervisedService(t)
	holdDigest(s)
	args := rolloutDecision()
	args["why_owner"] = whyOnlyOwnerKnow
	reviewTask(t, s, todo.ID, args)
	waitFor(t, "the decision card", func() bool { return listedAsk(t, s, todo.ID) != nil })
	cur := todoNow(s, todo.ID)
	key, _, ok := ownerPresentTodoWait(cur)
	if !ok {
		t.Fatal("fixture must be eligible for a presence reminder")
	}
	s.ownerAppeared(t.Context(), "app_online", "")
	s.ownerAppeared(t.Context(), "app_online", "")
	s.ownerWaits.mu.Lock()
	_, notified := s.ownerWaits.notified[key]
	s.ownerWaits.mu.Unlock()
	if notified {
		t.Fatal("presence claimed another wake for the current decision")
	}
	for _, g := range []superviseSignal{
		{Todo: todo.ID, Kind: sigOwnerPresent, Key: key},
		{Todo: todo.ID, Kind: sigIdle, Key: "old-stop"},
	} {
		if _, ok, _ := s.digestEntryRecheck(t.Context(), g, "", true); ok {
			t.Fatalf("queued %s can still wake the supervisor", g.Kind)
		}
	}
}

// The triage's wake (ownerwords/triage/wake.go, #29394) goes to the task's supervisor as a supervision message with its
// text; each one is its own entry, so a second one waiting with the first does not replace it, and a later one is told
// although the task's Agent said nothing new meanwhile.
func TestOwnerWordsWakeTellsTheTasksSupervisor(t *testing.T) {
	s, f, todo := newSupervisedService(t)
	h, ctx, a := ownerWordsHost{s: s}, context.Background(), todo.Agents[0]
	if got := h.Supervisor(ctx, todo.ID); got != "conv1" || h.Supervisor(ctx, "todo_none") != "" {
		t.Fatalf("Supervisor = %q, want conv1, and none for a task it does not have", got)
	}
	f.setSessions(a.MachineID, proto.Session{SessionID: a.SessionID, MachineID: a.MachineID, Agent: "claude", Status: proto.StatusWorking,
		State: proto.StateWorking, LastText: "Still on the login page", UpdatedAt: time.Now()})
	told := func(words ...string) bool {
		all := strings.Join(sentTextsTo(f, "conv1"), "\n")
		return strings.Contains(all, "signal=owner_words") && !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(all, w) })
	}
	h.WakeSupervisor(todo.ID, "line:1", "the owner said: go ahead")
	h.WakeSupervisor(todo.ID, "line:2", "the owner said: not on Friday")
	waitFor(t, "the supervisor told both", func() bool { return told("go ahead", "not on Friday") })
	h.WakeSupervisor(todo.ID, "line:3", "the owner said: Monday then")
	waitFor(t, "the supervisor told the third", func() bool { return told("Monday then") })
}

// A standing instruction (#29466) goes to the direction's leader conversation as the same message with no task; a
// conversation that leads no direction (the main one) is not told.
func TestOwnerWordsTellsALeaderWithoutATask(t *testing.T) {
	s, f, _ := newLeaderService(t)
	h, ctx := ownerWordsHost{s: s}, context.Background()
	if h.TellLeader(ctx, "conv1", "line:1", "not a leader") || !h.TellLeader(ctx, "lead1", "line:2", "the owner said: MR review paused") {
		t.Fatal("TellLeader told the main conversation, or not the leader")
	}
	told := func() bool {
		all := strings.Join(sentTextsTo(f, "lead1"), "\n")
		return strings.Contains(all, "signal=owner_words") && strings.Contains(all, "MR review paused")
	}
	waitFor(t, "the leader told", told)
}
