package agentprompt

import "testing"

func TestDeferredTaskPromptKeepsAttachmentsLast(t *testing.T) {
	combined := DeferredTaskPrompt("Task body.\n\n<attached_images>/tmp/1.png</attached_images>", map[string]any{
		"task_instructions": "Leader rule.",
		"task_attachments":  "Attachment note.",
	})
	want := "Task body.\n\nLeader rule.\n\nAttachment note.\n\n<attached_images>/tmp/1.png</attached_images>"
	if combined != want {
		t.Fatalf("DeferredTaskPrompt = %q, want %q", combined, want)
	}
}
