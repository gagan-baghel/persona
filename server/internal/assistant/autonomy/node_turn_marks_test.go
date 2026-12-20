package autonomy

import (
	"encoding/json"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/prompts"
)

// The tests below walk a third-party message's mark through the node's reports of its turns (the session.turn event,
// package taint's node_turns.go), beside the session list's edges, in the orders they can reach the manager.

// nodeTurnSeq is the number of the turn each engine's node last opened (a *int), as one process numbers its turns.
var nodeTurnSeq sync.Map

// reportNode hands e the node's report of c-main's turn on srv with fields, numbered as process p1 numbers them:
// opens starts the next turn; otherwise it names the turn open.
func reportNode(e *Engine, fields map[string]any, opens bool) {
	n, _ := nodeTurnSeq.LoadOrStore(e, new(int))
	if opens {
		*n.(*int)++
	}
	fields["session_id"], fields["process"], fields["turn"] = "c-main", "p1", *n.(*int)
	b, _ := json.Marshal(fields)
	e.NoteNodeTurnJSON("srv", b)
}

// reportTurn is the node's report that c-main's turn runs input id (a relay's once_id): opening it, or taken into the
// running turn (joined).
func reportTurn(e *Engine, id string, joined bool) {
	reportNode(e, map[string]any{"once_id": id, "joined": joined}, !joined)
}

// reportOwnTurn is the node's report that c-main's turn opens with the owner's message id (a client_msg_id, no mark).
func reportOwnTurn(e *Engine, id string) { reportNode(e, map[string]any{"client_msg_id": id}, true) }

// reportTurnEnded is the node's report that c-main's turn ended.
func reportTurnEnded(e *Engine) { reportNode(e, map[string]any{"ended": true}, false) }

// Open question 12: the owner's message (or a scheduled wake) waits on the node ahead of a relay, and the runtime runs
// them as turns of their own, one after the other. The owner's turn starts first and takes the head of the line, the
// relay's mark; without the node's report its end would end that mark, and the relay's own turn would run clean. The
// node says which message each turn opens with, so the relay's own turn is tainted, and the turn after it is not,
// whichever of the report and the list's edge comes first.
func TestQueuedInputAheadOfARelayRunsItsOwnTurnFirst(t *testing.T) {
	for _, reportFirst := range []bool{true, false} {
		e := relayMarkEngine()
		start := func(report func()) {
			if reportFirst {
				report()
				turnStarts(e)
			} else {
				turnStarts(e)
				report()
			}
		}
		end := func() {
			reportTurnEnded(e)
			turnEnds(e)
		}
		start(func() { reportOwnTurn(e, "owner-earlier") }) // the turn running when both are written
		send(e, "r1", answeredQueued)                       // queued behind the owner's next message
		end()
		start(func() { reportOwnTurn(e, "owner-queued") })
		if !relayTainted(e) {
			t.Fatalf("reportFirst=%v: the turn the relay waits behind is not tainted", reportFirst)
		}
		end()
		if !relayTainted(e) {
			t.Fatalf("reportFirst=%v: the owner's turn ended the relay's mark before the relay ran", reportFirst)
		}
		start(func() { reportTurn(e, "r1", false) })
		if !relayTainted(e) {
			t.Fatalf("reportFirst=%v: the relay's own turn is not tainted", reportFirst)
		}
		end()
		start(func() { reportOwnTurn(e, "owner-later") })
		if relayTainted(e) {
			t.Fatalf("reportFirst=%v: the relay's mark outlived its own turn", reportFirst)
		}
	}
}

