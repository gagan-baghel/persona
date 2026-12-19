package views

import (
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestExtractTurnPayloadSkipsTaskPlanAndNonOwnerDecisionCards(t *testing.T) {
	turn := []proto.Item{
		{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Start work"},
		{ID: "tp#0", Seq: 2, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "c1", ToolName: "mcp__persona__task_plan"},
		{ID: "tpr#0", Seq: 3, Role: "user", Kind: proto.KindToolResult, ToolUseID: "c1",
			Text: "Queued 1 task(s) for dispatch without asking.\nTo-do links:\n- [Review the export](https://hub.example.com/todos/todo_example)"},
		{ID: "au#0", Seq: 4, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "c2", ToolName: "mcp__persona__ask_user"},
		{ID: "aur#0", Seq: 5, Role: "user", Kind: proto.KindToolResult, ToolUseID: "c2", Text: "The designated supervisor answered as the assistant:\n- Branch → main\n"},
		{ID: "a1#0", Seq: 6, Role: "assistant", Kind: proto.KindText, Text: "Dispatched."},
	}
	_, _, card := extractTurnPayload(turn)
	if card != "" {
		t.Fatalf("expected empty card summary for task_plan and supervisor-answered ask_user, got %q", card)
	}

	ownerTurn := []proto.Item{
		{ID: "u2#0", Seq: 7, Role: "user", Kind: proto.KindText, Text: "Confirm target"},
		{ID: "au2#0", Seq: 8, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "c3", ToolName: "mcp__persona__persona_call",
			ToolInput: []byte(`{"name":"ask_user","arguments":{}}`)},
		{ID: "aur2#0", Seq: 9, Role: "user", Kind: proto.KindToolResult, ToolUseID: "c3", Text: "The user answered:\n- Target → Production\n"},
		{ID: "a2#0", Seq: 10, Role: "assistant", Kind: proto.KindText, Text: "Proceeding with Production."},
	}
	_, _, ownerCard := extractTurnPayload(ownerTurn)
	if !strings.Contains(ownerCard, "ask_user: The user answered:") {
		t.Fatalf("expected owner-answered ask_user card summary, got %q", ownerCard)
	}
}

func TestTimelineImportanceOmittedMarksTreatedAsEmpty(t *testing.T) {
	ctx := t.Context()

	// Direct parsers: omitted "marks" must parse cleanly as empty marks, not invalid JSON.
	marks, reason, err := parseTimelineSingleResponse(`{}`)
	if err != nil {
		t.Fatalf("parseTimelineSingleResponse({}): %v", err)
	}
	if len(marks) != 0 || reason != "" {
		t.Fatalf("parseTimelineSingleResponse({}) = (%v, %q), want empty", marks, reason)
	}

	known := map[proto.UserInputItemID]bool{"t1": true, "t2": true}
	parsed, err := parseTimelineBatchResponse(`{"results":[{"id":"t1"},{"id":"t2","marks":["decision"],"reason":"Locked scope"}]}`, known)
	if err != nil {
		t.Fatalf("parseTimelineBatchResponse omitted marks: %v", err)
	}
	if len(parsed) != 2 {
		t.Fatalf("parsed batch entries = %d, want 2", len(parsed))
	}
	if len(filterModelImportanceMarks(parsed["t1"].Marks)) != 0 {
		t.Fatalf("t1 marks = %v, want empty", parsed["t1"].Marks)
	}
	if !slices.Equal(filterModelImportanceMarks(parsed["t2"].Marks), []string{proto.MarkDecision}) {
		t.Fatalf("t2 marks = %v, want [decision]", parsed["t2"].Marks)
	}

	// Production single & batch judges: omitted "marks" returns empty marks and caches both batch rows.
	f := newFakeHub().withMachine()
	s := newComponent(t, f, nil)
	s.timelineImportanceChat = &stubTimelineChatModel{
		fn: func(_ int, req ai.Request) (ai.Reply, error) {
			if strings.Contains(req.Messages[0].Content, `"turns":[`) {
				return ai.Reply{Text: `{"results":[{"id":"t1"},{"id":"t2","marks":["decision"],"reason":"Locked scope"}]}`}, nil
			}
			return ai.Reply{Text: `{}`}, nil
		},
	}

	turns := []timelineTurnMaterial{
		{item: "t1", seq: 1, ask: "ok", answer: "continuing", hash: "h1"},
		{item: "t2", seq: 3, ask: "Lock Postgres only.", answer: "Locked.", hash: "h2"},
	}
	sMarks, sReason, err := s.judgeTimelineTurnSingle(ctx, turns[0], nil)
	if err != nil {
		t.Fatalf("judgeTimelineTurnSingle omitted marks: %v", err)
	}
	if len(sMarks) != 0 || sReason != "" {
		t.Fatalf("judgeTimelineTurnSingle omitted marks = (%v, %q), want empty", sMarks, sReason)
	}

	rows, err := s.judgeTimelineTurnsBatch(ctx, wireids.MachineID("m"), wireids.SessionID("s"), "hist", "fp", turns, []int{0, 1}, nil)
	if err != nil {
		t.Fatalf("judgeTimelineTurnsBatch omitted marks: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("judgeTimelineTurnsBatch rows = %d, want 2", len(rows))
	}
	if rows[0].ItemID != "t1" || len(rows[0].Marks) != 0 || rows[0].Reason != "" {
		t.Fatalf("rows[0] = %+v, want t1 with empty marks/reason", rows[0])
	}
	if rows[1].ItemID != "t2" || !slices.Equal(rows[1].Marks, []string{proto.MarkDecision}) {
		t.Fatalf("rows[1] = %+v, want t2 with [decision]", rows[1])
	}
}
