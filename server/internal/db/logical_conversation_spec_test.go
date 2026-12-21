package db

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
)

// A segment keeps its spec: the runtime and channel beside the model and effort, as prepared and as a later pick sets
// them; a segment written without them reads them empty.
func TestLogicalSegmentKeepsItsSpec(t *testing.T) {
	d, _ := historyDB(t)
	ctx := t.Context()
	if err := d.AdoptConversation(ctx, "m", "root", "first", "claude", "h1"); err != nil {
		t.Fatal(err)
	}
	op := ConversationSwitch{OperationID: "op", ExpectedEpoch: 1, SourceSegment: "first", Request: json.RawMessage(`{"launcher":"gw-codex"}`)}
	if err := d.BeginConversationSwitch(ctx, "m", "root", op); err != nil {
		t.Fatal(err)
	}
	var target logwire.Segment
	target.ID, target.MachineID, target.SessionID, target.Engine, target.SourceHistory = "second", "m", "next", "codex", "h2"
	target.Launcher, target.Model, target.Effort = "gw-codex", "gpt-x", "high"
	if err := d.PrepareConversationSegment(ctx, "m", "root", op.OperationID, target, SegmentRoute{Runtime: "codex", Channel: "gw"}, 10); err != nil {
		t.Fatal(err)
	}
	c, err := d.LogicalConversation(ctx, "m", "root")
	if err != nil || c == nil || len(c.Segments) != 2 {
		t.Fatalf("conversation = %+v %v", c, err)
	}
	if r := c.Route(c.Segments[0].ID); r != (SegmentRoute{}) {
		t.Fatalf("a segment written without a spec = %+v", r)
	}
	if s := c.Segments[1]; c.Route(s.ID) != (SegmentRoute{Runtime: "codex", Channel: "gw"}) || s.Launcher != "gw-codex" || s.Model != "gpt-x" || s.Effort != "high" {
		t.Fatalf("prepared segment = %+v", s)
	}
	if err := d.SetConversationPick(ctx, "m", "root", c.Epoch, ConversationPick{Launcher: "gw-claude", Runtime: "claude", Channel: "gw", Model: "m1"}); err != nil {
		t.Fatal(err)
	}
	if c, err = d.LogicalConversation(ctx, "m", "root"); err != nil {
		t.Fatal(err)
	}
	if a, _ := c.Active(); c.Route(a.ID) != (SegmentRoute{Runtime: "claude", Channel: "gw"}) || a.Launcher != "gw-claude" || a.Model != "m1" {
		t.Fatalf("picked = %+v", a)
	}
}
