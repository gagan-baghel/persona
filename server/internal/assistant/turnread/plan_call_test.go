package turnread

import (
	"encoding/json"
	"testing"
	"time"

	approvalops "github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestNonFinalApprovalResultsNeverFinishPermissionCall(t *testing.T) {
	at := time.Now()
	input := json.RawMessage(`{"command":"printf example"}`)
	for _, msg := range []string{
		"PreToolUse:Bash hook error: " + approvalops.WaitingText + " The command was not executed.",
		"PreToolUse:Bash hook error: " + approvalops.ClarifyingText,
	} {
		items := []proto.Item{
			{ID: "call#0", Seq: 10, TS: at.Add(-time.Millisecond), Role: "assistant", Kind: proto.KindToolUse,
				ToolName: "Bash", ToolUseID: "bash-call", ToolInput: input},
			{ID: "result#0", Seq: 11, TS: at.Add(time.Second), Role: "user", Kind: proto.KindToolResult,
				ToolUseID: "bash-call", IsError: true, Text: msg},
			{ID: "text#0", Seq: 12, TS: at.Add(2 * time.Second), Role: "assistant", Kind: proto.KindText,
				Text: "Please confirm the pending card."},
		}
		if PlanCallFinished(proto.Interaction{Kind: proto.IxPermission, OutwardWrite: true, ToolName: "Bash", ToolUseID: "bash-call", ToolInput: input, CreatedAt: at}, items) {
			t.Fatalf("non-final result finished call with ToolUseID: %q", msg)
		}
		if PlanCallFinished(proto.Interaction{Kind: proto.IxPermission, OutwardWrite: true, ToolName: "Bash", ToolInput: input, CreatedAt: at}, items) {
			t.Fatalf("non-final result finished call matched by ToolInput: %q", msg)
		}
		// checkPlanInteraction concatenates pages newest first: newer-page assistant text must not win before the older
		// page's non-final WaitingText / ClarifyingText result is inspected (#12918).
		newestFirst := []proto.Item{
			items[2],
			items[0],
			items[1],
		}
		if PlanCallFinished(proto.Interaction{Kind: proto.IxPermission, OutwardWrite: true, ToolName: "Bash", ToolInput: input, CreatedAt: at}, newestFirst) {
			t.Fatalf("newest-page-first assistant text bypassed older non-final result: %q", msg)
		}
	}
	// Genuine terminal command output that merely quotes WaitingText (for example grep over approval.go) still reconciles.
	grepItems := []proto.Item{
		{ID: "call#0", Seq: 10, TS: at.Add(-time.Millisecond), Role: "assistant", Kind: proto.KindToolUse,
			ToolName: "Bash", ToolUseID: "bash-call", ToolInput: input},
		{ID: "result#0", Seq: 11, TS: at.Add(time.Second), Role: "user", Kind: proto.KindToolResult,
			ToolUseID: "bash-call", Text: `server/internal/approval/approval.go:51:const WaitingText = "` + approvalops.WaitingText + `"`},
	}
	if !PlanCallFinished(proto.Interaction{Kind: proto.IxPermission, OutwardWrite: true, ToolName: "Bash", ToolUseID: "bash-call", ToolInput: input, CreatedAt: at}, grepItems) {
		t.Fatal("ordinary stdout quoting WaitingText was misclassified as a non-final hook release")
	}
}

// planItems is a plan's call and its result around at (a copy of the assistant root's fleet_cards_test.go fixture,
// which its fleet tests still use).
func planItems(at time.Time) []proto.Item {
	return []proto.Item{
		{ID: "call#0", Seq: 10, TS: at.Add(-time.Millisecond), Role: "assistant", Kind: proto.KindToolUse,
			ToolName: "ExitPlanMode", ToolUseID: "plan-call"},
		{ID: "result#0", Seq: 11, TS: at.Add(time.Second), Role: "user", Kind: proto.KindToolResult,
			ToolUseID: "plan-call", Text: "The plan was answered in the terminal."},
	}
}

func TestPlanCallFinishedRequiresTheMatchingToolResult(t *testing.T) {
	at := time.Now()
	ix := proto.Interaction{CreatedAt: at}
	valid := planItems(at)
	for _, tc := range []struct {
		name  string
		items []proto.Item
		id    string
		want  bool
	}{
		{"id omitted by PermissionRequest", valid, "", true},
		{"exact tool id", valid, "plan-call", true},
		{"wrong tool id", valid, "other-call", false},
		{"still waiting, even if working", valid[:1], "", false},
		{"model says approved, not a result", []proto.Item{valid[0], {Role: "assistant", Kind: proto.KindText, Text: "User approved."}}, "", false},
		{"human says approved, not a result", []proto.Item{valid[0], {Role: "user", Kind: proto.KindText, Text: "Approved."}}, "", false},
		{"another tool finished", []proto.Item{valid[0], {Role: "user", Kind: proto.KindToolResult, ToolUseID: "bash", TS: at.Add(time.Second)}}, "", false},
		{"old plan", planItems(at.Add(-time.Minute)), "", false},
		{"plan created later", planItems(at.Add(time.Minute)), "", false},
		{"two candidate calls", append(append([]proto.Item{}, valid...), proto.Item{Role: "assistant", Kind: proto.KindToolUse,
			ToolName: "ExitPlanMode", ToolUseID: "other-plan", TS: at.Add(-2 * time.Millisecond)}), "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ix.ToolUseID = tc.id
			if got := PlanCallFinished(ix, tc.items); got != tc.want {
				t.Fatalf("finished = %v, want %v", got, tc.want)
			}
		})
	}
	for _, mutate := range []func([]proto.Item){
		func(x []proto.Item) { x[0].TS = time.Time{} },
		func(x []proto.Item) { x[1].TS = time.Time{} },
		func(x []proto.Item) { x[1].TS = at.Add(-time.Second) },
		func(x []proto.Item) { x[1].Role = "assistant" },
	} {
		x := planItems(at)
		mutate(x)
		if PlanCallFinished(proto.Interaction{CreatedAt: at}, x) {
			t.Fatal("missing or earlier completion cannot answer a pending plan")
		}
	}
	valid[1].IsError = true
	if !PlanCallFinished(proto.Interaction{CreatedAt: at}, valid) {
		t.Fatal("an ended, rejected call must not leave an approval card")
	}
}
