package nodeproto

// AssistantCapabilitySetup announces support for optional capability configuration on assistant.prepare.
const AssistantCapabilitySetup = "assistant_capability_setup"

const AssistantSettingsSkillDefault = "assistant_settings_skill_default"

func init() { Announced = append(Announced, AssistantCapabilitySetup, AssistantSettingsSkillDefault) }

// AssistantInstructionVariants carries the optional non-Claude instructions for assistant.prepare.
// The node selects a variant only after verifying the corresponding managed skills.
type AssistantInstructionVariants struct {
	Full      string `json:"full"`
	WorkGuide string `json:"work_guide,omitempty"`
	Views     string `json:"views,omitempty"`
}

// WorkGuideFeatures is the optional work_guide_features field of assistant.prepare. It describes the tool
// families available to the manager's Assistant. A manager that omits it gets the base guide.
type WorkGuideFeatures struct {
	TasksKernel   bool `json:"tasks_kernel"`
	PersonalTodos bool `json:"personal_todos"`
	TaskWorkspace bool `json:"task_workspace"`
}

// ExtensionGuideFile is one materialized extension instruction reference written under
// <cwd>/.claude/skills/persona-ext-guides/references/<FileName> and
// <cwd>/.agents/skills/persona-ext-guides/references/<FileName>.
type ExtensionGuideFile struct {
	FileName string `json:"file_name"`
	Content  string `json:"content"`
}

// ExtensionInstructionsIndex carries opt-in indexed extension instructions for assistant.prepare.
// Older nodes ignore this field and retain full inline instructions. New nodes switch to the
// indexed instruction variants only after writing every managed reference file safely.
type ExtensionInstructionsIndex struct {
	Guides       []ExtensionGuideFile         `json:"guides,omitempty"`
	ClaudeMD     string                       `json:"claude_md,omitempty"`
	WorkGuideMD  string                       `json:"work_guide_md,omitempty"`
	ViewsGuideMD string                       `json:"views_guide_md,omitempty"`
	NonClaude    AssistantInstructionVariants `json:"non_claude_instructions,omitzero"`
}
