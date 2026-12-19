package i18n_test

// Tests that lived in the assistant root package although they test only this package's API (#7891).

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

// The chain text the manager writes is translated again for a client asking in another language (i18n.InboxJSON at the
// response boundary): each new key round-trips, the title kept.
func TestInboxRecordHandoffTextRoundTrips(t *testing.T) {
	for _, key := range []string{"assistant-inbox_chain.handed_agent", "assistant-inbox_chain.handed_conversation",
		"assistant-inbox_chain.handed_agent_generic", "assistant-inbox_chain.handed_conversation_generic"} {
		args := i18n.Args{"title": "张三 × A+B"}
		for _, from := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
			text := i18n.T(from, key, args)
			for _, to := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
				want := i18n.T(to, key, args)
				if got := i18n.InboxText(to, text); got != want {
					t.Errorf("%s -> %s %s: %q, want %q", from, to, key, got, want)
				}
			}
		}
	}
}

func TestTaskWorkspaceSerialQueueI18nLocales(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		q := i18n.T(lang, "assistant-tasks_workspace.queued", i18n.Args{
			"id": "todo_a", "title": "Auth fix", "machine": "box", "path": "/code/app",
		})
		if q == "" || strings.Contains(q, "{") || !strings.Contains(q, "todo_a") || !strings.Contains(q, "Auth fix") {
			t.Fatalf("lang %s queued = %q", lang, q)
		}
		qa := i18n.T(lang, "assistant-tasks_workspace.queued_after", i18n.Args{
			"blockers": "todo_a, todo_b", "machine": "box", "path": "/code/app",
		})
		if qa == "" || strings.Contains(qa, "{") || !strings.Contains(qa, "todo_a, todo_b") {
			t.Fatalf("lang %s queued_after = %q", lang, qa)
		}
	}
}
