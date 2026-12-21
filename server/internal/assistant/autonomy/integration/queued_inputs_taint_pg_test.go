package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/testkit"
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

// An input the node answers queued (a wake, a message sent on the owner's behalf)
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

// A runtime that shows a turn's end before its queue drains (a turn released early while its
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

// A runtime that takes its queue into one turn (a CLI's own queue): the owner's messages queued while a turn ran,
// ahead of a third-party message, keep their places whatever the list shows, since what a list shows only keeps a
// mark: the message's mark lasts one turn longer for each place a turn start did not take (fail closed). The places
// of the owner's messages behind the line's last mark go once the list shows the queue empty: a third-party message
// sent after that is not kept behind them.
func TestPlacesAheadOfAMarkStayWhateverTheListShows(t *testing.T) {
	t.Run("ahead_of_the_mark", func(t *testing.T) {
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
		for i, want := range []bool{true, true, true, false} { // the merged turn, owner-2's place, the mark's, the next
			if got := turnAsks(t, ctx, svc, hub, fmt.Sprintf("ix_merged_%d", i)); got != want {
				t.Fatalf("turn %d after the merged queue asked the owner: %v, want %v", i, got, want)
			}
		}
	})
	t.Run("behind_the_last_mark", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		svc, hub, _, _ := relayService(t, relayAnswers{})
		listedQueue(svc, hub, proto.StatusIdle)
		listedQueue(svc, hub, proto.StatusWorking)
		sendOwners(t, ctx, svc, "owner-3")
		sendOwners(t, ctx, svc, "owner-4")
		listedQueue(svc, hub, proto.StatusWorking, "owner-3", "owner-4")
		listedQueue(svc, hub, proto.StatusDone)
		listedQueue(svc, hub, proto.StatusWorking) // one turn takes both, the queue shown empty
		sendQuote(t, ctx, svc, "quote-2")
		listedQueue(svc, hub, proto.StatusDone)
		if !turnAsks(t, ctx, svc, hub, "ix_trimmed_own") {
			t.Fatal("the third-party message's own turn did not ask the owner")
		}
		if turnAsks(t, ctx, svc, hub, "ix_trimmed_next") {
			t.Fatal("a place the list showed leaving the queue kept the mark of a message sent after it")
		}
	})
}

// sendOwnerText sends main-sess the owner's message text from the app, under client_msg_id id ("": none).
func sendOwnerText(t *testing.T, ctx context.Context, svc *assistant.Service, id, text string) {
	t.Helper()
	params := map[string]any{"text": text}
	if id != "" {
		params["client_msg_id"] = id
	}
	if _, err := svc.SendParams(ctx, assistant.SendParams{MachineID: "server", SessionID: "main-sess", Human: true, Params: params}); err != nil {
		t.Fatalf("SendParams(%q): %v", id, err)
	}
}

// What a list shows of a runtime's queue is a count, not which inputs wait, and only keeps a mark. A third-party
// message still queued keeps its mark through a turn end while the list shows an input queued, though the line also
// holds the owner's input sent after it (taken into the running turn, not queued); and a list showing fewer inputs
// queued than the line holds ends no place of the owner's input queued ahead of the message.
func TestAQueueTheListShowsOnlyKeepsAMark(t *testing.T) {
	t.Run("an_owner_input_the_queue_does_not_show", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		svc, hub, _, _ := relayService(t, relayAnswers{})
		listedQueue(svc, hub, proto.StatusIdle)
		listedQueue(svc, hub, proto.StatusWorking)
		sendQuote(t, ctx, svc, "quote-1")
		sendOwnerText(t, ctx, svc, "owner-after", "owner follow-up")
		listedQueue(svc, hub, proto.StatusWorking, "quote-1")
		listedQueue(svc, hub, proto.StatusDone) // released early
		if !turnAsks(t, ctx, svc, hub, "ix_resumed", "quote-1") {
			t.Fatal("the turn seen starting again, the message still queued, did not ask the owner")
		}
		if !turnAsks(t, ctx, svc, hub, "ix_quote_own") {
			t.Fatal("the message's own turn wrote outward without the owner")
		}
	})
	t.Run("an_owner_input_queued_ahead_of_the_message", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		svc, hub, _, _ := relayService(t, relayAnswers{})
		listedQueue(svc, hub, proto.StatusIdle)
		listedQueue(svc, hub, proto.StatusWorking)
		sendOwnerText(t, ctx, svc, "owner-ahead", "owner message ahead")
		listedQueue(svc, hub, proto.StatusWorking, "owner-ahead")
		sendQuote(t, ctx, svc, "quote-1")
		sendOwnerText(t, ctx, svc, "owner-behind", "owner message behind")
		listedQueue(svc, hub, proto.StatusWorking, "owner-ahead") // before the list shows the others
		listedQueue(svc, hub, proto.StatusDone)
		if !turnAsks(t, ctx, svc, hub, "ix_owner_ahead", "quote-1") {
			t.Fatal("the owner's turn, the message queued behind it, did not ask the owner")
		}
		if !turnAsks(t, ctx, svc, hub, "ix_quote_own") {
			t.Fatal("the message's own turn wrote outward without the owner")
		}
	})
}

