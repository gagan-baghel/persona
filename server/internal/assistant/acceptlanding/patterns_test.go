package acceptlanding

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestGoalDemandRules(t *testing.T) {
	for _, tc := range []struct {
		name string
		goal string
		mode assistantwire.CompletionMode
		want bool
	}{
		{"english merge upstream", "Get the fix merged upstream", "", true},
		{"open a PR", "Open a pull request for the feature", "", true},
		{"chinese merge upstream", "把修复合入上游 main", "", true},
		{"chinese PR", "提交一个 PR 并等 CI", "", true},
		{"chinese mergeable", "可合入上游", "", true},
		{"japanese merge", "修正をプルリクエストでマージする", "", true},
		{"deploy goal", "Deploy the service to production", "", true},
		{"chinese deploy", "上线发布到生产环境", "", true},
		{"landed mode", "anything", assistantwire.CompletionModeLanded, true},
		{"verified mode", "anything", assistantwire.CompletionModeVerified, true},
		{"draft mode goal", "Write a design draft", assistantwire.CompletionModeDraft, false},
		{"research goal", "Investigate the crash and write a report", "", false},
		{"local only goal english", "Commit locally only, do not push or open a PR", "", false},
		{"local only goal chinese", "只本地 commit，不 push、不建 PR", "", false},
		{"local only clause but positive goal", "Make it mergeable upstream; only local commit for now", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, phrase := GoalDemand(tc.goal, tc.mode)
			if got != tc.want {
				t.Fatalf("GoalDemand(%q, %q) = %v (%q), want %v", tc.goal, tc.mode, got, phrase, tc.want)
			}
		})
	}
}

func TestLocalOnlyAndProposalSignals(t *testing.T) {
	if sig := LocalOnlySignal("", "I committed locally on a feature branch", ""); sig == "" {
		t.Fatal("english local commit must be detected")
	}
	if sig := LocalOnlySignal("", "", "已在本地提交，尚未推送"); sig == "" {
		t.Fatal("chinese local commit must be detected")
	}
	if ok, _ := ProposalSignal("调研崩溃原因并写报告", "here is the proposal report", "", "", false); ok {
		t.Fatal("research-only report must be exempt from G2")
	}
	if ok, _ := ProposalSignal("修复登录 bug 并实现重试", "draft proposal only", "", "", false); !ok {
		t.Fatal("code goal with proposal delivery must be flagged")
	}
}

func TestHandoffPhrase(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
		want bool
	}{
		{"incident chinese", "PR、Issue、CI 由主对话收口", true},
		{"chinese handoff sentence", "剩余的合并和发布交给主对话跟进", true},
		{"chinese to other chat", "我把收尾转给另一个对话处理", true},
		{"english handoff", "The PR and CI will be handled by the main conversation", true},
		{"english handed off", "PR merge and release are handed off to another conversation", true},
		{"japanese", "PR と CI はメイン会話に引き継いで対応します", true},
		{"ordinary chat mention", "我在主对话里看到了这个需求", false},
		{"no handoff verb", "PR is open and CI is green", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := HandoffPhrase(tc.text) != ""; got != tc.want {
				t.Fatalf("HandoffPhrase(%q) matched=%v, want %v", tc.text, got, tc.want)
			}
		})
	}
}

func TestTurnHasStructuredHandoff(t *testing.T) {
	transferOK := []proto.Item{
		{Kind: proto.KindToolUse, ToolName: "agent_transfer", ToolUseID: "c1", ToolInput: json.RawMessage(`{"supervisor":"conv-main"}`)},
		{Kind: proto.KindToolResult, ToolUseID: "c1"},
	}
	if !TurnHasStructuredHandoff(transferOK) {
		t.Fatal("successful agent_transfer must count as structured handoff")
	}
	transferFailed := []proto.Item{
		{Kind: proto.KindToolUse, ToolName: "agent_transfer", ToolUseID: "c1"},
		{Kind: proto.KindToolResult, ToolUseID: "c1", IsError: true},
	}
	if TurnHasStructuredHandoff(transferFailed) {
		t.Fatal("failed agent_transfer must not count")
	}
	move := []proto.Item{
		{Kind: proto.KindToolUse, ToolName: "todo_update", ToolUseID: "c2", ToolInput: json.RawMessage(`{"transfer_supervision":true,"direction_id":""}`)},
		{Kind: proto.KindToolResult, ToolUseID: "c2"},
	}
	if !TurnHasStructuredHandoff(move) {
		t.Fatal("todo_update transfer_supervision must count")
	}
	handoffSend := []proto.Item{
		{Kind: proto.KindToolUse, ToolName: "agent_send", ToolUseID: "c3", ToolInput: json.RawMessage(`{"handoff":{"todo_id":"t1","receiving_todo_id":"t2"}}`)},
		{Kind: proto.KindToolResult, ToolUseID: "c3"},
	}
	if !TurnHasStructuredHandoff(handoffSend) {
		t.Fatal("agent_send handoff must count")
	}
	plainSend := []proto.Item{
		{Kind: proto.KindToolUse, ToolName: "agent_send", ToolUseID: "c4", ToolInput: json.RawMessage(`{"text":"hello"}`)},
		{Kind: proto.KindToolResult, ToolUseID: "c4"},
	}
	if TurnHasStructuredHandoff(plainSend) {
		t.Fatal("plain agent_send must not count as handoff")
	}
}
