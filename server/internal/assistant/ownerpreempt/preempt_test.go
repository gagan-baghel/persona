package ownerpreempt

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func sendResult(t *testing.T, id string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"session_id": id})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestBackgroundRoundPreemptsWhileLive(t *testing.T) {
	b := &Book{}
	start := NewRoundStart("c1", "supervise", false)
	start.Sent(b, sendResult(t, "c1"))

	if !b.IsBackgroundRound("c1") {
		t.Fatal("a background send starts a live round")
	}
	if preempt, kind := b.OwnerPreempt("c1"); !preempt || kind != "supervise" {
		t.Fatalf("owner should preempt the background round: %v %q", preempt, kind)
	}

	// A working list keeps it even when old.
	b.RoundsSeen([]proto.Session{{SessionID: "c1", Status: proto.StatusWorking}})
	b.Age("c1", time.Hour)
	if !b.IsBackgroundRound("c1") {
		t.Fatal("a seen-working round survives aging")
	}
}

func TestNeverSeenWorkingDropsAfterStartWait(t *testing.T) {
	b := &Book{}
	NewRoundStart("c1", "supervise", false).Sent(b, sendResult(t, "c1"))
	b.Age("c1", StartWait+time.Second)
	if b.IsBackgroundRound("c1") {
		t.Fatal("a round never seen working is dropped after StartWait")
	}
	if preempt, _ := b.OwnerPreempt("c1"); preempt {
		t.Fatal("the aged unseen round must not preempt")
	}
}

func TestStoppedListEndsTheRound(t *testing.T) {
	b := &Book{}
	NewRoundStart("c1", "supervise", false).Sent(b, sendResult(t, "c1"))
	b.RoundsSeen([]proto.Session{{SessionID: "c1", Status: proto.StatusWorking}})
	b.RoundsSeen([]proto.Session{{SessionID: "c1", Status: proto.StatusIdle}})
	if b.IsBackgroundRound("c1") {
		t.Fatal("an idle list ends the round")
	}
}

func TestOwnerStartedRoundIsNotBackground(t *testing.T) {
	b := &Book{}
	NewRoundStart("c1", "", false).Sent(b, sendResult(t, "c1"))
	if b.IsBackgroundRound("c1") {
		t.Fatal("an owner/foreground send is no background round")
	}
}

func TestBackgroundIntoWorkingRoundQueuesThenStartsNext(t *testing.T) {
	b := &Book{}
	// The owner's own round is in flight.
	NewRoundStart("c1", "", true).Sent(b, sendResult(t, "c1"))
	b.RoundsSeen([]proto.Session{{SessionID: "c1", Status: proto.StatusWorking}})
	// A background message joins the working round.
	NewRoundStart("c1", "followup", true).Sent(b, sendResult(t, "c1"))
	if b.IsBackgroundRound("c1") {
		t.Fatal("the joined background message must not replace the owner's live round yet")
	}
	// The owner's round ends; the queued background message starts its own.
	b.RoundsSeen([]proto.Session{{SessionID: "c1", Status: proto.StatusIdle}})
	if !b.IsBackgroundRound("c1") {
		t.Fatal("the queued background message should start the next round")
	}
	if preempt, kind := b.OwnerPreempt("c1"); !preempt || kind != "followup" {
		t.Fatalf("the follow-up round should preempt: %v %q", preempt, kind)
	}
}

func TestOwnerSentDropsUnseenQueuedMark(t *testing.T) {
	b := &Book{}
	b.Seed("c1", "followup", false, time.Now())
	// Seeded directly as queued: emulate via the transition instead.
	b.mu.Lock()
	m := b.rounds["c1"]
	m.queued = true
	b.rounds["c1"] = m
	b.mu.Unlock()
	b.OwnerSent("c1")
	if _, ok := b.rounds["c1"]; ok {
		t.Fatal("an owner message before the queued round is seen working drops the mark")
	}
}

func TestNewConversationIDFromSendResult(t *testing.T) {
	b := &Book{}
	start := NewRoundStart("", "supervise", false)
	start.Sent(b, sendResult(t, "new-id"))
	if !b.IsBackgroundRound("new-id") {
		t.Fatal("the node-returned session id must key the mark")
	}
}

func TestKeepPrunesAncientMarks(t *testing.T) {
	b := &Book{}
	NewRoundStart("c1", "supervise", false).Sent(b, sendResult(t, "c1"))
	b.Age("c1", Keep+time.Second)
	// The next send sweeps expired marks.
	NewRoundStart("c2", "supervise", false).Sent(b, sendResult(t, "c2"))
	b.mu.Lock()
	_, gone := b.rounds["c1"]
	b.mu.Unlock()
	if gone {
		t.Fatal("marks older than Keep are pruned on the next send")
	}
}
