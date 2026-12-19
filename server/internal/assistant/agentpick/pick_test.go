package agentpick

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestPickNilIsZeroSession(t *testing.T) {
	if got := Pick(nil); got.MachineID != "" || got.SessionID != "" {
		t.Fatalf("Pick(nil) = %+v, want zero Session", got)
	}
}

func TestPickOrdersByStateThenRecency(t *testing.T) {
	now := time.Now()
	older := proto.Session{SessionID: "working-old", State: proto.StateWorking, UpdatedAt: now.Add(-time.Hour)}
	newer := proto.Session{SessionID: "working-new", State: proto.StateWorking, UpdatedAt: now}
	needs := proto.Session{SessionID: "needs", State: proto.StateNeedsYou, UpdatedAt: now.Add(-2 * time.Hour)}
	if got := Pick([]proto.Session{older, newer, needs}); got.SessionID != "needs" {
		t.Fatalf("state priority = %q, want needs", got.SessionID)
	}
	if got := Pick([]proto.Session{older, newer}); got.SessionID != "working-new" {
		t.Fatalf("recency tie-break = %q, want working-new", got.SessionID)
	}
}