// A list built before the relay's turn opened can reach the manager after the node's report of that turn (the list
// is built apart from the stream the report comes on). Its edge, the end of the turn before, does not end the mark
// the report gave the relay's own turn.
func TestAListOlderThanTheReportLeavesTheRelaysMark(t *testing.T) {
	e := relayMarkEngine()
	turnStarts(e) // the owner's turn
	send(e, "r1", answeredQueued)
	reportTurnEnded(e)
	reportTurn(e, "r1", false)
	turnEnds(e) // the owner's turn's end, listed late
	if !relayTainted(e) {
		t.Fatal("the owner's turn's late end ended the mark of the relay's turn, which runs")
	}
	turnStarts(e) // the relay's own turn, listed
	if !relayTainted(e) {
		t.Fatal("the relay's own turn is not tainted")
	}
	reportTurnEnded(e)
	turnEnds(e)
	if relayTainted(e) {
		t.Fatal("the relay's mark outlived its own turn")
	}
}

// Queued turns that run back to back while the list stays working show no edge between them. The node's reports
// still name each turn: the relay's own is tainted, and the turn the node opens after it is not (without the
// reports, failing closed, it would be).
func TestReportsSplitTurnsTheListRunsTogether(t *testing.T) {
	e := relayMarkEngine()
	turnStarts(e)
	reportOwnTurn(e, "owner-earlier")
	send(e, "r1", answeredQueued)
	reportTurnEnded(e)
	reportOwnTurn(e, "owner-queued")
	reportTurnEnded(e)
	reportTurn(e, "r1", false)
	if !relayTainted(e) {
		t.Fatal("the relay's own turn is not tainted")
	}
	reportTurnEnded(e)
	reportOwnTurn(e, "owner-later")
	if relayTainted(e) {
		t.Fatal("the turn after the relay's own is tainted though the node said which turn ran the relay")
	}
}

// A relay written into a running turn that takes it in at its next step runs in that turn: the node's report gives
// the mark to it, and the turn's end ends the mark, so the next turn is clean.
func TestARelayTakenIntoTheRunningTurnEndsWithIt(t *testing.T) {
	e := relayMarkEngine()
	turnStarts(e)
	reportOwnTurn(e, "owner-earlier")
	send(e, "r1", answeredQueued)
	reportTurn(e, "r1", true)
	if !relayTainted(e) {
		t.Fatal("the turn that took the relay in is not tainted")
	}
	reportTurnEnded(e)
	turnEnds(e)
	turnStarts(e)
	reportOwnTurn(e, "owner-later")
	if relayTainted(e) {
		t.Fatal("the relay's mark outlived the turn that ran it")
	}
}

// What the node says of a message's sends after it reported the turn that runs it moves nothing: a late queued answer
// does not make the mark again, and a later try sent while it runs keeps the one mark.
func TestAnswersAfterTheReportMoveNothing(t *testing.T) {
	e := relayMarkEngine()
	e.TrackTurnSource("srv", quotedRelay("r1"), nil, false, relayMarkT0)
	reportTurn(e, "r1", false)
	turnStarts(e)
	e.TrackSendAnswer("srv", quotedRelay("r1"), answeredQueued, true, false, relayMarkT0)
	send(e, "r1", answeredUnsaid)
	reportTurnEnded(e)
	turnEnds(e)
	turnStarts(e)
	if relayTainted(e) {
		t.Fatal("an answer that came after the node's report made the relay's mark again")
	}
}

// A report from another machine, or one that cannot be read or names no conversation, moves no mark, and the marks
// of a conversation no report came from move as before.
func TestReportsThatNameNoMessageMoveNothing(t *testing.T) {
	e := relayMarkEngine()
	turnStarts(e)
	send(e, "r1", answeredQueued)
	e.NoteNodeTurnJSON("pc", json.RawMessage(`{"session_id":"c-main","once_id":"r1","process":"p9","turn":1}`))
	e.NoteNodeTurnJSON("pc", json.RawMessage(`{"session_id":"c-main","process":"p9","turn":1,"ended":true}`))
	e.NoteNodeTurnJSON("srv", json.RawMessage(`{"session_id":`))
	e.NoteNodeTurnJSON("srv", json.RawMessage(`{"once_id":"r1"}`))
	turnEnds(e)
	if !relayTainted(e) {
		t.Fatal("a report that names no turn of the relay's ended its mark")
	}
	turnStarts(e) // its own, unreported: the head of the line, as before
	if !relayTainted(e) {
		t.Fatal("the relay's own turn is not tainted")
	}
	turnEnds(e)
	if relayTainted(e) {
		t.Fatal("the relay's mark outlived its own turn")
	}
}