// The owner's message or a wake with no id, sent again with the same text while a turn runs (a recurring wake,
// "Continue"), takes a place of its own each time: queued ahead of a third-party message, the second one keeps the
// message's mark for the message's own turn.
func TestTheSameTextSentAgainTakesAPlaceOfItsOwn(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	clock := &testClock{now: time.Now().UTC()}
	svc, hub, _, _ := relayService(t, relayAnswers{clock: clock.Now})
	listedQueue(svc, hub, proto.StatusIdle)
	listedQueue(svc, hub, proto.StatusWorking)
	sendOwnerText(t, ctx, svc, "", "Continue")
	listedQueue(svc, hub, proto.StatusDone)
	turnAsks(t, ctx, svc, hub, "ix_first_continue")
	clock.add(5 * time.Minute)
	listedQueue(svc, hub, proto.StatusWorking)
	sendOwnerText(t, ctx, svc, "", "Continue")
	sendQuote(t, ctx, svc, "quote-1")
	listedQueue(svc, hub, proto.StatusDone)
	for i, want := range []bool{true, true, false} { // the second "Continue", the message's own, the next
		if got := turnAsks(t, ctx, svc, hub, fmt.Sprintf("ix_again_%d", i)); got != want {
			t.Fatalf("turn %d after the second \"Continue\" asked the owner: %v, want %v", i, got, want)
		}
	}
}

// The owner's messages from an app go in while the manager has not seen the turn running ahead of them yet, and the
// runtime queues them. The node reports each as queued (session.send answered queued, whoever sent it), and whether
// those reports come before or after a third-party message sent behind them is marked, each takes its place ahead of
// the message: the message keeps its mark for its own turn, after both of theirs, and the turn after it asks nothing.
func TestAnAppMessageQueuedBehindAnUnseenTurnKeepsTheMarkBehindIt(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(fmt.Sprintf("reports_after_the_message=%v", late), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			svc, hub, _, _ := relayService(t, relayAnswers{})
			listedQueue(svc, hub, proto.StatusIdle)
			report := func(id string) {
				svc.NodeEvent("server", "session.turn", json.RawMessage(`{"session_id":"main-sess","client_msg_id":"`+id+`","queued":true}`))
			}
			for _, id := range []string{"app-owner-1", "app-owner-2"} {
				sendOwnerText(t, ctx, svc, id, "owner message "+id)
				if !late {
					report(id)
				}
			}
			sendQuote(t, ctx, svc, "quote-1")
			if late {
				report("app-owner-1")
				report("app-owner-2")
			}
			for i, want := range []bool{true, true, true, true, false} { // the turn ahead, the owner's two, the message's own, the next
				if got := turnAsks(t, ctx, svc, hub, fmt.Sprintf("ix_app_owner_%d", i)); got != want {
					t.Fatalf("turn %d (the turn ahead, the owner's two, the message's own, the next) asked the owner: %v, want %v", i, got, want)
				}
			}
		})
	}
}

