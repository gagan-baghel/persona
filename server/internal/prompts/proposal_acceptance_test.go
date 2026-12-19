package prompts

import (
	"strings"
	"testing"
)

func TestProposalAcceptanceInstructions(t *testing.T) {
	for _, tc := range []struct{ lang, word string }{{"en", "implementation child"}, {"zh-Hans", "落地子待办"}, {"ja", "実装用の子タスク"}} {
		for _, tool := range []string{"task_review", "leader_task_review"} {
			text := Tool(tool, tc.lang).Description
			if !strings.Contains(text, tc.word) {
				t.Errorf("%s/%s missing proposal follow-through", tool, tc.lang)
			}
		}
	}
}
