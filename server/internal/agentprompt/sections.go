package agentprompt

import "strings"

// DeferredTaskPrompt folds separate task_instructions and task_attachments into the first prompt sent by deferred
// Companion activation, matching node.startRuntime's immediate fallback order and keeping <attached_images> last.
func DeferredTaskPrompt(prompt string, params map[string]any) string {
	instructions, _ := params["task_instructions"].(string)
	attachments, _ := params["task_attachments"].(string)
	return AppendSection(AppendSection(prompt, instructions), attachments)
}

func AppendSection(prompt, section string) string {
	if strings.TrimSpace(section) == "" {
		return prompt
	}
	if strings.TrimSpace(prompt) == "" {
		return section
	}
	if i := strings.LastIndex(prompt, "\n\n<attached_images>"); i >= 0 && strings.HasSuffix(strings.TrimSpace(prompt), "</attached_images>") {
		return strings.TrimSpace(prompt[:i]) + "\n\n" + section + prompt[i:]
	}
	return strings.TrimSpace(prompt) + "\n\n" + section
}