// Open question 15: a relay tried again under its once_id after its own turn ended is answered with its first send's
// receipt. When that one waited behind a turn (queued: true), the hub cannot tell the repeat from a new delivery
// behind a turn it has not seen, and the mark waits out a start: two turns after the relay's own ask the owner. The
// node marks the replayed receipt as a duplicate: nothing new reached the conversation, so one turn at most, as for a
// repeat that does not say. A duplicate of a message whose turn has not ended yet moves as its answer says.
func TestADuplicateAnswerTaintsOneTurnAtMost(t *testing.T) {
	duplicate := json.RawMessage(`{"session_id":"c-main","queued":true,"duplicate":true}`)
	for name, c := range map[string]struct {
		answer json.RawMessage
		turns  int
	}{"duplicate": {duplicate, 1}, "older node replaying queued": {answeredQueued, 2}} {
		t.Run(name, func(t *testing.T) {
			e := relayMarkEngine()
			turnStarts(e)
			send(e, "r1", answeredQueued)
			turnEnds(e)
			turnRuns(e) // its own
			send(e, "r1", c.answer)
			for i := range c.turns {
				turnStarts(e)
				if !relayTainted(e) {
					t.Fatalf("turn %d after the repeat is not tainted", i+1)
				}
				turnEnds(e)
			}
			turnStarts(e)
			if relayTainted(e) {
				t.Fatalf("the repeat's mark tainted more than %d turns", c.turns)
			}
		})
	}
	t.Run("before its turn ended", func(t *testing.T) {
		e := relayMarkEngine()
		turnStarts(e)
		send(e, "r1", answeredQueued)
		send(e, "r1", duplicate) // tried again while it waits
		turnEnds(e)
		turnStarts(e)
		if !relayTainted(e) {
			t.Fatal("the relay's own turn is not tainted")
		}
		turnEnds(e)
		if relayTainted(e) {
			t.Fatal("the relay's mark outlived its own turn")
		}
	})
}

// L9-1 (#33486): a shared message's own turn starts and ends on the list, and nothing says the turn was the message's
// (the node's line for it never comes). Sent while no turn was seen running, its mark lets that start pass and taints
// the next turn too (fail closed). The node's report of the turn that runs it ends the mark with that turn.
func TestASharesMarkEndsWithItsOwnReportedTurn(t *testing.T) {
	for _, reported := range []bool{false, true} {
		e := relayMarkEngine()
		e.NoteSendTurn("srv", "c-main", "share-1", prompts.RenderUntrustedQuotedContent("a stranger's post"), true, relayMarkT0)
		if reported {
			reportOwnTurn(e, "share-1")
		}
		turnStarts(e)
		if !relayTainted(e) {
			t.Fatalf("reported=%v: the shared message's own turn is not tainted", reported)
		}
		if reported {
			reportTurnEnded(e)
		}
		turnEnds(e)
		if relayTainted(e) == reported {
			t.Fatalf("reported=%v: after the shared message's own turn tainted=%v", reported, !reported)
		}
	}
}

// Two of the owner's messages wait ahead of the relay. The first one's turn takes the relay's mark and, as no report
// said it ran the relay, hands it back at its end; the second one's turn takes it and ends it. The node's report of
// the relay's own turn gives the mark back to that turn.
func TestTwoInputsAheadOfARelay(t *testing.T) {
	e := relayMarkEngine()
	turnStarts(e)
	reportOwnTurn(e, "owner-earlier")
	send(e, "r1", answeredQueued)
	for _, owner := range []string{"owner-1", "owner-2"} {
		reportTurnEnded(e)
		turnEnds(e)
		reportOwnTurn(e, owner)
		turnStarts(e)
		if !relayTainted(e) {
			t.Fatalf("%s's turn, which the relay waits behind, is not tainted", owner)
		}
	}
	reportTurnEnded(e)
	turnEnds(e)
	reportTurn(e, "r1", false)
	turnStarts(e)
	if !relayTainted(e) {
		t.Fatal("the relay's own turn is not tainted")
	}
	reportTurnEnded(e)
	turnEnds(e)
	reportOwnTurn(e, "owner-later")
	turnStarts(e)
	if relayTainted(e) {
		t.Fatal("the relay's mark outlived its own turn")
	}
}

