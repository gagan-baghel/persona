package prompts

// The Health space's two CLAUDE.md forms (#30113). They live here, not in assistant.go, whose top-level names are
// frozen (archguard TestCentralListsTakeNoNewName).

// Render is RenderAssistantHealthClaudeMD(d): the full form, as nodes without the persona-views skill use it.
func (d AssistantHealthClaudeMD) Render() string { return RenderAssistantHealthClaudeMD(d) }

// RenderAssistantHealthClaudeMDVariants renders the Health space's full CLAUDE.md and its views-guide variant, which
// the node uses in place of the full one only once the persona-views skill is ready in the Health directory.
func RenderAssistantHealthClaudeMDVariants(d AssistantHealthClaudeMD) (full, views string) {
	d.ViewsSkill = false
	full = RenderAssistantHealthClaudeMD(d)
	d.ViewsSkill = true
	return full, RenderAssistantHealthClaudeMD(d)
}
