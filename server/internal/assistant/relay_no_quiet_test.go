//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestRelayRecentOwnerActivityDoesNotHoldIdleDelivery(t *testing.T) {
	now := time.Now()
	b := relayBook{st: relayState{Spoke: map[string]time.Time{"conv1": now}}}
	for _, msg := range []relayMsg{
		{Tool: "conversation_send"},
		{Tool: superviseTool},
		{Tool: noticeTool},
		{Tool: askAnswerTool},
		{Tool: extensionEventTool},
	} {
		t.Run(msg.Tool, func(t *testing.T) {
			msg.At = now
			if wait := b.holdLocked("conv1", msg, now, false); wait != 0 {
				t.Fatalf("idle delivery held %s after recent owner input", wait)
			}
		})
	}
}

func TestConversationRelayDeliversAfterTurnWithRecentOwnerInput(t *testing.T) {
	s, f := newQuietService(t)
	stopHolds(t, s)
	ctx := context.Background()
	f.known["conv2"] = true
	session := func(status string) proto.Session {
		return proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: status}
	}
	s.UserSpoke(ctx, SessionRef{MachineID: "server", SessionID: "conv1"})
	f.setSessions("server", session(proto.StatusWorking),
		proto.Session{SessionID: "conv2", MachineID: "server", Assistant: true, Status: proto.StatusWorking})
	s.setSessions("server", []proto.Session{session(proto.StatusWorking)})
	for _, text := range []string{"first relay", "second relay"} {
		out, err := s.toolConversationSend(ctx, "conv2", json.RawMessage(`{"id":"conv1","text":"`+text+`"}`))
		if err != nil || !strings.Contains(out, "queued") {
			t.Fatalf("send %q: %q, %v", text, out, err)
		}
	}
	// A new owner input refreshes the activity clock while both relays are queued.
	s.UserSpoke(ctx, SessionRef{MachineID: "server", SessionID: "conv1"})
	if f.sentTo("conv1") != 0 || s.queuedFor("conv1") != 2 {
		t.Fatal("relays did not wait for the current turn")
	}
	f.setSessions("server", session(proto.StatusIdle))
	s.setSessions("server", []proto.Session{session(proto.StatusIdle)})
	waitFor(t, "first relay without owner silence", func() bool {
		return f.sentTo("conv1") == 1 && s.queuedFor("conv1") == 1
	})
	s.setSessions("server", []proto.Session{session(proto.StatusWorking)})
	s.setSessions("server", []proto.Session{session(proto.StatusIdle)})
	waitFor(t, "second relay retained for the next turn", func() bool {
		return f.sentTo("conv1") == 2 && s.queuedFor("conv1") == 0
	})
	notices := f.notices()
	if !strings.Contains(notices[0], "first relay") || !strings.Contains(notices[1], "second relay") {
		t.Fatalf("relays lost or reordered: %q", notices)
	}
}
