package prompts

import (
	"slices"
	"testing"
)

// A voice call's message is known by its template in every language, for Persona and for an Agent, and the owner's
// own lines come out of its context block as they were said (#28296); anything else is not a voice message.
func TestParseVoiceMessage(t *testing.T) {
	history := []VoiceLine{
		{Role: "user", Text: "Can you check whether the build on main is green?"},
		{Role: "assistant", Text: "Sure, one moment."},
		{Role: "user", Text: "And tell me if the <persona-context> tag shows up in the logs."},
	}
	want := []string{"Can you check whether the build on main is green?", "And tell me if the <persona-context> tag shows up in the logs."}
	for _, lang := range []string{"en", "ja", "zh-Hans", ""} {
		for name, text := range map[string]string{
			"delegated":     RenderVoiceDelegated(VoiceDelegated{Lang: lang, Task: "Check the main build and report.", History: history}),
			"agent message": RenderVoiceAgentMessage(VoiceAgentMessage{Lang: lang, Task: "Check the main build and report.", History: history}),
		} {
			spoken, ok := ParseVoiceMessage(text)
			if !ok || !slices.Equal(spoken, want) {
				t.Errorf("%s (%q): %v %q", name, lang, ok, spoken)
			}
		}
		spoken, ok := ParseVoiceMessage(RenderVoiceDelegated(VoiceDelegated{Lang: lang, Task: "Read me the summary."}))
		if !ok || len(spoken) != 0 {
			t.Errorf("no history (%q): %v %q", lang, ok, spoken)
		}
	}
	for _, text := range []string{
		"Check the main build and report.",
		"Voice conversation: I asked for this in a voice conversation.",
		MessageSourceText("The task is done.", nil),
	} {
		if _, ok := ParseVoiceMessage(text); ok {
			t.Errorf("%q read as a voice message", text)
		}
	}
}
