//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func ownerQuoteRelay(at time.Time, fromTitle, text string) relayMsg {
	return relayMsg{From: "conv-main", FromTitle: fromTitle, Tool: "conversation_send", At: at,
		Quote: &relayRequest{BriefRequest: BriefRequest{Text: text, At: at, MessageID: "om_owner_1"}}}
}

func seedRelayQueue(t *testing.T, s *Service, sid string, msgs ...relayMsg) {
	t.Helper()
	s.relays.mu.Lock()
	defer s.relays.mu.Unlock()
	if s.relays.st.Queue == nil {
		s.relays.st.Queue = map[string][]relayMsg{}
	}
	s.relays.st.Queue[sid] = append(s.relays.st.Queue[sid], msgs...)
}

func TestOwnerWaitingNoticeVerifiedQuotesOnly(t *testing.T) {
	s, _ := newQuietService(t)
	now := time.Now().UTC()
	at := now.Add(-3 * time.Minute)
	plain := relayMsg{From: "conv-agent", FromTitle: "Research", Tool: "conversation_send", At: at, Text: "please run the report"}
	seedRelayQueue(t, s, "conv1", plain, relayMsg{From: "t1", Tool: noticeTool, State: "done", At: at, Text: "report"})
	if got := s.relays.ownerNoticeText("conv1", now); got != "" {
		t.Fatalf("ordinary relays produced an owner notice: %q", got)
	}
	const correction = "Stop the outbound migration; the plan changed."
	seedRelayQueue(t, s, "conv1", ownerQuoteRelay(at, "Main conversation", correction))
	if s.relays.ownerNoticeText("conv2", now) != "" || !strings.Contains(s.relays.ownerNoticeText("conv1", now), correction) || s.relays.ownerNoticeText("conv1", now) != "" {
		t.Fatal("a verified correction must appear once and only in its conversation")
	}
}

func TestOwnerWaitingNoticeZeroValueSafe(t *testing.T) {
	var nilS *Service
	if new(Service).ownerNoticeText("conv1") != "" || new(relayBook).ownerNoticeText("conv1", time.Now()) != "" || nilS.ownerNoticeText("conv1") != "" {
		t.Fatal("an empty service or relay book must give no notice")
	}
}

func TestOwnerToolResultAppendsSecondBlockOnly(t *testing.T) {
	s, _ := newQuietService(t)
	created := s.Tool(t.Context(), ToolCall{MachineID: "server", SessionID: "conv1", Name: "todo_create",
		Arguments: json.RawMessage(`{"title":"Owner notice baseline todo"}`)})
	if created.IsError || len(created.Content) != 1 || !strings.HasPrefix(created.Content[0].Text, "Created: ") {
		t.Fatalf("setup todo_create failed: %+v", created)
	}
	call := func(receiver *Service, blocks int) []proto.Content {
		t.Helper()
		res := receiver.Tool(t.Context(), ToolCall{MachineID: "server", SessionID: "conv1", Name: "todo_list", Arguments: json.RawMessage(`{}`)})
		if res.IsError || len(res.Content) != blocks {
			t.Fatalf("expected %d blocks: %+v", blocks, res)
		}
		return res.Content
	}
	base := call(s, 1)[0].Text
	if !strings.Contains(base, "Owner notice baseline todo") {
		t.Fatalf("missing baseline todo: %q", base)
	}
	now := time.Now().UTC()
	plain := relayMsg{From: "conv-agent", Tool: "conversation_send", At: now, Text: "plain relay must not annotate"}
	seedRelayQueue(t, s, "conv1", plain, ownerQuoteRelay(now.Add(-time.Minute), "Main conversation", "Use the new endpoint before writing."))
	withNotice := call(s, 2)
	s.a2aInTurn.Begin("conv1")
	call(s, 1) // An outstanding hook must leave the previously announced quote marked.
	s.a2aInTurn.End("conv1")
	if withNotice[0].Text != base || call(s, 1)[0].Text != base {
		t.Fatal("owner notice changed the original tool result")
	}
	if block := withNotice[1]; block.Type != "text" || !strings.HasPrefix(block.Text, ownerNoticePrefix) || len(block.Text) > ownerNoticeBlockMaxBytes {
		t.Fatalf("invalid second block: %+v", block)
	}
	other, _ := newQuietService(t)
	seedRelayQueue(t, other, "conv1", plain)
	call(other, 1)
}
