package prompts

// AssistantPinnedSkill is one Persona shared skill the owner pinned: its name and the summary the Node read from its
// SKILL.md (assistantskills.PinnedSection). The central-name freeze for prompts/assistant.go asks new top-level
// declarations to live in their own assistant_<topic>.go file.
type AssistantPinnedSkill struct{ Name, Summary string }

// RenderPinnedSharedSkills renders one bounded section from sanitized metadata. The caller measures these exact
// bytes and skips the section when there are no summaries to include.
func RenderPinnedSharedSkills(language string, skills []AssistantPinnedSkill) string {
	return render("assistant/pinned_shared_skills", struct {
		Language string
		Skills   []AssistantPinnedSkill
	}{language, skills})
}
