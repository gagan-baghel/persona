package prompts

// RoleStagePrompt is what a multi-role pipeline's stage sends to the agent already working the task: the stage, its
// role and the contract its receipt must satisfy (assistantwire.RolePipelineStageContract).
type RoleStagePrompt struct {
	Language                                string
	Index, Total                            int
	Role, Kind                              string
	Turn, Title, Notes, Previous, Reference string
	ReadOnly                                bool
	Prompt                                  string
	Rework                                  bool
	Round                                   int
	Findings, Head                          string
	Commit, Artifact                        bool
	Verdict                                 bool
}

func RenderRoleStage(p RoleStagePrompt) string { return render("assistant/role_stage", p) }

// RoleHotSwapPrompt is the in-task handoff message when a stage's role changes without a new session: the compact
// handoff of what the previous role concluded, with the workspace and permission ceiling kept.
type RoleHotSwapPrompt struct {
	Language         string
	Index, Total     int
	FromRole, ToRole string
	Summary          string
	Findings         string
	Reason           string
	Prompt           string
}

func RenderRoleHotSwap(p RoleHotSwapPrompt) string { return render("assistant/role_hot_swap", p) }

// RoleVerifySeatPrompt is one seat's prompt in a parallel verification stage: its @role and the exact locked commit.
type RoleVerifySeatPrompt struct {
	Language     string
	Index, Total int
	Role, Kind   string
	Head, Prompt string
}

func RenderRoleVerifySeat(p RoleVerifySeatPrompt) string {
	return render("assistant/role_verify_seat", p)
}
