//go:build !assistant_shard || assistant_cards_views

package assistant

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/screen"
)

// selfSupervisionEnv is a hub whose main conversation (conv1) has a live background reviewer (bg1) and a leader (lead1),
// and whose conversations' latest turn is input.
func selfSupervisionEnv(t *testing.T, input proto.Item) *routeEnv {
	t.Helper()
	e := newRouteEnv(t, nil, true)
	setSettings(t, e.s, func(v *Settings) { v.BackgroundSupervisor, v.BackgroundSupervisorMachineID = "bg1", "server" })
	e.f.mu.Lock()
	e.f.known["bg1"] = true
	e.f.items = []proto.Item{input}
	e.f.mu.Unlock()
	convs := []proto.Session{
		{SessionID: "conv1", MachineID: "server", Cwd: assistantHome, Assistant: true, Status: proto.StatusIdle},
		{SessionID: "lead1", MachineID: "server", Cwd: assistantHome, Assistant: true, Status: proto.StatusIdle},
		{SessionID: "bg1", MachineID: "server", Cwd: assistantHome, Assistant: true, Status: proto.StatusIdle},
	}
	e.sessions("server", convs...)
	e.f.setSessions("server", convs...)
	return e
}

// #18719, #20947: a supervising conversation's own ordinary approval, raised in a turn the owner started,
// is the owner's at once in the app (Allow/Deny, not delegating, never held by a reviewer) with no phone
// push (the owner is actively in the conversation; pushing ordinary permissions is outside the six classes).
func TestOwnerStartedSupervisorPermissionGoesToOwner(t *testing.T) {
	for _, source := range []string{"conv1", "lead1", "bg1"} {
		t.Run(source, func(t *testing.T) {
			e := selfSupervisionEnv(t, ownerInput())
			ix := selfPermission("ix_self_"+source, source)
			done := e.raise(ix)
			waitFor(t, "card shown on apps", func() bool { _, ok := e.shown(ix.ID); return ok })
			e.settle()
			if e.lastShown(ix.ID).Delegating {
				t.Fatal("the owner's own approval is held by a reviewer: the apps show no buttons")
			}
			if n := e.pushesOf(ix.ID); n != 0 {
				t.Fatalf("owner-started ordinary supervisor permission pushed %d times, want 0", n)
			}
			for _, reviewer := range []string{"conv1", "bg1"} {
				if hasRelayFrom(e.s, reviewer, cardAgentPermission, "interaction_id="+ix.ID) {
					t.Fatalf("the owner's own approval was relayed to %s", reviewer)
				}
			}
			args := map[string]any{"machine": "server", "session_id": source, "interaction_id": ix.ID, "allow": true, "reason": "read-only"}
			for _, conv := range []string{"conv1", "bg1", "lead1"} {
				if _, err := runJSON(t, e.s, conv, "interaction_answer", args); err == nil {
					t.Fatalf("%s answered an approval that is the owner's", conv)
				}
			}
			allow := true
			if err := e.s.resolve(ix.ID, proto.Resolution{Allow: &allow}); err != nil {
				t.Fatal(err)
			}
			if got := answerOf(t, done); got.Allow == nil || !*got.Allow || !got.UserAllowed() {
				t.Fatalf("owner's answer = %+v", got)
			}
		})
	}
}

// #18719: in a background round the main conversation's own approval still goes to its reviewer first, but it has no
// to-do the reviewer could escalate it to. Once the reviewer lets the hold pass it is answerable in the app instead of
// parked with the reviewer until it expires.
func TestSupervisorOwnPermissionReturnsToAppAfterHold(t *testing.T) {
	e := selfSupervisionEnv(t, supervisionInput())
	ix := selfPermission("ix_self_background", "conv1")
	done := e.raise(ix)
	waitFor(t, "reviewer relay", func() bool { return hasRelayFrom(e.s, "bg1", cardAgentPermission, "interaction_id="+ix.ID) })
	waitFor(t, "a background round's approval shown as delegating", func() bool {
		shown, ok := e.shown(ix.ID)
		return ok && shown.Delegating
	})
	// Well before it expires, past the hold (half of the card's time at most, askHoldFor at most).
	e.s.askTick(ix.ExpiresAt.Add(-time.Minute))
	shown := e.lastShown(ix.ID)
	if shown.Delegating {
		t.Fatal("the main conversation's own approval stays parked with its reviewer: no buttons until it expires")
	}
	if e.pushesOf(ix.ID) != 0 {
		t.Fatal("a background round's approval rang the owner")
	}
	allow := false
	if err := e.s.resolve(ix.ID, proto.Resolution{Allow: &allow}); err != nil {
		t.Fatal(err)
	}
	if got := answerOf(t, done); got.Allow == nil || *got.Allow {
		t.Fatalf("owner's denial = %+v", got)
	}
}

// #18719: no route lists the asker as a rung of its own card. A side conversation that supervises its own to-do and
// shows a terminal dialog keeps it with the owner rather than waiting on itself.
func TestAskLadderNeverWaitsOnTheAsker(t *testing.T) {
	e := newRouteEnv(t, nil, true)
	ctx := context.Background()
	side := proto.Session{SessionID: "side-conv-1", MachineID: "server", Cwd: assistantHome, Assistant: true, Status: proto.StatusIdle}
	convs := []proto.Session{
		{SessionID: "conv1", MachineID: "server", Cwd: assistantHome, Assistant: true, Status: proto.StatusIdle},
		{SessionID: "lead1", MachineID: "server", Cwd: assistantHome, Assistant: true, Status: proto.StatusIdle},
		side,
	}
	e.f.known["side-conv-1"] = true
	e.sessions("server", convs...)
	e.f.setSessions("server", convs...)
	todo, err := e.s.createTodo(ctx, "Own work", "A side conversation's own work", "side-conv-1", "")
	if err != nil {
		t.Fatal(err)
	}
	e.s.superviseTodo(ctx, todo.ID, "side-conv-1", []string{"done"}, 30)
	if err := e.s.linkTodoAgent(ctx, todo.ID, "server", "side-conv-1", "Own work", assistantHome, "claude"); err != nil {
		t.Fatal(err)
	}
	ix := proto.Interaction{ID: "ix_self_screen", MachineID: "server", SessionID: "side-conv-1", Kind: proto.IxScreen,
		Dialog:    &screen.Dialog{Question: "Which branch?", Rev: "r1", Options: []screen.Option{{Key: "1", Label: "main", Keys: []string{"1"}}, {Key: "2", Label: "feat/x", Keys: []string{"2"}}}},
		CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().Add(time.Hour).UTC()}
	if ladder, _, _, ok := e.s.askLadder(ctx, ix); ok {
		for _, rung := range ladder {
			if rung == ix.SessionID {
				t.Fatalf("ladder %v waits on the asker", ladder)
			}
		}
	}
	for _, source := range []string{"conv1", "lead1", "bg1"} {
		if ladder, _, _, ok := e.s.askLadder(ctx, selfPermission("ix_ladder_"+source, source)); ok {
			for _, rung := range ladder {
				if rung == source {
					t.Fatalf("%s's ladder %v waits on itself", source, ladder)
				}
			}
		}
	}
}
