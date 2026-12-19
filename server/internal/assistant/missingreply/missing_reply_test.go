package missingreply

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/sharedelegation"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// fakeHost is the recovery's Host on a platformtest.FakeBase, whose MemStore keeps the recorded inputs. ClaimReply
// answers claim and counts its calls; AfterSettle records the conversations it would recheck. HistorySource answers
// page as the turn's transcript (none fails), HeldBy held and QueuedFor queued; SendParams counts the messages the
// recovery would write, and AppendFeedOnce records the notices' ids.
type fakeHost struct {
	*platformtest.FakeBase
	claim   bool
	claims  int
	settled []string
	page    []proto.Item
	held    *proto.Interaction
	queued  int
	sends   int
	feed    []string
}

var _ Host = (*fakeHost)(nil)

func (h *fakeHost) AfterSettle(_ context.Context, _ func(context.Context, string, string), machine, sid string) {
	h.settled = append(h.settled, machine+"/"+sid)
}
func (h *fakeHost) AppendFeedOnce(_ context.Context, id, _, _, _ string, _ any) (bool, error) {
	h.feed = append(h.feed, id)
	return true, nil
}
func (h *fakeHost) HeldBy(context.Context, string, string) *proto.Interaction { return h.held }
func (h *fakeHost) HistorySource(_ context.Context, _, _ string, _, out any) error {
	if h.page == nil {
		return errors.New("no history in this test")
	}
	raw, err := json.Marshal(map[string]any{"items": h.page, "has_more": false})
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}
func (h *fakeHost) QueuedFor(string) int { return h.queued }
func (h *fakeHost) SendParams(_ context.Context, p assistantwire.SendParams) (map[string]any, error) {
	h.sends++
	return map[string]any{"session_id": p.SessionID}, nil
}
func (h *fakeHost) ClaimReply(string, proto.Item) bool {
	h.claims++
	return h.claim
}

func newFake(t *testing.T) (*Component, *fakeHost) {
	h := &fakeHost{FakeBase: platformtest.NewBase(t)}
	return New(h), h
}

func TestMissingReplyExchange(t *testing.T) {
	owner := proto.Item{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Summarize today's usage.", ClientMsgID: "app-1"}
	tool := proto.Item{ID: "t2#0", Seq: 2, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "tool", ToolName: "Bash"}
	result := proto.Item{ID: "r3#0", Seq: 3, Role: "user", Kind: proto.KindToolResult, ToolUseID: "tool", Text: "24 requests"}
	again := proto.Item{ID: "u4#0", Seq: 4, Role: "user", Kind: proto.KindText,
		Text: prompts.RenderAssistantAnswerAgain(prompts.AssistantAnswerAgain{Language: "en"})}
	if in := prompts.ParseInjected(again.Text); in == nil || in.State != "answer_again" {
		t.Fatalf("the follow-up does not parse as Persona's answer_again: %+v", in)
	}
	placeholder := proto.Item{ID: "a5#0", Seq: 5, Role: "assistant", Kind: proto.KindText, Text: "No response requested."}
	with := func(base proto.Item, edit func(*proto.Item)) proto.Item {
		edit(&base)
		return base
	}
	for _, tc := range []struct {
		name        string
		items       []proto.Item
		ok, retried bool
		reply       []proto.Item
	}{
		{name: "nothing", items: nil},
		{name: "tools after the owner's input", items: []proto.Item{owner, tool, result}, ok: true, reply: []proto.Item{tool, result}},
		{name: "after Persona's follow-up", items: []proto.Item{owner, tool, result, again, placeholder}, ok: true, retried: true,
			reply: []proto.Item{placeholder}},
		{name: "a second follow-up", items: []proto.Item{owner, again, with(again, func(it *proto.Item) { it.ID, it.Seq = "u6#0", 6 })}},
		{name: "a second ordinary input", items: []proto.Item{owner, tool, with(owner, func(it *proto.Item) {
			it.ID, it.Seq, it.ClientMsgID, it.Text = "u6#0", 6, "app-2", "And yesterday's?"
		})}},
		{name: "a queued follow-up", items: []proto.Item{owner, with(again, func(it *proto.Item) { it.Queued = true })}},
		{name: "a wake boundary", items: []proto.Item{owner, tool, with(result, func(it *proto.Item) { it.Wake = true })}},
		{name: "a queued owner input", items: []proto.Item{with(owner, func(it *proto.Item) { it.Queued = true }), tool}},
		{name: "a woken owner input", items: []proto.Item{with(owner, func(it *proto.Item) { it.Wake = true }), tool}},
		{name: "an owner input without an id", items: []proto.Item{with(owner, func(it *proto.Item) { it.ID = "" }), tool}},
		{name: "not the owner's words", items: []proto.Item{with(owner, func(it *proto.Item) { it.From = "another-chat" }), tool}},
		{name: "the node's whole cap", items: append([]proto.Item{owner}, make([]proto.Item, sharedelegation.HandoffTurnMost-1)...)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, reply, retried, ok := missingReplyExchange(tc.items)
			if ok != tc.ok || retried != tc.retried {
				t.Fatalf("ok, retried = %v, %v; want %v, %v", ok, retried, tc.ok, tc.retried)
			}
			if !ok {
				return
			}
			if got.ID != owner.ID {
				t.Fatalf("owner = %q, want %q", got.ID, owner.ID)
			}
			if !slices.EqualFunc(reply, tc.reply, func(a, b proto.Item) bool { return a.ID == b.ID }) {
				t.Fatalf("reply = %+v, want %+v", reply, tc.reply)
			}
		})
	}
}

