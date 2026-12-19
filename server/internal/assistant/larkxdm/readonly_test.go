package larkxdm

import (
	"strings"
	"testing"
)

func TestReadOnlyToolNamesAreCuratedReadsOnly(t *testing.T) {
	want := map[string]bool{
		"kb_list": true, "kb_get": true, "kb_search": true,
		"task_list": true, "task_get": true,
		"todo_list": true, "todo_get": true,
		"agents_list": true, "agent_read": true,
	}
	if len(ReadOnlyToolNames) != len(want) {
		t.Fatalf("read-only tier size = %d, want %d: %v", len(ReadOnlyToolNames), len(want), ReadOnlyToolNames)
	}
	for _, name := range ReadOnlyToolNames {
		if !want[name] {
			t.Errorf("unexpected tool %q in read-only tier", name)
		}
	}
	// Hard floor: no write/execute/outbound/mail/settings/secret tool may ever be listed.
	for _, forbidden := range []string{
		"kb_update", "todo_create", "todo_update", "todo_complete", "todo_delete",
		"task_create", "task_update", "agent_send", "message_send", "mail_send",
		"persona_settings", "secret_run", "skill_import", "interaction_answer",
		"Bash", "Write", "Edit", "agent_start",
	} {
		if IsReadOnlyTool(forbidden) {
			t.Fatalf("forbidden tool %q leaked into the read-only tier", forbidden)
		}
	}
}

func TestStartToolNamesIncludesReplyReadOnlyAndWorkspaceDedup(t *testing.T) {
	got := StartToolNames(true, []string{"workspace_code_read", "workspace_code_read", "workspace_log_read"})
	wantPrefix := []string{ReplyTool}
	for _, name := range wantPrefix {
		if got[0] != name {
			t.Fatalf("first tool = %q, want %q", got[0], name)
		}
	}
	joined := strings.Join(got, ",")
	for _, name := range ReadOnlyToolNames {
		if !strings.Contains(joined, name) {
			t.Errorf("missing read-only tool %s in %v", name, got)
		}
	}
	if strings.Count(joined, "workspace_code_read") != 1 {
		t.Fatalf("duplicate workspace tool not de-duplicated: %v", got)
	}
	if len(got) != 1+len(ReadOnlyToolNames)+2 {
		t.Fatalf("tool count = %d: %v", len(got), got)
	}
	plain := StartToolNames(false, nil)
	if len(plain) != 1 || plain[0] != ReplyTool {
		t.Fatalf("plain tier = %v, want reply only", plain)
	}
}

func TestReadOnlyProtoToolsCarrySchemas(t *testing.T) {
	tools := ReadOnlyProtoTools()
	if len(tools) != len(ReadOnlyToolNames) {
		t.Fatalf("proto tools = %d, want %d", len(tools), len(ReadOnlyToolNames))
	}
	for _, tool := range tools {
		if tool.Name == "" || len(tool.InputSchema) == 0 {
			t.Errorf("tool %q missing schema", tool.Name)
		}
	}
}
