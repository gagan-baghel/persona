//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/conversationlog/logread"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// assistant.main_handoff_skips_background asks the handoff a new main conversation reads (New main chat, the idle
// rotation) to leave the background rounds out; off (the default) it asks as before, and a node that does not know
// the flag hands over every round.
func TestMainHandoffAsksToSkipTheBackgroundRounds(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	var asked []map[string]any
	f.answerNode(DeviceAssistantHandoff, func(_ string, raw json.RawMessage) (any, error) {
		var p map[string]any
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		asked = append(asked, p)
		return mainHandoff{Summary: "the plan so far"}, nil
	})
	if h, err := s.prepareMainHandoff(t.Context(), "server", "conv1"); err != nil || h.Summary != "the plan so far" {
		t.Fatalf("default handoff: %+v %v", h, err)
	}
	setSettings(t, s, func(v *Settings) { v.MainHandoffSkipsBackground = true })
	if h, err := s.prepareMainHandoff(t.Context(), "server", "conv1"); err != nil || h.Summary != "the plan so far" {
		t.Fatalf("skipping handoff: %+v %v", h, err)
	}
	if len(asked) != 2 {
		t.Fatalf("handoff reads: %+v", asked)
	}
	if _, set := asked[0]["skip_background"]; set {
		t.Fatalf("off by default, the handoff is asked as before: %+v", asked[0])
	}
	if asked[1]["skip_background"] != true || asked[1]["session_id"] != "conv1" {
		t.Fatalf("on, the handoff is asked to skip the background rounds: %+v", asked[1])
	}
}

// handoffItemsStore is a conversationHistoryStore with only stored items, for durable history Handoff.
type handoffItemsStore struct {
	conversationHistoryStore
	rows []logwire.Item
}

func (h handoffItemsStore) ConversationItems(context.Context, string, string, string, int, int, int, bool) ([]logwire.Item, error) {
	return h.rows, nil
}

// The handoff read from the hub's stored history leaves the background rounds out the same way the node does.
func TestStoredHandoffCanLeaveTheBackgroundRoundsOut(t *testing.T) {
	s := newTestService(t, newFakeHub().withMachine())
	var rows []logwire.Item
	for i, it := range []proto.Item{
		{Role: "user", Kind: proto.KindText, Text: "plan the trip", ClientMsgID: "m1"},
		{Role: "assistant", Kind: proto.KindText, Text: "Here is a plan."},
		{Role: "user", Kind: proto.KindText, Text: "check the build task", Source: &proto.MessageSource{Kind: proto.SourceSupervision}},
		{Role: "assistant", Kind: proto.KindToolUse, Text: "tool"},
		{Role: "assistant", Kind: proto.KindText, Text: "The build task is on track."},
		{Role: "user", Kind: proto.KindText, Text: "hello from the side", Source: &proto.MessageSource{Kind: proto.SourceConversation, ConversationID: "side"}},
		{Role: "assistant", Kind: proto.KindText, Text: "Answered the side conversation."},
		{Role: "user", Kind: proto.KindText, Text: "book the hotel", ClientMsgID: "m2"},
		{Role: "assistant", Kind: proto.KindText, Text: "Booked."},
	} {
		it.ID, it.Seq = fmt.Sprintf("i%d", i+1), i+1
		row, err := logread.Bound(it)
		if err != nil || !row.Complete {
			t.Fatalf("item %d: %+v %v", i, row, err)
		}
		rows = append(rows, row)
	}
	tail := len(rows)
	// no coverage recorded, so the handoff is read as partial (allowPartial), as it is while the source is offline
	h := &db.ConversationHistory{MachineID: "server", SessionID: "conv1", History: "h1", TailSeq: &tail, SummaryKnown: true,
		Summary: "the plan so far"}
	recent := func(skip bool) string {
		out, ok := s.durableHistory().Handoff(t.Context(), handoffItemsStore{rows: rows}, h, true, skip)
		if !ok {
			t.Fatalf("no handoff (skip %v)", skip)
		}
		var got mainHandoff
		if err := json.Unmarshal(out, &got); err != nil || got.Summary != "the plan so far" || !got.Partial {
			t.Fatalf("handoff (skip %v): %s %v", skip, out, err)
		}
		var texts []string
		for _, r := range got.Recent {
			texts = append(texts, r.Text)
		}
		return strings.Join(texts, "|")
	}
	if got, want := recent(false), "plan the trip|Here is a plan.|check the build task|The build task is on track.|hello from the side|"+
		"Answered the side conversation.|book the hotel|Booked."; got != want {
		t.Fatalf("every round:\n got %s\nwant %s", got, want)
	}
	if got, want := recent(true), "plan the trip|Here is a plan.|book the hotel|Booked."; got != want {
		t.Fatalf("the owner's own:\n got %s\nwant %s", got, want)
	}
}
