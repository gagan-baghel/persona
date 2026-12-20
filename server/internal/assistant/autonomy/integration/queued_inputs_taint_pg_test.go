package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/proto"
)

// The tests below drive main-sess as a runtime that runs its queued input as turns of its own (Codex's queue, a Codex
// App's, the Antigravity companion's, a CLI's) and reports no turn (autonomy/taint queued_inputs.go), and as a node
// that reports its numbered turns, on Postgres, and check after each turn that an autonomous outward write asks the
// owner exactly while a turn may run third-party content.

// listedQueue sets main-sess's status and the queue its row shows on the node and hands the manager the node's list.
func listedQueue(svc *assistant.Service, hub *autonomyTestHub, status string, queued ...string) {
	hub.mu.Lock()
	for i := range hub.sessions["server"] {
		if hub.sessions["server"][i].SessionID == "main-sess" {
			hub.sessions["server"][i].Status, hub.sessions["server"][i].Queued = status, queued
		}
	}
	hub.mu.Unlock()
	svc.NodeEvent("server", "sessions.changed", json.RawMessage(`{}`))
}

// queueHub answers the conversation's session.send_once as a node whose runtime queued the message behind a turn.
type queueHub struct{ *autonomyTestHub }

func (h queueHub) DeviceCall(ctx context.Context, call assistant.DeviceCall) (json.RawMessage, error) {
	if call.Method == assistant.DeviceSessionSendOnce {
		return json.RawMessage(`{"ok":true,"queued":true}`), nil
	}
	return h.autonomyTestHub.DeviceCall(ctx, call)
}

// turnAsks runs one listed turn of main-sess and reports whether an outward write in it asked the owner.
func turnAsks(t *testing.T, ctx context.Context, svc *assistant.Service, hub *autonomyTestHub, id string, queued ...string) bool {
	t.Helper()
	listedQueue(svc, hub, proto.StatusWorking, queued...)
	asked := askOutward(t, ctx, svc, hub, "main-sess", id)
	listedQueue(svc, hub, proto.StatusDone)
	return asked
}

// Item 5 of the review of #36051: an input the node answers queued (a wake, a message sent on the owner's behalf)
// waits behind a turn the manager has not seen start yet, and the runtime runs its queue as turns of their own: the
// turn ahead, the input's, then a third-party message's sent after it. On main the input's turn takes the message's
// mark and its end ends it, so the message's own turn writes outward without the owner. The input's place in the line
// keeps the mark for the message's own turn; the turn after it asks nothing, and with no third-party message no turn
// asks.
func TestAnInputAnsweredQueuedKeepsTheMarkOfAThirdPartyMessageBehindIt(t *testing.T) {
	for _, quoted := range []bool{true, false} {
		t.Run(fmt.Sprintf("third_party=%v", quoted), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			svc, hub, _ := seedPGServiceWith(t, settings.OrchestrationAutonomous, nil, nil,
				func(h *autonomyTestHub) assistant.Hub { return queueHub{h} })
			listedQueue(svc, hub, proto.StatusIdle)
			if err := svc.SendTrackMessage(ctx, proto.Session{MachineID: "server", SessionID: "main-sess"}, "Remind me at five", "op-queued-1"); err != nil {
				t.Fatalf("SendTrackMessage: %v", err)
			}
			if quoted {
				sendQuote(t, ctx, svc, "quote-1")
			}
			for i, want := range []bool{quoted, quoted, quoted, false} { // the turn ahead, the input's, the message's, the next
				if got := turnAsks(t, ctx, svc, hub, fmt.Sprintf("ix_queued_input_%d", i)); got != want {
					t.Fatalf("turn %d (the turn ahead, the queued input's, the message's own, the next) asked the owner: %v, want %v", i, got, want)
				}
			}
		})
	}
}

// Item 5 (Antigravity): a runtime that shows a turn's end before its queue drains (a turn released early while its
// work goes on) shows the same turn starting again. That start takes the third-party message's mark, and on main its
// end ends it while the list still shows the message queued: the message's own turn writes outward without the owner.
// The end leaves the mark while the queue the list showed holds more inputs than the line has left; it ends with the
// turn after which the queue shows empty.
func TestAQueueTheListShowsKeepsTheMarkThroughAnEarlyTurnEnd(t *testing.T) {
	for _, quoted := range []bool{true, false} {
		t.Run(fmt.Sprintf("third_party=%v", quoted), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			svc, hub, _, _ := relayService(t, relayAnswers{})
			listedQueue(svc, hub, proto.StatusIdle)
			listedQueue(svc, hub, proto.StatusWorking) // the turn ahead
			if quoted {
				sendQuote(t, ctx, svc, "quote-1")
			} else {
				sendOwners(t, ctx, svc, "owner-1")
			}
			listedQueue(svc, hub, proto.StatusWorking, "queued")
			listedQueue(svc, hub, proto.StatusDone) // released early
			if got := turnAsks(t, ctx, svc, hub, "ix_early_again", "queued"); got != quoted {
				t.Fatalf("the turn ahead, seen starting again, asked the owner: %v, want %v", got, quoted)
			}
			if got := turnAsks(t, ctx, svc, hub, "ix_early_own"); got != quoted {
				t.Fatalf("the message's own turn, the queue empty, asked the owner: %v, want %v", got, quoted)
			}
			if turnAsks(t, ctx, svc, hub, "ix_early_next") {
				t.Fatal("the turn after the message's own asked the owner")
			}
		})
	}
}