// A message the node never runs (taken out of its queue) has no turn the node reports for it. Where the node reports
// its turns, a turn that took its mark hands it back once at its end, so it taints two turns at most.
func TestAMessageTheNodeNeverRunsTaintsTwoTurnsAtMost(t *testing.T) {
	e := relayMarkEngine()
	turnStarts(e)
	reportOwnTurn(e, "owner-earlier")
	send(e, "r1", answeredQueued)
	reportTurnEnded(e)
	turnEnds(e)
	for i, owner := range []string{"owner-1", "owner-2"} {
		reportOwnTurn(e, owner)
		turnStarts(e)
		if !relayTainted(e) {
			t.Fatalf("turn %d after the relay was sent is not tainted", i+1)
		}
		reportTurnEnded(e)
		turnEnds(e)
	}
	reportOwnTurn(e, "owner-3")
	turnStarts(e)
	if relayTainted(e) {
		t.Fatal("a message the node never ran tainted more than two turns")
	}
}

// A report of a turn opening with an input that carries no id still ends the turn the node ran before.
func TestAnIdlessOpeningEndsTheTurnBefore(t *testing.T) {
	e := relayMarkEngine()
	send(e, "r1", answeredNow)
	reportTurn(e, "r1", false)
	turnStarts(e)
	reportNode(e, map[string]any{}, true) // the next turn, back to back
	if relayTainted(e) {
		t.Fatal("the relay's mark outlived the turn that ran it")
	}
}

// A runtime that reports only its turns' ends (it names no turn's start) says nothing of which turn ran a message:
// the marks move by the list as without reports, and the end of the turn that took a mark ends it.
func TestReportsOfEndsAloneMoveMarksAsBefore(t *testing.T) {
	e := relayMarkEngine()
	turnStarts(e)
	send(e, "r1", answeredQueued)
	reportTurnEnded(e)
	turnEnds(e)
	turnStarts(e) // its own, unreported
	reportTurnEnded(e)
	turnEnds(e)
	turnStarts(e)
	if relayTainted(e) {
		t.Fatal("a conversation whose node reports only turn ends handed the mark back")
	}
}

// Item 8 of the review of #36051: a new conversation's first message runs with its start, and the node's report of
// the turn running it reaches the manager before the start returns and the manager marks the message (NoteFirstTurn),
// the list showing the turn running by then. The mark goes to that turn: its end ends it, so the turn after asks
// nothing (one more on main, two on the head before). Reported over before the mark, the message's mark waits for the
// next turn, as on main.
func TestAFirstMessageReportedBeforeItsMarkTaintsItsOwnTurn(t *testing.T) {
	for _, endedFirst := range []bool{false, true} {
		e := relayMarkEngine()
		reportOwnTurn(e, "first-1")
		turnStarts(e)
		if endedFirst {
			reportTurnEnded(e)
		}
		e.NoteFirstTurn("srv", "c-main", "first-1", prompts.RenderUntrustedQuotedContent("a forwarded mail"), false, relayMarkT0)
		if !relayTainted(e) {
			t.Fatalf("ended first=%v: the first message's turn is not tainted", endedFirst)
		}
		if !endedFirst {
			reportTurnEnded(e)
		}
		turnEnds(e)
		for i := range 2 {
			turnStarts(e)
			if tainted := relayTainted(e); tainted != (endedFirst && i == 0) {
				t.Fatalf("ended first=%v: turn %d after the first message's tainted=%v", endedFirst, i+1, tainted)
			}
			turnEnds(e)
		}
	}
}