func TestMissingFinalReply(t *testing.T) {
	text := func(role, s string) proto.Item { return proto.Item{Role: role, Kind: proto.KindText, Text: s} }
	tool := proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "tool", ToolName: "Bash"}
	result := proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "tool", Text: "done"}
	narration := text("assistant", "Let me check the usage.")
	narration.Narration = true
	clipped := text("assistant", "No response requested.")
	clipped.FullSize = 40000
	for _, tc := range []struct {
		name  string
		items []proto.Item
		want  bool
	}{
		{"nothing", nil, true},
		{"only tools", []proto.Item{tool, result}, true},
		{"only narration and tools", []proto.Item{narration, tool, result}, true},
		{"a placeholder", []proto.Item{tool, result, text("assistant", "No response requested.")}, true},
		{"a node-folded placeholder is still missing", []proto.Item{tool, result, {Role: "assistant", Kind: proto.KindThinking, Text: "No response requested."}}, true},
		{"a folded sentinel after an earlier progress line still means missing", []proto.Item{
			text("assistant", "I checked the logs and found the cause."), tool, result,
			{Role: "assistant", Kind: proto.KindThinking, Text: "No response requested."},
		}, true},
		{"ordinary thinking is not a placeholder", []proto.Item{tool, result, {Role: "assistant", Kind: proto.KindThinking, Text: "Checking the numbers."}}, true},
		{"an answer", []proto.Item{tool, result, text("assistant", "There were 24 requests today.")}, false},
		{"an answer before blank text", []proto.Item{text("assistant", "There were 24 requests."), text("assistant", "  ")}, false},
		{"a clipped answer", []proto.Item{tool, result, clipped}, false},
		{"an interrupted turn", []proto.Item{tool, {Role: "assistant", Kind: proto.KindNotice, Text: transcript.InterruptedNotice}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := missingFinalReply(tc.items); got != tc.want {
				t.Fatalf("missingFinalReply = %v, want %v", got, tc.want)
			}
		})
	}
}

// The durable claim: one attempt per recorded input, whichever manager or completion asks first; a newer input, or one
// recorded too long ago, gets none; an input the record does not hold is the Host's in-memory claim.
func TestDurableClaimAndCurrentInput(t *testing.T) {
	ctx := t.Context()
	c, h := newFake(t)
	const machine, sid = "server", "main-chat"
	key := replyInputPrefix + machine + "/" + sid
	owner := proto.Item{ID: "u1#0", Role: "user", Kind: proto.KindText, Text: "Summarize today's usage.", ClientMsgID: "app-1"}
	now := time.Now()

	if !c.replyInputCurrent(ctx, machine, sid, owner) {
		t.Fatal("with no record, the owner's input must count as current")
	}
	if c.claimMissingReply(ctx, machine, sid, owner) || h.claims != 1 {
		t.Fatalf("an input sent before the record must be the Host's claim (calls %d)", h.claims)
	}
	h.claims = 0

	c.RememberInput(ctx, machine, sid, "app-1", now)
	if c.replyInputCurrent(ctx, machine, sid, owner) {
		t.Fatal("an input not yet attempted is no current one for a notice")
	}
	if !c.claimMissingReply(ctx, machine, sid, owner) {
		t.Fatal("the recorded input's first claim must win")
	}
	if c.claimMissingReply(ctx, machine, sid, owner) {
		t.Fatal("a second claim of the same input must lose")
	}
	if !c.replyInputCurrent(ctx, machine, sid, owner) {
		t.Fatal("the attempted input must stay current")
	}
	if h.claims != 0 {
		t.Fatalf("a recorded input asked the Host %d times", h.claims)
	}
	raw, _ := h.MemStore().Raw(key)
	var rec map[string]any
	if err := json.Unmarshal(raw, &rec); err != nil || rec["id"] != "app-1" || rec["attempted"] != true || rec["revision"] != 2.0 {
		t.Fatalf("record = %s (%v), want app-1 attempted at revision 2", raw, err)
	}

	// An earlier input arriving late changes nothing; a newer one replaces the record and is no longer the owner's.
	c.RememberInput(ctx, machine, sid, "app-0", now.Add(-time.Minute))
	if !c.replyInputCurrent(ctx, machine, sid, owner) {
		t.Fatal("an older input replaced the record")
	}
	c.RememberInput(ctx, machine, sid, "app-2", now.Add(time.Second))
	if c.replyInputCurrent(ctx, machine, sid, owner) || c.claimMissingReply(ctx, machine, sid, owner) {
		t.Fatal("a newer input left the old one current or claimable")
	}
	newer := owner
	newer.ClientMsgID = "app-2"
	if !c.claimMissingReply(ctx, machine, sid, newer) {
		t.Fatal("the newer input's claim must win")
	}

	// An input recorded longer ago than the owner's sends are kept is not claimed.
	stale, _ := json.Marshal(replyInput{ID: "app-3", At: now.Add(-sharedelegation.HumanSendsKeep - time.Minute), Revision: 7})
	h.MemStore().SetRaw(key, stale)
	if c.claimMissingReply(ctx, machine, sid, proto.Item{ID: "u9#0", ClientMsgID: "app-3"}) {
		t.Fatal("a stale input was claimed")
	}

	// A first message has no app id: the Host's in-memory claim decides, as it does without a durable store.
	h.claim = true
	if !c.claimMissingReply(ctx, machine, sid, proto.Item{ID: "u1#0"}) || h.claims != 1 {
		t.Fatalf("a first message must be the Host's claim (calls %d)", h.claims)
	}
	h.SetStore(nil)
	if !c.claimMissingReply(ctx, machine, sid, owner) || h.claims != 2 || !c.replyInputCurrent(ctx, machine, sid, owner) {
		t.Fatalf("without a store the claim must be the Host's and the input current (calls %d)", h.claims)
	}
}

