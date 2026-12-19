package parkwaitguard

import (
	"strings"
	"testing"
)

// TestAgentSupervisorWaitRefusal covers the F2 shape: an Agent self-parks on a
// prose condition whose next step is a supervisor's internal collaboration
// (merge / approval / ruling), masquerading as an external wait.
func TestAgentSupervisorWaitRefusal(t *testing.T) {
	blocked := []struct {
		name   string
		reason string
		target string
		wake   string
	}{
		{"zh supervisor merge", "等待主管合并 !1234，合入后核对版本并继续验收", "https://example.invalid/mr/1234", "merged"},
		{"en supervisor merge", "Waiting for the supervisor to merge the pull request", "PR 42", "merged"},
		{"zh supervisor approval", "代码已准备好，等待主管审批后推进", "task", "approved"},
		{"zh bare approval", "等待审批结果后再继续下一步", "", ""},
		{"en bare approval", "Waiting for approval before proceeding", "", ""},
		{"zh supervisor ruling", "方案有分歧，等主管裁定后再改", "", "ruling"},
		{"en supervisor decision", "Blocked on the supervisor decision between the two approaches", "", "decision"},
		{"zh lead signoff", "等待负责人拍板选型", "", ""},
	}
	for _, tc := range blocked {
		t.Run(tc.name, func(t *testing.T) {
			got := AgentSupervisorWaitRefusal(tc.reason, tc.target, tc.wake)
			if got == "" {
				t.Fatalf("AgentSupervisorWaitRefusal(%q) = empty, want actionable refusal", tc.reason)
			}
			if !strings.Contains(got, "report_to_supervisor") {
				t.Fatalf("refusal must guide the Agent to report_to_supervisor: %q", got)
			}
		})
	}
}

func TestAgentWaitAdmissionReusesSharedGate(t *testing.T) {
	// A classified supervisor action is refused through the shared Admission rule even when the
	// stamped evidence carries an observable binding (the F2 watch/PR shape).
	err := AgentWaitAdmission("等待主管合并 !1234，合入后核对版本", "mr 1234", "merged", true)
	if err == nil || !IsSupervisorWaitRefusal(err) || !strings.Contains(err.Error(), "report_to_supervisor") {
		t.Fatalf("supervisor action admission = %v, want typed report guidance", err)
	}
	// A genuine bound external condition passes the shared gate.
	if err := AgentWaitAdmission("Wait for the CI terminal state", "ci", "passed", true); err != nil {
		t.Fatalf("bound external wait must pass: %v", err)
	}
	// The shared gate still rejects an external actor with no observable object.
	if err := AgentWaitAdmission("wait until something happens", "", "", false); err == nil {
		t.Fatal("external wait without an object must be rejected by parkwatch.Admission")
	}
}

// TestAgentSupervisorWaitRefusalAllowsGenuineExternal waits keeps observable
// external systems as the actor; these must not be misrouted.
func TestAgentSupervisorWaitRefusalAllowsGenuineExternal(t *testing.T) {
	allowed := []struct {
		name   string
		reason string
		target string
		wake   string
	}{
		{"ci terminal", "等待 !1234 当前提交的 CI 终态，核对全部检查后回报", "MR 1234", "checks passed"},
		{"hive batch", "等 Hive 批处理任务跑完再继续", "Hive job 8821", "SUCCESS"},
		{"deploy rollout", "等待部署单构建和部署终态，完成后核对实例", "deploy 4379", "finished"},
		{"objective pr event", "Wait for the GitHub pull request to merge", "https://github.com/acme/widgets/pull/42", "merged"},
		{"pipeline success", "Wait until the deploy pipeline reports SUCCESS", "pipeline 9", "SUCCESS"},
		{"external ticket approval", "Waiting for the Jira ticket approval workflow to finish", "JIRA-7", "approved"},
		{"agent own merge", "I will merge the PR myself once CI is green", "PR 7", ""},
		{"empty", "", "", ""},
	}
	for _, tc := range allowed {
		t.Run(tc.name, func(t *testing.T) {
			if got := AgentSupervisorWaitRefusal(tc.reason, tc.target, tc.wake); got != "" {
				t.Fatalf("AgentSupervisorWaitRefusal(%q) = %q, want empty for a genuine external wait", tc.reason, got)
			}
		})
	}
}
