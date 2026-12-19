package settings

import (
	"github.com/nwverse/persona/server/internal/compat"
	"strings"
)

// DefaultApprovalMirrorTools limits the two new routes to operations that can change something. Read-only runtime tools
// are deliberately absent. A node command gate contributes only its explicit WriteOperation classification; extension
// writes are admitted through ToolAccess below, so installing a connector does not require editing this list. After the
// read-only exclusion, an explicit approval_mirror_tools replaces the complete write list and both fallbacks.
func DefaultApprovalMirrorTools() []string {
	return []string{
		"Write", "Edit", "MultiEdit", "NotebookEdit",
		"agent_archive", "agent_autoname", "agent_interrupt", "agent_modes", "agent_send", "agent_start", "agent_supervise",
		"cancel_followup", "conversation_new", "conversation_send", "direction_name", "kb_update", "mail_send", "notify_user",
		"persona_settings", "repository_add", "schedule_followup", "schedule_routine", "skill_import", "supervision_finish",
		"task_plan", "task_review", "task_scope", "task_complete", "task_create", "task_delete", "task_reopen", "task_update",
		"todo_complete", "todo_create", "todo_delete", "todo_reopen", "todo_update",
	}
}

// ApprovalMirrorToolName normalizes only recognized assistant tool namespaces.
func ApprovalMirrorToolName(name string) string {
	name = compat.CanonicalMCPToolName(strings.TrimSpace(name))
	rest, ok := strings.CutPrefix(name, "mcp__")
	i := strings.LastIndex(rest, "__")
	if !ok || i <= 0 || !compat.IsMCPServer(strings.TrimPrefix(rest[:i], "plugin_")) || rest[i+2:] == "" {
		return name
	}
	return rest[i+2:]
}

// CleanApprovalMirrorTools normalizes and deduplicates the configured write list.
func CleanApprovalMirrorTools(names []string) []string {
	out := make([]string, 0, len(names))
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		name = ApprovalMirrorToolName(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}