// With no third-party message, the owner's inputs ask nothing in any turn, in every way they take places: sent while a
// turn runs, the same text again, an app's message the node reports queued, a queue the list shows through an early
// turn end, a stopped row: a place marks nothing.
func TestOwnerOnlyInputsAskNothingThroughPlacesAndQueues(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	svc, hub, _, _ := relayService(t, relayAnswers{})
	listedQueue(svc, hub, proto.StatusIdle)
	listedQueue(svc, hub, proto.StatusWorking)
	sendOwnerText(t, ctx, svc, "", "Continue")
	sendOwnerText(t, ctx, svc, "", "Continue")
	sendOwnerText(t, ctx, svc, "own-1", "first owner message")
	listedQueue(svc, hub, proto.StatusWorking, "Continue", "Continue", "first owner message")
	listedQueue(svc, hub, proto.StatusDone) // released early, the queue still shown
	listedQueue(svc, hub, proto.StatusIdle)
	sendOwnerText(t, ctx, svc, "own-2", "second owner message")
	svc.NodeEvent("server", "session.turn", json.RawMessage(`{"session_id":"main-sess","client_msg_id":"own-2","queued":true}`))
	for i, queue := range [][]string{{"Continue", "first owner message"}, {"first owner message"}, nil, nil, nil} {
		if turnAsks(t, ctx, svc, hub, fmt.Sprintf("ix_owner_only_%d", i), queue...) {
			t.Fatalf("owner-only turn %d asked the owner", i)
		}
	}
}

// The node numbers each process's turns, and the manager ends a turn's marks only by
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

// A node holding a message behind a turn for a compaction writes it after other turns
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

// A clean send of an owner-only conversation (a scheduled wake) made while a turn runs takes a place, which carries no
// content taint: the send and the ones after it go with none, as with no place.
func TestACleanSendWhileATurnRunsCarriesNoContentTaint(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	svc, hub, _, _ := relayService(t, relayAnswers{})
	listedQueue(svc, hub, proto.StatusIdle)
	listedQueue(svc, hub, proto.StatusWorking)
	for _, id := range []string{"wake-1", "wake-2"} {
		res, err := svc.SendParams(ctx, assistant.SendParams{MachineID: "server", SessionID: "main-sess",
			Params: map[string]any{"client_msg_id": id, "text": "Run the scheduled health check"}})
		if ct, ok := res[proto.ParamContentTaint]; err != nil || ok {
			t.Fatalf("the clean send %s carried content taint %+v (err %v)", id, ct, err)
		}
	}
}

// queueSendHub answers every send to the conversation as a node whose runtime queued it behind a turn.
type queueSendHub struct{ *autonomyTestHub }

func (h queueSendHub) DeviceCall(ctx context.Context, call assistant.DeviceCall) (json.RawMessage, error) {
	if call.Method == assistant.DeviceSessionSendOnce || call.Method == assistant.DeviceSessionSend {
		return json.RawMessage(`{"ok":true,"queued":true}`), nil
	}
	return h.autonomyTestHub.DeviceCall(ctx, call)
}

// Two inputs with the same text and no id ("Continue"), sent while no turn is seen running and both answered queued,
// are two inputs: each takes a place, and a third-party message sent after them keeps its mark for its own turn.
func TestTheSameTextAnsweredQueuedTwiceTakesTwoPlaces(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	svc, hub, _ := seedPGServiceWith(t, settings.OrchestrationAutonomous, nil, nil,
		func(h *autonomyTestHub) assistant.Hub { return queueSendHub{h} })
	listedQueue(svc, hub, proto.StatusIdle)
	for range 2 {
		if err := svc.SendTrackMessage(ctx, proto.Session{MachineID: "server", SessionID: "main-sess"}, "Continue", ""); err != nil {
			t.Fatalf("SendTrackMessage: %v", err)
		}
	}
	sendQuote(t, ctx, svc, "quote-1")
	for i, want := range []bool{true, true, true, true, false} { // the turn ahead, the two inputs', the message's own, the next
		if got := turnAsks(t, ctx, svc, hub, fmt.Sprintf("ix_same_text_%d", i)); got != want {
			t.Fatalf("turn %d (the turn ahead, the two inputs', the message's own, the next) asked the owner: %v, want %v", i, got, want)
		}
	}
}

// The node reports an input queued that the manager knows no send of (a picture with no words, a send it heard of
// late): its place goes ahead of the third-party message's mark, failing closed, so the input's turn does not take the
// mark and the message's own turn asks the owner.
func TestAQueuedReportWithNoSendKnownGoesAheadOfTheMark(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	svc, hub, _, _ := relayService(t, relayAnswers{})
	listedQueue(svc, hub, proto.StatusIdle)
	sendQuote(t, ctx, svc, "quote-1")
	svc.NodeEvent("server", "session.turn", json.RawMessage(`{"session_id":"main-sess","client_msg_id":"app-picture-1","queued":true}`))
	for i, want := range []bool{true, true, true, false} { // the turn ahead, the picture's, the message's own, the next
		if got := turnAsks(t, ctx, svc, hub, fmt.Sprintf("ix_no_send_%d", i)); got != want {
			t.Fatalf("turn %d (the turn ahead, the picture's, the message's own, the next) asked the owner: %v, want %v", i, got, want)
		}
	}
}

