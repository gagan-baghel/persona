package rolepipeline

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestFromTierProjectsTheLiveRoleAndItsDefaults(t *testing.T) {
	roles := map[string]assistantwire.ModelTier{
		"codeinsight": {Launcher: "isoline-claude", Runtime: "claude", DisplayName: "Code Insight"},
		"dev":         {Launcher: "isoline-claude", DisplayName: "Developer"},
		"qa":          {Launcher: "codex-run", Channel: "codex", DisplayName: "QA"},
		"review":      {Launcher: "claude", DisplayName: "Reviewer", PipelineContract: &assistantwire.RolePipelineStageContract{Verdict: true}},
		"writable":    {Launcher: "claude", DisplayName: "Writable", PipelineKind: assistantwire.RolePipelineStageKindDesign},
	}
	if got := Order(roles); !slices.Equal(got, []string{"codeinsight", "dev", "review", "qa", "writable"}) {
		t.Fatalf("order = %v", got)
	}
	arch := FromTier("codeinsight", roles["codeinsight"])
	if arch.Role != "@codeinsight" || arch.Name != "Code Insight" || arch.Kind != assistantwire.RolePipelineStageKindInvestigate ||
		!arch.ReadOnly || arch.Worktree || !arch.DefaultContract.Artifact || arch.Launcher != "isoline-claude" || arch.Runtime != "claude" {
		t.Fatalf("codeinsight = %+v", arch)
	}
	dev := FromTier("dev", roles["dev"])
	if dev.Kind != assistantwire.RolePipelineStageKindImplement || dev.ReadOnly || !dev.Worktree || !dev.DefaultContract.Commit {
		t.Fatalf("dev = %+v", dev)
	}
	qa := FromTier("qa", roles["qa"])
	if qa.Kind != assistantwire.RolePipelineStageKindVerify || !qa.ReadOnly || qa.Worktree || !qa.DefaultContract.Verdict ||
		qa.Launcher != "codex-run" || qa.Channel != "codex" {
		t.Fatalf("qa = %+v", qa)
	}
	review := FromTier("review", roles["review"])
	if review.Kind != assistantwire.RolePipelineStageKindReview || !review.ReadOnly || review.Worktree ||
		!review.DefaultContract.Verdict || review.DefaultContract.Commit {
		t.Fatalf("review with an explicit contract = %+v", review)
	}
	writable := FromTier("writable", roles["writable"])
	if writable.Kind != assistantwire.RolePipelineStageKindDesign || writable.ReadOnly || writable.Worktree || !writable.DefaultContract.Artifact {
		t.Fatalf("explicit design = %+v", writable)
	}
	if r := FromTier("reviewer", assistantwire.ModelTier{Launcher: "claude", Readonly: true, PipelineWorktree: assistantwire.OptionalBoolPtr(true)}); r.Worktree || r.Kind != assistantwire.RolePipelineStageKindInvestigate {
		t.Fatalf("read-only role = %+v", r)
	}
}

func TestContractForKindAndDefaultStages(t *testing.T) {
	if got := ContractForKind(assistantwire.RoleStageVerify); !got.Verdict || got.Commit {
		t.Fatalf("verify contract = %+v", got)
	}
	if got := ContractForKind(assistantwire.RoleStageReview); !got.Commit || !got.Verdict {
		t.Fatalf("review contract = %+v", got)
	}
	roles := []assistantwire.CollaborationRole{
		FromTier("codeinsight", assistantwire.ModelTier{Launcher: "claude"}),
		FromTier("dev", assistantwire.ModelTier{Launcher: "isoline-claude"}),
		FromTier("review", assistantwire.ModelTier{Launcher: "claude"}),
	}
	stages := DefaultStages(roles)
	if len(stages) != 3 || stages[0].Role != "@codeinsight" || stages[1].Role != "@dev" || stages[2].Role != "@review" {
		t.Fatalf("default stages = %+v", stages)
	}
	if stages[0].Launcher != "claude" || stages[1].Launcher != "isoline-claude" || !stages[0].ReadOnly || !stages[1].Worktree {
		t.Fatalf("default stages did not take the real launch = %+v", stages)
	}
}
