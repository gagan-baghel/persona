package acceptlanding

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func guardFacts(mod func(*ReviewFacts)) ReviewFacts {
	f := ReviewFacts{
		taskID: "t1", goal: "可合入上游", clip: clipRunes,
		prURLPattern:    func(s string) bool { return strings.Contains(s, "/pull/") },
		otherReviewLink: func(s string) bool { return false },
		checks:          []assistantwire.ReviewCheck{{Criterion: "c", Met: true}},
	}
	if mod != nil {
		mod(&f)
	}
	return f
}

func TestG1GoalLandingGuard(t *testing.T) {
	if err := G1Refusal(guardFacts(nil), false); err != nil {
		t.Fatalf("disabled guard must pass: %v", err)
	}
	if err := G1Refusal(guardFacts(nil), true); err == nil || !strings.Contains(err.Error(), "goal landing not evidenced") {
		t.Fatalf("merge goal without PR must refuse: %v", err)
	}
	// PR evidence passes.
	withPR := guardFacts(func(f *ReviewFacts) { f.taskPRURL = "https://github.com/o/r/pull/1" })
	if err := G1Refusal(withPR, true); err != nil {
		t.Fatalf("PR evidence must pass: %v", err)
	}
	// A linked follow-up is the prescribed landing remedy and passes G1.
	withFollow := guardFacts(func(f *ReviewFacts) { f.followUpTodoID, f.deferredScope = "todo2", "push PR" })
	if err := G1Refusal(withFollow, true); err != nil {
		t.Fatalf("linked follow-up must pass: %v", err)
	}
	// A research goal does not demand landing.
	research := guardFacts(func(f *ReviewFacts) { f.goal = "调研崩溃原因并写报告" })
	if err := G1Refusal(research, true); err != nil {
		t.Fatalf("research goal must not demand landing: %v", err)
	}
}

// An explicit landed or verified mode demands landing only from a task that shows code (#36757); the goal's own
// landing words still do.
func TestG1ModeDemandNeedsCode(t *testing.T) {
	for _, tc := range []struct {
		goal         string
		code, refuse bool
	}{
		{goal: "Retire the standby instance", code: false, refuse: false},
		{goal: "Retire the standby instance", code: true, refuse: true},
		{goal: "可合入上游", code: false, refuse: true},
	} {
		f := guardFacts(func(f *ReviewFacts) { f.goal, f.completionMode = tc.goal, assistantwire.CompletionModeLanded })
		err := G1Refusal(f.Code(func() bool { return tc.code }), true)
		if refused := err != nil && strings.Contains(err.Error(), "goal landing not evidenced"); refused != tc.refuse {
			t.Errorf("goal %q, code %v: refused %v (%v), want %v", tc.goal, tc.code, refused, err, tc.refuse)
		}
	}
}

func TestG2UnlandedFollowupGuard(t *testing.T) {
	f := guardFacts(func(x *ReviewFacts) {
		x.goal = "修复登录 bug"
		x.note = "已在本地提交"
	})
	if err := G2Refusal(f, false); err != nil {
		t.Fatalf("disabled guard must pass: %v", err)
	}
	if err := G2Refusal(f, true); err == nil || !strings.Contains(err.Error(), "unlanded delivery needs a follow-up") {
		t.Fatalf("local commit without follow-up must refuse: %v", err)
	}
	withFollow := f
	withFollow.followUpTodoID, withFollow.deferredScope = "todo2", "push and open PR"
	if err := G2Refusal(withFollow, true); err != nil {
		t.Fatalf("linked follow-up must pass: %v", err)
	}
	withPR := f
	withPR.taskPRURL = "https://github.com/o/r/pull/2"
	if err := G2Refusal(withPR, true); err != nil {
		t.Fatalf("PR evidence must pass: %v", err)
	}
	// Pure research/report goal is exempt.
	research := guardFacts(func(x *ReviewFacts) { x.goal = "调研并写报告"; x.note = "report ready" })
	if err := G2Refusal(research, true); err != nil {
		t.Fatalf("research report must be exempt: %v", err)
	}
}

func TestG3StructuredHandoffGuard(t *testing.T) {
	f := guardFacts(func(x *ReviewFacts) { x.goal = ""; x.note = "PR、Issue、CI 由主对话收口" })
	if err := G3Refusal(f, false); err != nil {
		t.Fatalf("disabled guard must pass: %v", err)
	}
	if err := G3Refusal(f, true); err == nil || !strings.Contains(err.Error(), "cross-conversation handoff is only a chat statement") {
		t.Fatalf("chat-only handoff must refuse: %v", err)
	}
	// Linked follow-up passes.
	withFollow := f
	withFollow.followUpTodoID, withFollow.deferredScope = "todo2", "close PR in main"
	if err := G3Refusal(withFollow, true); err != nil {
		t.Fatalf("linked follow-up must pass: %v", err)
	}
	// A successful agent_transfer tool call in the turn is structural.
	withTransfer := f
	withTransfer.turnItems = []proto.Item{
		{Kind: proto.KindToolUse, ToolName: "agent_transfer", ToolUseID: "c1"},
		{Kind: proto.KindToolResult, ToolUseID: "c1"},
	}
	if err := G3Refusal(withTransfer, true); err != nil {
		t.Fatalf("agent_transfer must be structural: %v", err)
	}
	// Ordinary text without a handoff phrase passes.
	plain := guardFacts(func(x *ReviewFacts) { x.goal = ""; x.note = "all checks green" })
	if err := G3Refusal(plain, true); err != nil {
		t.Fatalf("non-handoff review must pass: %v", err)
	}
}
