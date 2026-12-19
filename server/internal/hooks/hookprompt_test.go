package hooks

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/hooks/hookwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// A UserPromptSubmit tells the manager who its prompt is from, never the prompt itself (the apps see the event): a
// meeting's batch and a relay by their message source, a background task's report as one, anything else as the
// user's own words (a pasted block the user wrote included). Other events say nothing of it.
func TestHookEventPromptSource(t *testing.T) {
	batch := prompts.MessageSourceText("New lines", &proto.MessageSource{Kind: proto.SourceMeeting, Title: "Design review"})
	relay := prompts.MessageSourceText("Look at this", &proto.MessageSource{Kind: proto.SourceConversation, ConversationID: "c2", Title: "Plans"})
	// A long prompt arrives as Claude Code's paste: a script's is all paste, its source read inside (#26605); the owner's
	// long paste, a paste the owner typed around and the owner's protected paste stay the user's.
	paste := func(s string) string {
		return "\n\n<pasted_content id=\"e157\">\n" + s + "\n</pasted_content id=\"e157\">\n"
	}
	script := prompts.MessageSourceText(strings.Repeat("canary: main is red. ", 40), &proto.MessageSource{Kind: proto.SourceScheduledTask, Title: "canary"})
	for prompt, want := range map[string]string{
		paste(script):                             proto.SourceScheduledTask,
		paste(relay):                              "conversation",
		paste(strings.Repeat("日志 ", 300)):         "user",
		"看看这个：" + paste(script):                   "user",
		paste(prompts.ProtectUserMessage(script)): "user",
		batch:                             "meeting",
		relay:                             "conversation",
		"also open a todo for the cap":    "user",
		prompts.ProtectUserMessage(batch): "user",
		"<task-notification>\n<task-id>a1</task-id>\n<status>completed</status>\n</task-notification>": "notification",
		prompts.RenderSideConversation("also check the flaky parser test"):                             proto.SourceSideConversation,
		`<persona-context kind="side-conversation">separate request</persona-context>do that first`:    proto.SourceSideConversation,
		`<persona-side-conversation />plain side request`:                                              proto.SourceSideConversation,
	} {
		p := hookEventParams(hookwire.Input{HookEventName: "UserPromptSubmit", SessionID: "s1", Prompt: prompt}, "", false)
		if p.PromptSource != want {
			t.Errorf("%q: prompt_source %v, want %s", prompt, p.PromptSource, want)
		}
		if raw, _ := json.Marshal(p); bytes.Contains(raw, []byte(`"prompt":`)) {
			t.Fatal("the prompt went out with the event")
		}
	}
	if p := hookEventParams(hookwire.Input{HookEventName: "Stop", SessionID: "s1", Prompt: "x"}, "", false); p.PromptSource != "" {
		t.Fatalf("a Stop says a prompt source: %v", p)
	}
}
