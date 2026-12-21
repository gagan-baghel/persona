package db

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
)

// LogicalConversations reads every live conversation in one read-only snapshot, not one transaction per
// conversation (#18578: 1+N transactions held N connections in turn on every read-loop pass), and answers exactly
// what reading each one by itself does: the same conversations in the same order, with their segments, routes and
// unfinished switch.
func TestLogicalConversationsOneSnapshot(t *testing.T) {
	d, _ := historyDB(t)
	ctx := t.Context()
	const n = 6
	for i := range n {
		if err := d.AdoptConversation(ctx, fmt.Sprintf("machine-%d", i%2), fmt.Sprintf("chat-%d", n-i), fmt.Sprintf("seg-%d", i), "claude", fmt.Sprintf("h-%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	// One with a prepared second segment on another machine (a route and an unfinished switch).
	prepareLogicalSwitch(t, d)
	// Another with a prepared segment whose route is set.
	op := ConversationSwitch{OperationID: "done-op", ExpectedEpoch: 1, SourceSegment: "seg-0", Request: json.RawMessage(`{}`)}
	if err := d.BeginConversationSwitch(ctx, "machine-0", "chat-6", op); err != nil {
		t.Fatal(err)
	}
	var seg logwire.Segment
	seg.ID = "seg-0b"
	seg.MachineID = "machine-9"
	seg.SessionID = "chat-x"
	seg.Engine = "codex"
	seg.SourceHistory = "h-0b"
	if err := d.PrepareConversationSegment(ctx, "machine-0", "chat-6", op.OperationID, seg, SegmentRoute{Runtime: "codex", Channel: "stable"}, 0); err != nil {
		t.Fatal(err)
	}
	// One deleted: not listed.
	if _, err := d.pool.Exec(ctx, `UPDATE logical_conversations SET deleted_at = now() WHERE machine_id = 'machine-1' AND session_id = 'chat-5'`); err != nil {
		t.Fatal(err)
	}
	var keys [][2]string
	rows, err := d.pool.Query(ctx, `SELECT machine_id, session_id FROM logical_conversations WHERE deleted_at IS NULL ORDER BY machine_id, session_id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var k [2]string
		if err := rows.Scan(&k[0], &k[1]); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k)
	}
	rows.Close()
	var want []LogicalConversation
	for _, k := range keys {
		c, err := d.LogicalConversation(ctx, k[0], k[1])
		if err != nil || c == nil {
			t.Fatalf("%v: %v, %v", k, c, err)
		}
		want = append(want, *c)
	}
	if len(want) != n { // n adopted + the switch fixture's root - the deleted one
		t.Fatalf("fixture has %d live conversations, want %d", len(want), n)
	}
	before := d.PoolStats().TransactionsBegun
	got, err := d.LogicalConversations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if begun := d.PoolStats().TransactionsBegun - before; begun != 1 {
		t.Fatalf("LogicalConversations began %d transactions for %d conversations, want 1 snapshot", begun, len(want))
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("LogicalConversations differs from reading each one:\n got %+v\nwant %+v", got, want)
	}
	var routed, switching bool
	for _, c := range got {
		if len(c.Routes) > 0 {
			routed = true
		}
		if c.Switch != nil {
			switching = true
		}
	}
	if !routed || !switching {
		t.Fatalf("fixture lacks a route (%v) or an unfinished switch (%v)", routed, switching)
	}
	// Nothing at all: no rows, still one snapshot.
	empty, _ := historyDB(t)
	if list, err := empty.LogicalConversations(ctx); err != nil || len(list) != 0 {
		t.Fatalf("empty = %v, %v", list, err)
	}
}

// ConversationsWithPendingInput answers in one read what ConversationInputPending answers for each conversation
// (#22290: logicalSweep asked each logical conversation by itself on every sweep): exactly the conversations with input
// queued, sending or in doubt, and none whose input was delivered, expired or never came.
func TestConversationsWithPendingInputAgreesWithEachConversation(t *testing.T) {
	d, _ := historyDB(t)
	ctx := t.Context()
	states := map[string]string{"chat-1": "queued", "chat-2": "sending", "chat-3": "accepted", "chat-4": "in_doubt", "chat-5": "expired", "chat-6": ""}
	for session, state := range states {
		if err := d.AdoptConversation(ctx, "machine-0", session, "seg-"+session, "claude", "h-"+session); err != nil {
			t.Fatal(err)
		}
		if state == "" {
			continue
		}
		c, err := d.LogicalConversation(ctx, "machine-0", session)
		if err != nil || c == nil {
			t.Fatalf("%s: %+v %v", session, c, err)
		}
		if err := d.EnqueueConversationInput(ctx, "machine-0", session, "input-"+session, c.Epoch, json.RawMessage(`{"text":"hello"}`)); err != nil {
			t.Fatal(err)
		}
		if _, err := d.pool.Exec(ctx, `UPDATE conversation_inputs SET state=$3, claimed_at=now() WHERE logical_machine=$1 AND logical_session=$2`, "machine-0", session, state); err != nil {
			t.Fatal(err)
		}
	}
	got, err := d.ConversationsWithPendingInput(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[[2]string]bool{{"machine-0", "chat-1"}: true, {"machine-0", "chat-2"}: true, {"machine-0", "chat-4"}: true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("conversations with pending input: got %v, want %v", got, want)
	}
	for session := range states {
		each, err := d.ConversationInputPending(ctx, "machine-0", session)
		if err != nil {
			t.Fatal(err)
		}
		if each != got[[2]string{"machine-0", session}] {
			t.Fatalf("%s (%q): one read says %v, the read for it alone %v", session, states[session], got[[2]string{"machine-0", session}], each)
		}
	}
}
