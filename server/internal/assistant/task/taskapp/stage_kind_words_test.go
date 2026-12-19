package taskapp_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
)

// The kind reads evidence first, then what the work is asked to deliver, never a word that only names what is read,
// tried or shipped (#11590).
func TestTaskStageKind(t *testing.T) {
	for _, tc := range []struct {
		name     string
		readonly bool
		goal     string
		criteria []string
		changed  bool
		want     string
	}{
		// What a code task asks for
		{"fix in the goal", false, "Fix the login crash", []string{"The crash no longer happens"}, false, "code"},
		{"Chinese fix with tests", false, "", []string{"修复登录错误，全部测试通过"}, false, "code"},
		{"a title that says fix", false, "修登录崩溃", nil, false, "code"},
		{"research, then implement", false, "", []string{"Research the bug and implement a fix"}, false, "code"},
		{"fix, then verify", false, "", []string{"Fix the crash, then verify it on a device"}, false, "code"},
		{"merge request delivery", false, "", []string{"MR merged and deployed"}, false, "code"},
		{"merged into main", false, "", []string{"合入 main 并部署上线"}, false, "code"},
		{"open a PR", false, "", []string{"相关检查通过，开 PR 关联该 issue（只开 PR，不合并）"}, false, "code"},
		{"CI", false, "", []string{"远端 CI 全过"}, false, "code"},
		{"Japanese implementation", false, "", []string{"新しい API を実装する"}, false, "code"},
		{"a change seen outranks read-only", true, "Research report", nil, true, "code"},

		// What a non-code task asks for
		{"nothing asked", false, "", nil, false, "general"},
		{"read-only", true, "Fix the login crash", []string{"PR merged"}, false, "general"},
		{"research", false, "", []string{"Publish the research report"}, false, "general"},
		{"Chinese research", false, "", []string{"调研并给出方案"}, false, "general"},
		{"no kind of work named", false, "", []string{"Everything works"}, false, "general"},
		{"doc review", false, "", []string{"Doc review complete"}, false, "general"},
		{"shipping words alone", false, "", []string{"合并、部署、上线"}, false, "general"},
		{"release alone", false, "", []string{"Release shipped"}, false, "general"},
		{"deploy to verify", false, "", []string{"部署到测试环境并验证"}, false, "general"},
		{"test with real data", false, "", []string{"Test the rule with real data"}, false, "general"},
		{"cite the code", false, "", []string{"结论附代码出处"}, false, "general"},
		{"cite the code, English", false, "", []string{"Cite the code for each finding"}, false, "general"},
		{"verify the fix", false, "", []string{"Verify the fix works on staging"}, false, "general"},
		{"list what needs fixing", false, "", []string{"列出需要修复的地方"}, false, "general"},
		{"don't change the code", false, "", []string{"Do not change the code; report what you find"}, false, "general"},
		{"不改代码", false, "", []string{"不改代码，只出报告"}, false, "general"},
		{"a person named Mr", false, "Call Mr Lee about the boiler", nil, false, "general"},
		{"edit a document", false, "修改文档里的日期", nil, false, "general"},
		{"Japanese research", false, "", []string{"仕様を調査して報告する"}, false, "general"},
		{"whether", false, "", []string{"Decide whether to fix it"}, false, "general"},
		// A verification whose third criterion says what to do if the check turns something up: the conditional
		// sentence and its "otherwise leave the code alone" ask for nothing (the reported case, in other words).
		{"verification with a conditional fix", false, "用真实数据验证规则的判定结果", []string{
			"权限生效，能读到真实数据",
			"在测试环境用真实数据验证判定结果，结论写进文档",
			"若验证中发现判定口径或代码问题：修好、补单测、远端 CI 全过并推送，重新部署测试环境再验证；没问题则不改代码",
		}, false, "general"},
		{"English conditional", false, "Check the new rule against real data", []string{
			"If the check finds a bug, fix it, add unit tests and redeploy. Otherwise leave the code alone.",
		}, false, "general"},
		{"when-clause", false, "", []string{"When the check fails, open a PR with the fix"}, false, "general"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := taskapp.TaskStageKind(tc.readonly, tc.goal, tc.criteria, tc.changed); got != tc.want {
				t.Fatalf("kind = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestTaskStageChangeSeen(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply string
		want  bool
	}{
		{"commit artifact", "<closeout status=\"done\">\nartifact: commit 1a2b3c4\n</closeout>", true},
		{"branch artifact", "<closeout status=\"done\">\nartifact: branch fix/login\n</closeout>", true},
		{"doc artifact", "<closeout status=\"done\">\nartifact: doc https://example.com/report\n</closeout>", false},
		{"held at a PR", "交付：停在 PR；卡点：等评审；谁来解：维护者", false},
		{"merged, not live", "交付：已合未上线；卡点：等部署；谁来解：用户", false},
		{"nothing to ship", "交付：不涉及上线；卡点：无；谁来解：无", false},
		{"plain progress", "Still reading the code.", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := taskapp.ChangeSeen(tc.reply); got != tc.want {
				t.Fatalf("ChangeSeen = %v, want %v", got, tc.want)
			}
		})
	}
}