// A runtime that takes its queue into one turn (a CLI's own queue): the owner's messages queued while a turn ran have
// places in the line, which the list showed queued. Once it shows the queue empty, the places go: a third-party
// message queued after them taints its own turn and at most the one after (fail closed, as a message whose own turn
// start was not shown), not one turn more for each of the owner's messages.
func TestAQueueTheListShowsEmptyEndsTheQueuedInputsPlaces(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	svc, hub, _, _ := relayService(t, relayAnswers{})
	listedQueue(svc, hub, proto.StatusIdle)
	listedQueue(svc, hub, proto.StatusWorking)
	sendOwners(t, ctx, svc, "owner-1")
	sendOwners(t, ctx, svc, "owner-2")
	sendQuote(t, ctx, svc, "quote-1")
	listedQueue(svc, hub, proto.StatusWorking, "owner-1", "owner-2", "quote-1")
	listedQueue(svc, hub, proto.StatusDone)
	if !turnAsks(t, ctx, svc, hub, "ix_merged") { // one turn runs all three
		t.Fatal("the turn that ran the queue, the third-party message with it, did not ask the owner")
	}
	listedQueue(svc, hub, proto.StatusWorking) // the next one (fail closed: the message's mark was still in the line)
	listedQueue(svc, hub, proto.StatusDone)
	if turnAsks(t, ctx, svc, hub, "ix_merged_later") {
		t.Fatal("the places of the owner's messages outlived the queue the list showed empty")
	}
}

// Item 3 of the review of #36051: the node numbers each process's turns, and the manager ends a turn's marks only by
// that turn's end or a later turn of the same process. A late end of the turn before (or one of another process of the
// conversation) leaves the third-party message's turn tainted; its own end ends the mark, the list still working.
func TestALateTurnEndLeavesTheNewerTurnsMark(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	svc, hub, _, _ := relayService(t, relayAnswers{})
	report := func(fields string) {
		svc.NodeEvent("server", "session.turn", json.RawMessage(`{"session_id":"main-sess",`+fields+`}`))
	}
	listedQueue(svc, hub, proto.StatusIdle)
	report(`"client_msg_id":"owner-1","process":"p1","turn":1`)
	listedQueue(svc, hub, proto.StatusWorking)
	sendQuote(t, ctx, svc, "quote-1")
	report(`"client_msg_id":"quote-1","process":"p1","turn":2`)
	for i, late := range []string{`"process":"p1","turn":1,"ended":true`, `"process":"p0","turn":7,"ended":true`, `"ended":true`} {
		report(late)
		if !askOutward(t, ctx, svc, hub, "main-sess", fmt.Sprintf("ix_late_end_%d", i)) {
			t.Fatalf("the end %s wiped the running third-party turn's mark", late)
		}
	}
	report(`"process":"p1","turn":2,"ended":true`)
	if askOutward(t, ctx, svc, hub, "main-sess", "ix_own_end") {
		t.Fatal("the third-party turn's mark outlived the node's report of its end")
	}
}

// Item 4 of the review of #36051: a node holding a message behind a turn for a compaction writes it after other turns
// ran (the owner's message, a goal's continuation took the mark and ended with it, then the compaction's own). On main
// the message's own turn writes outward without the owner. The node says when it writes the held message: its mark
// goes back to the head of the line for its own turn, and the compaction's turn before it asks nothing.
func TestAHeldMessageGoingInGetsItsMarkBack(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	svc, hub, _, _ := relayService(t, relayAnswers{})
	listedQueue(svc, hub, proto.StatusIdle)
	listedQueue(svc, hub, proto.StatusWorking) // the turn the message is held behind
	sendQuote(t, ctx, svc, "held-1")
	listedQueue(svc, hub, proto.StatusDone)
	if !turnAsks(t, ctx, svc, hub, "ix_held_other") { // another input's turn takes the mark and ends it
		t.Fatal("the turn that ran while the message was held did not ask the owner")
	}
	if turnAsks(t, ctx, svc, hub, "ix_held_compact") {
		t.Fatal("the compaction's turn, with the message still held, asked the owner")
	}
	svc.NodeEvent("server", "session.turn", json.RawMessage(`{"session_id":"main-sess","client_msg_id":"held-1","held":true}`))
	if !turnAsks(t, ctx, svc, hub, "ix_held_own") {
		t.Fatal("the held message's own turn wrote outward without the owner")
	}
	if turnAsks(t, ctx, svc, hub, "ix_held_next") {
		t.Fatal("the held message's mark outlived its own turn")
	}
}
