package schedulewatch

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestNeedsYouConfirmation(t *testing.T) {
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	tool := proto.Item{ID: "tu1", Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "call-1"}
	text := proto.Item{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: "working"}

	t.Run("pending interaction settles after two polls", func(t *testing.T) {
		c := proto.Session{State: proto.StateNeedsYou, PendingInteractions: 1}
		var confirmation NeedsYouConfirmation
		if confirmation.Settled(c, tool, true, now) {
			t.Fatal("first needs-you poll settled a pending interaction")
		}
		if !confirmation.Settled(c, tool, true, now.Add(time.Second)) {
			t.Fatal("second unchanged pending interaction did not settle")
		}
	})

	t.Run("active tool item without a card stays open", func(t *testing.T) {
		c := proto.Session{State: proto.StateNeedsYou}
		var confirmation NeedsYouConfirmation
		for i := 0; i < 20; i++ {
			if confirmation.Settled(c, tool, true, now.Add(time.Duration(i)*time.Second)) {
				t.Fatalf("unchanged active tool item settled at poll %d", i+1)
			}
		}
	})

	t.Run("unconfirmed prose wait needs the full grace", func(t *testing.T) {
		c := proto.Session{State: proto.StateNeedsYou}
		var confirmation NeedsYouConfirmation
		if confirmation.Settled(c, text, true, now) {
			t.Fatal("first needs-you poll settled")
		}
		if confirmation.Settled(c, text, true, now.Add(UnconfirmedNeedsYouGrace-time.Second)) {
			t.Fatal("unconfirmed needs-you settled before the grace elapsed")
		}
		if !confirmation.Settled(c, text, true, now.Add(UnconfirmedNeedsYouGrace)) {
			t.Fatal("stable unconfirmed needs-you did not settle after the grace")
		}
	})

	t.Run("new tool item restarts a pending interaction streak", func(t *testing.T) {
		c := proto.Session{State: proto.StateNeedsYou, PendingInteractions: 1}
		nextTool := proto.Item{ID: "tu2", Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "call-2"}
		var confirmation NeedsYouConfirmation
		if confirmation.Settled(c, tool, true, now) {
			t.Fatal("first poll settled")
		}
		if confirmation.Settled(c, nextTool, true, now.Add(time.Second)) {
			t.Fatal("new tool work did not restart the needs-you streak")
		}
		if confirmation.Settled(c, nextTool, true, now.Add(2*time.Second)) {
			t.Fatal("first poll after new tool work settled")
		}
		if !confirmation.Settled(c, nextTool, true, now.Add(3*time.Second)) {
			t.Fatal("second unchanged poll after new tool work did not settle")
		}
	})

	t.Run("unreadable item resets the streak", func(t *testing.T) {
		c := proto.Session{State: proto.StateNeedsYou, PendingInteractions: 1}
		var confirmation NeedsYouConfirmation
		confirmation.Settled(c, tool, true, now)
		if confirmation.Settled(c, proto.Item{}, false, now.Add(time.Second)) {
			t.Fatal("unreadable item settled the wait")
		}
		if confirmation.Settled(c, tool, true, now.Add(2*time.Second)) {
			t.Fatal("first readable poll after an unknown item settled")
		}
		if !confirmation.Settled(c, tool, true, now.Add(3*time.Second)) {
			t.Fatal("second consecutive readable poll did not settle")
		}
	})
}