// The hub tells the machine's manager of an app's message the node answered queued (session.input_queued, as
// hub/send.go sends it and the manager's bus takes it; a node too old to report it does not), and the manager takes it
// as the node's own report: the message, sent while no turn is seen running, with an id (the report names it by that
// alone) or with none (by its words: the frame the hub's test checks its bytes against, testkit.HubQueuedInputFrame),
// takes its place ahead of a third-party message, whether the report comes before or after that message is sent. The
// message keeps its mark for its own turn, and the turn after it asks nothing.
func TestAnAppMessageTheHubReportsQueuedKeepsTheMarkBehindIt(t *testing.T) {
	for _, id := range []string{"", "app-1"} {
		for _, late := range []bool{false, true} {
			t.Run(fmt.Sprintf("id=%s/reported_after_the_message=%v", id, late), func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
				defer cancel()
				svc, hub, _, _ := relayService(t, relayAnswers{})
				listedQueue(svc, hub, proto.StatusIdle)
				var frame struct {
					Event  string          `json:"event"`
					Params json.RawMessage `json:"params"`
				}
				if err := json.Unmarshal([]byte(testkit.HubQueuedInputFrame), &frame); err != nil || frame.Event != assistantwire.EventInputQueued {
					t.Fatalf("the hub's frame %q: %v", testkit.HubQueuedInputFrame, err)
				}
				report := frame.Params
				if id != "" {
					sent := map[string]any{"session_id": "main-sess", "client_msg_id": id, "text": "Please also run the tests"}
					report, _ = json.Marshal(assistantwire.QueuedInput("server", sent))
				}
				sendOwnerText(t, ctx, svc, id, "Please also run the tests")
				if !late {
					svc.NodeEvent(assistantwire.QueuedTurn(report))
				}
				sendQuote(t, ctx, svc, "quote-1")
				if late {
					svc.NodeEvent(assistantwire.QueuedTurn(report))
				}
				for i, want := range []bool{true, true, true, false} { // the turn ahead, the owner's, the message's own, the next
					if got := turnAsks(t, ctx, svc, hub, fmt.Sprintf("ix_hub_report_%d", i)); got != want {
						t.Fatalf("turn %d (the turn ahead, the owner's, the message's own, the next) asked the owner: %v, want %v", i, got, want)
					}
				}
			})
		}
	}
}

// The same words sent again with no id ("Continue"): the first while no turn is seen running, then a third-party
// message, then the second once the turn is seen, behind the message. The hub's report that the first was queued is
// the first's, not the second's (answers come in the order the sends went): the first takes its place ahead of the
// message, so its turn does not take the message's mark, the message's own turn asks the owner, and the second's,
// after it, does not.
func TestTheSameWordsAnsweredQueuedAreTheFirstSendsNotALaterOnes(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	svc, hub, _, _ := relayService(t, relayAnswers{})
	listedQueue(svc, hub, proto.StatusIdle)
	sendOwnerText(t, ctx, svc, "", "Continue")
	sendQuote(t, ctx, svc, "quote-1")
	listedQueue(svc, hub, proto.StatusWorking) // the turn ahead is seen
	sendOwnerText(t, ctx, svc, "", "Continue")
	// The first's report, as the manager takes the hub's (assistantwire.QueuedTurn): its words, no id.
	svc.NodeEvent("server", "session.turn", json.RawMessage(`{"queued":true,"session_id":"main-sess","text":"Continue"}`))
	listedQueue(svc, hub, proto.StatusDone)
	for i, want := range []bool{true, true, false} { // the first's, the message's own, the second's
		if got := turnAsks(t, ctx, svc, hub, fmt.Sprintf("ix_same_words_%d", i)); got != want {
			t.Fatalf("turn %d (the first \"Continue\"'s, the message's own, the second's) asked the owner: %v, want %v", i, got, want)
		}
	}
}
