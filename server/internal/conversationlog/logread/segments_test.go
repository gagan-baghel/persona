package logread

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestSegmentProjectionKeepsLegacyIdentityAndPhysicalLineOffsets(t *testing.T) {
	end := 100 // Only two normalized items, but one hundred physical lines.
	first := logwire.Segment{ID: "one", Ordinal: 1, FrozenEnd: &end}
	second := logwire.Segment{ID: "two", Ordinal: 2, Offset: end}
	physical := proto.Item{ID: "line1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "same words", SourceFingerprint: "record"}
	legacy, ok, err := Project(first, physical, "root", "chat", "h1")
	if err != nil || !ok || legacy.ID != physical.ID || legacy.Seq != 1 || legacy.SourceFingerprint != "record" {
		t.Fatalf("changed the first segment: %+v %v", legacy, err)
	}
	next, ok, err := Project(second, physical, "root", "chat", "h1")
	if err != nil || !ok || next.ID == legacy.ID || next.Seq != 101 || !proto.PositionalItemID(next.ID) {
		t.Fatalf("overlapping segment identity: %+v %v", next, err)
	}
	segment, source, ok := proto.ParseSegmentItemID(next.ID)
	if !ok || segment != "two" || source != physical.ID {
		t.Fatalf("source reference %q %q", segment, source)
	}
	// Filling a missing earlier physical line changes no later cursor.
	physical.Seq = 50
	if _, ok, err := Project(first, physical, "root", "chat", "h1"); err != nil || !ok {
		t.Fatal(err)
	}
	if next, _, _ := Project(second, proto.Item{ID: "later", Seq: 1}, "root", "chat", "h1"); next.Seq != 101 {
		t.Fatal(next.Seq)
	}
	for _, kind := range []string{"title", "wake", "queued"} {
		if _, ok, err := Project(first, proto.Item{ID: kind, Seq: 101, Wake: kind == "wake", Queued: kind == "queued"}, "root", "chat", "h1"); err != nil || ok {
			t.Fatalf("retired tail projected: %s %v", kind, err)
		}
	}
	from, through, err := Span(second, 0, 0)
	if err != nil || from != 100 || through != 100 {
		t.Fatalf("missing empty boundary bridge: %d %d %v", from, through, err)
	}
}

// A source answers a cursor past its end (it renumbered its lines under a new history) with from > through: that
// is the empty span at its end, so the batch still reaches its reader, never an error.
func TestSegmentSpanPastTheSourceEndIsEmptyAtTheEnd(t *testing.T) {
	end := 100
	retired := logwire.Segment{ID: "one", Ordinal: 1, FrozenEnd: &end}
	active := logwire.Segment{ID: "two", Ordinal: 2, Offset: end}
	if from, through, err := Span(active, 9, 4); err != nil || from != 104 || through != 104 {
		t.Fatalf("cursor past the end: %d %d %v", from, through, err)
	}
	if from, through, err := Span(retired, 120, 90); err != nil || from != 90 || through != 90 {
		t.Fatalf("cursor past a retired source's end: %d %d %v", from, through, err)
	}
	for _, span := range [][2]int{{-1, 4}, {4, -1}} {
		if _, _, err := Span(active, span[0], span[1]); err == nil || err.Error() != "invalid source span" {
			t.Fatalf("negative span %v accepted", span)
		}
	}
}

func TestSegmentProjectionPreservesEmptyToolViews(t *testing.T) {
	var s logwire.Segment
	for _, views := range [][]wire.View{nil, {}} {
		got, ok, err := Project(s, proto.Item{ToolViews: views}, "root", "chat", "h1")
		if err != nil || !ok || len(got.ToolViews) != 0 || (got.ToolViews == nil) != (views == nil) {
			t.Fatalf("projected %#v as %#v (ok=%v, err=%v)", views, got.ToolViews, ok, err)
		}
	}
}

func TestSegmentProjectionRewritesReferencesWithoutMutatingSource(t *testing.T) {
	s := logwire.Segment{ID: "second", Ordinal: 2, Offset: 100, MachineID: "physical"}
	lat, lon := 39.9, 116.3
	view := wire.View{Fallback: "Route", Sections: []wire.Section{{Items: []wire.Component{{Type: wire.ComponentMap, Markers: []wire.MapMarker{{ID: "p1", Lat: &lat, Lon: &lon, Label: "A"}}}}}}}
	it := proto.Item{ID: "tool", Seq: 2, Stored: &proto.StoredItem{MachineID: "physical", SessionID: "private", History: "source", ItemID: "tool"},
		ToolViews: []wire.View{view}, Image: &proto.Image{Lazy: true, Version: "first"},
		Fold: &proto.Fold{ThroughSeq: 5, ThroughID: "last", LatestThinking: &proto.Item{ID: "thought", Seq: 3},
			Images:    []proto.FoldImage{{ItemID: "picture", Machine: "camera", Version: "second"}},
			ToolViews: []proto.FoldToolView{{ItemID: "res1", ToolUseID: "use1", Tool: "amap_route", View: view}}}}
	before, _ := json.Marshal(it)
	got, ok, err := Project(s, it, "logical-machine", "logical-chat", "logical-history")
	if err != nil || !ok {
		t.Fatal(err)
	}
	if got.Stored.MachineID != "logical-machine" || got.Stored.SessionID != "logical-chat" || got.Stored.History != "logical-history" || got.Stored.ItemID != got.ID {
		t.Fatalf("physical reference escaped %+v", got.Stored)
	}
	if got.Fold.ThroughSeq != 105 || got.Fold.ThroughID != s.ItemID("last") || got.Fold.LatestThinking.Seq != 103 {
		t.Fatalf("fold is not projected %+v", got.Fold)
	}
	if len(got.Fold.ToolViews) != 1 || got.Fold.ToolViews[0].ItemID != s.ItemID("res1") || got.Fold.ToolViews[0].ToolUseID != s.ItemID("use1") {
		t.Fatalf("fold tool views not projected: %+v", got.Fold.ToolViews)
	}
	if got.Image.SourceMachine != "physical" || got.Image.Version != "first" ||
		got.Fold.Images[0].ItemID != s.ItemID("picture") || got.Fold.Images[0].SourceMachine != "physical" ||
		got.Fold.Images[0].Machine != "camera" || got.Fold.Images[0].Version != "second" {
		t.Fatalf("image sources not projected: %+v, %+v", got.Image, got.Fold.Images)
	}
	got.ToolViews[0].Fallback = "Mutated"
	got.Fold.ToolViews[0].Tool = "mutated"
	after, _ := json.Marshal(it)
	if string(before) != string(after) {
		t.Fatal("mutated runtime-owned pointers or slices")
	}
}

func TestSegmentProjectionRejectsInt32Overflow(t *testing.T) {
	s := logwire.Segment{ID: "boundary", Ordinal: 2, Offset: MaxLogicalSeq - 1}
	if seq, err := Seq(s, 1); err != nil || seq != MaxLogicalSeq {
		t.Fatalf("last safe cursor %d %v", seq, err)
	}
	if _, err := Seq(s, 2); !errors.Is(err, ErrSequenceOverflow) || err.Error() != "conversation sequence exceeds the supported range" {
		t.Fatalf("overflow accepted: %v", err)
	}
	if _, err := Seq(s, -1); err == nil {
		t.Fatal("negative cursor accepted")
	}
}

// TestSegmentProjectionRewritesTurnDurationUserItemID locks the reference
// projection for turn_duration.user_item_id. A supervision round's input item
// is projected to "segment:<segment>:<physical-id>" for an ordinal>1 logical
// segment, and the runtime's own turn-end record links the round's input by
// its physical id. If that link is not projected too, the round closer no
// longer equals the projected round start and supervision round closure scans
// past the round's own close.
func TestSegmentProjectionRewritesTurnDurationUserItemID(t *testing.T) {
	seg := logwire.Segment{ID: "seg-active", Ordinal: 2, Offset: 1000}
	physicalUID := "1001@0123456789abcdef0123456789abcdef#0"
	src := proto.Item{
		ID:   "2002@fedcba9876543210fedcba9876543210#turn_duration",
		Seq:  2002,
		TS:   time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Role: "system", Kind: "turn_duration",
		TurnDuration: &proto.TurnDuration{
			DurationMS: 0,
			Source:     "agy_turn_end",
			ParentUUID: "2002@fedcba9876543210fedcba9876543210",
			UserItemID: physicalUID,
		},
	}

	got, ok, err := Project(seg, src, "node-box", "logical-conversation", "history-2")
	if err != nil || !ok {
		t.Fatalf("Project: ok=%v err=%v", ok, err)
	}
	wantUID := seg.ItemID(physicalUID)
	if got.TurnDuration == nil {
		t.Fatal("projected item lost its TurnDuration")
	}
	if got.TurnDuration.UserItemID != wantUID {
		t.Fatalf("TurnDuration.UserItemID = %q, want projected %q", got.TurnDuration.UserItemID, wantUID)
	}
	// Project copies reference-bearing pointers: the source runtime item must
	// stay untouched and the projected duration must not alias it.
	if src.TurnDuration.UserItemID != physicalUID {
		t.Fatalf("source TurnDuration mutated to %q", src.TurnDuration.UserItemID)
	}
	if got.TurnDuration == src.TurnDuration {
		t.Fatal("Project shared the TurnDuration pointer with the source item")
	}
	if got.TurnDuration.Source != "agy_turn_end" || got.TurnDuration.ParentUUID != "2002@fedcba9876543210fedcba9876543210" {
		t.Fatalf("unrelated TurnDuration fields changed: %+v", got.TurnDuration)
	}

	// Ordinal 1 (and an empty ordinal) keeps physical item identity.
	first := logwire.Segment{ID: "seg-first", Ordinal: 1}
	gotFirst, ok, err := Project(first, src, "node-box", "conversation", "history-1")
	if err != nil || !ok {
		t.Fatalf("ordinal-1 Project: ok=%v err=%v", ok, err)
	}
	if gotFirst.TurnDuration.UserItemID != physicalUID {
		t.Fatalf("ordinal-1 UserItemID = %q, want physical %q", gotFirst.TurnDuration.UserItemID, physicalUID)
	}
}

func TestSegmentProjectionRewritesTaskNoteToolUseID(t *testing.T) {
	seg := logwire.Segment{ID: "seg-active", Ordinal: 2, Offset: 1000}
	exitCode := 0
	src := proto.Item{
		ID:   "line12#0",
		Seq:  12,
		Role: "system",
		Kind: proto.KindNotice,
		Task: &proto.TaskNote{
			Kind:      "shell",
			Status:    "completed",
			Title:     "background check",
			TaskID:    "task_1",
			ToolUseID: "toolu_bg1",
			ExitCode:  &exitCode,
			Detail:    "all good",
		},
	}

	got, ok, err := Project(seg, src, "node-box", "logical-conversation", "history-2")
	if err != nil || !ok {
		t.Fatalf("Project: ok=%v err=%v", ok, err)
	}
	wantToolUseID := seg.ItemID("toolu_bg1")
	if got.Task == nil {
		t.Fatal("projected item lost its Task")
	}
	if got.Task.ToolUseID != wantToolUseID {
		t.Fatalf("Task.ToolUseID = %q, want projected %q", got.Task.ToolUseID, wantToolUseID)
	}
	if src.Task.ToolUseID != "toolu_bg1" {
		t.Fatalf("source Task.ToolUseID mutated to %q", src.Task.ToolUseID)
	}
	if got.Task == src.Task {
		t.Fatal("Project shared the Task pointer with the source item")
	}
	if got.Task.ExitCode == nil || *got.Task.ExitCode != 0 || got.Task.ExitCode == src.Task.ExitCode {
		t.Fatalf("Project did not copy Task.ExitCode independently: %+v", got.Task.ExitCode)
	}
	if got.Task.TaskID != "task_1" || got.Task.Status != "completed" || got.Task.Title != "background check" {
		t.Fatalf("unrelated Task fields changed: %+v", got.Task)
	}

	// Task without ToolUseID still clones the Task pointer without inventing an ID.
	noToolSrc := proto.Item{
		ID:   "line13#0",
		Seq:  13,
		Role: "system",
		Kind: proto.KindNotice,
		Task: &proto.TaskNote{Kind: "monitor", Status: "event", Title: "watch", TaskID: "mon_1"},
	}
	gotNoTool, ok, err := Project(seg, noToolSrc, "node-box", "logical-conversation", "history-2")
	if err != nil || !ok || gotNoTool.Task == nil || gotNoTool.Task == noToolSrc.Task || gotNoTool.Task.ToolUseID != "" {
		t.Fatalf("Project without ToolUseID: %+v (ok=%v err=%v)", gotNoTool.Task, ok, err)
	}

	// Ordinal 1 keeps physical ToolUseID while still avoiding pointer aliasing.
	first := logwire.Segment{ID: "seg-first", Ordinal: 1}
	gotFirst, ok, err := Project(first, src, "node-box", "conversation", "history-1")
	if err != nil || !ok {
		t.Fatalf("ordinal-1 Project: ok=%v err=%v", ok, err)
	}
	if gotFirst.Task.ToolUseID != "toolu_bg1" {
		t.Fatalf("ordinal-1 Task.ToolUseID = %q, want physical %q", gotFirst.Task.ToolUseID, "toolu_bg1")
	}
	if gotFirst.Task == src.Task {
		t.Fatal("ordinal-1 Project shared the Task pointer with the source item")
	}
}

func TestProjectedFoldGolden(t *testing.T) {
	const raw = `{"id":"f","seq":1,"role":"assistant","kind":"fold","fold":{"items":2,"tools":1,"thoughts":1,"errors":0,"tool_names":[],"until":"0001-01-01T00:00:00Z","through_seq":2,"through_id":"r","latest_thinking":{"id":"hidden","seq":3,"role":"assistant","kind":"thinking"},"changes":null,"tool_views":[{"item_id":"r","tool_use_id":"t","tool":"read","view":{"sections":null,"fallback":"ok"}}]}}`
	const want = `{"id":"segment:b:f","seq":11,"role":"assistant","kind":"fold","fold":{"items":2,"tools":1,"thoughts":1,"errors":0,"tool_names":[],"until":"0001-01-01T00:00:00Z","through_seq":12,"through_id":"segment:b:r","changes":null,"tool_views":[{"item_id":"segment:b:r","tool_use_id":"segment:b:t","tool":"read","view":{"sections":null,"fallback":"ok"}}]}}`
	var it proto.Item
	if err := json.Unmarshal([]byte(raw), &it); err != nil {
		t.Fatal(err)
	}
	end := 2
	s := logwire.Segment{ID: "b", Ordinal: 2, Offset: 10, FrozenEnd: &end}
	out, ok, err := Project(s, it, "root", "chat", "h")
	if !ok || err != nil {
		t.Fatalf("project fold: %v %v", ok, err)
	}
	if got, err := json.Marshal(out); err != nil || string(got) != want {
		t.Fatalf("projected %s, err %v", got, err)
	}
	out.Fold.ToolViews[0].View.Fallback = "changed"
	if got, err := json.Marshal(it); err != nil || string(got) != raw {
		t.Fatalf("changed original fold: %s, err %v", got, err)
	}
}