// A store that cannot be read claims nothing and leaves no notice: missing evidence costs a recovery, never a replay.
func TestUnreadableRecordClaimsNothing(t *testing.T) {
	ctx := t.Context()
	c, h := newFake(t)
	owner := proto.Item{ID: "u1#0", ClientMsgID: "app-1"}
	c.RememberInput(ctx, "server", "chat", "app-1", time.Now())
	h.MemStore().FailKey(replyInputPrefix+"server/chat", errors.New("database is down"))
	if c.claimMissingReply(ctx, "server", "chat", owner) || c.replyInputCurrent(ctx, "server", "chat", owner) || h.claims != 0 {
		t.Fatalf("an unreadable record was claimed or current (Host calls %d)", h.claims)
	}
}

// Recheck looks again only at the listed conversations whose input was recorded within the owner turn's bound.
func TestRecheckTakesRecentInputs(t *testing.T) {
	ctx := t.Context()
	c, h := newFake(t)
	now := time.Now()
	c.RememberInput(ctx, "server", "recent", "app-1", now)
	c.RememberInput(ctx, "server", "old", "app-2", now.Add(-31*time.Minute))
	c.RememberInput(ctx, "laptop", "elsewhere", "app-3", now)
	c.Recheck(ctx, "server", []proto.Session{{SessionID: "recent"}, {SessionID: "old"}, {SessionID: "unrecorded"}, {SessionID: "elsewhere"}},
		30*time.Minute)
	if !slices.Equal(h.settled, []string{"server/recent"}) {
		t.Fatalf("rechecked %v, want only server/recent", h.settled)
	}
}

// A settled turn with only tools after the owner's recorded input is asked once to answer again; while a card holds the
// turn or the relay queue holds a message for the conversation, the turn is not over, and the recovery writes nothing,
// asks nothing and leaves the input unclaimed.
func TestRecoverLeavesAHeldOrQueuedTurn(t *testing.T) {
	const machine, sid = "server", "main-chat"
	owner := proto.Item{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Summarize today's usage.", ClientMsgID: "app-1"}
	tool := proto.Item{ID: "t2#0", Seq: 2, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "tool", ToolName: "Bash"}
	result := proto.Item{ID: "r3#0", Seq: 3, Role: "user", Kind: proto.KindToolResult, ToolUseID: "tool", Text: "24 requests"}
	for _, tc := range []struct {
		name   string
		held   *proto.Interaction
		queued int
		asked  bool
	}{
		{name: "nothing holds the turn", asked: true},
		{name: "a card holds the turn", held: &proto.Interaction{}},
		{name: "the relay queue holds a message", queued: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			c, h := newFake(t)
			h.page, h.held, h.queued = []proto.Item{owner, tool, result}, tc.held, tc.queued
			var calls []string
			h.HandleCalls(func(_ context.Context, _, method string, _ any) (any, error) {
				calls = append(calls, method)
				return nil, nil
			})
			c.RememberInput(ctx, machine, sid, owner.ClientMsgID, time.Now())
			c.Recover(ctx, machine, proto.Session{SessionID: sid, Status: proto.StatusIdle})
			want := 0
			if tc.asked {
				want = 1
			}
			if h.sends != want || len(calls) != want || len(h.feed) != 0 {
				t.Fatalf("messages %d, calls %v, notices %v; want %d message, %d call, no notice", h.sends, calls, h.feed, want, want)
			}
			if tc.asked && calls[0] != assistantwire.DeviceAssistantAnswerAgain {
				t.Fatalf("called %q, want %q", calls[0], assistantwire.DeviceAssistantAnswerAgain)
			}
			raw, _ := h.MemStore().Raw(replyInputPrefix + machine + "/" + sid)
			var rec replyInput
			if err := json.Unmarshal(raw, &rec); err != nil || rec.Attempted != tc.asked {
				t.Fatalf("record = %s (%v), want attempted %v", raw, err, tc.asked)
			}
		})
	}
}
