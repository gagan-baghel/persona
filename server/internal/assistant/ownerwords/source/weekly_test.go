package source

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// Only a send from the owner's own app is recorded as the owner's words to an Agent (#22076): the Agent-message route
// proves nothing about who wrote what it delivers (#22055), and a command or someone else's provenance is not the
// owner's words, as the chat search index reads them for Persona's own conversations (#22046).
func TestOwnerInputKeepsOnlyTheOwnersAppSends(t *testing.T) {
	notice := prompts.MessageSourceText("The task is done.", &proto.MessageSource{Kind: proto.SourceNotice, Title: "Persona"})
	relay := prompts.RenderRelay(prompts.Relay{FromID: "c1", FromTitle: "Research", Tool: "conversation_send", Hop: 1, MaxHops: 4, Text: "Read the result."})
	followup := "⏰ Check（你之前安排的跟进）\n\nRead the result." // i18n-ignore: exact legacy generated template
	for name, c := range map[string]struct{ text, source string }{
		"the Agent-message route": {"Park the check.", assistantwire.InputAgentMessage},
		"an older hub's terminal": {"Park the check.", assistantwire.OwnerInputTerminal},
		"no source at all":        {"Park the check.", ""},
		"a slash command":         {"/compact", assistantwire.OwnerInputApp},
		"blank":                   {"   ", assistantwire.OwnerInputApp},
		"a notice":                {notice, assistantwire.OwnerInputApp},
		"another conversation":    {relay, assistantwire.OwnerInputApp},
		"a scheduled follow-up":   {followup, assistantwire.OwnerInputApp},
	} {
		if detail, ok := OwnerInput(c.text, c.source); ok {
			t.Errorf("%s was recorded as the owner's words: %+v", name, detail)
		}
	}
	// A message the owner pasted that quotes one of those templates is still theirs: ProtectUserMessage marks it.
	for _, text := range []string{"Make the sign-in button obvious.", prompts.ProtectUserMessage(notice)} {
		detail, ok := OwnerInput(text, assistantwire.OwnerInputApp)
		if !ok || OwnerInputText(detail) != strings.TrimSpace(text) {
			t.Errorf("%q was not kept: %+v", text, detail)
		}
	}
	// A long message is clipped the way the weekly review clips.
	detail, ok := OwnerInput(strings.Repeat("x", WordsMax+100), assistantwire.OwnerInputApp)
	if n := len([]rune(OwnerInputText(detail))); !ok || n > WordsMax+1 {
		t.Fatalf("a long message kept %d characters", n)
	}
}
