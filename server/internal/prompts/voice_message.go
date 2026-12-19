package prompts

import (
	"strings"
	"sync"
)

// A message a voice call sent a conversation (voice/delegated to Persona's, voice/agent_message to an Agent's):
// its first lines are the voice assistant's wording of the task, then a context block that says it came by voice and,
// when the call had them, the lines said just before, the owner's as "Me: …" (#28296). Readers of the owner's own
// words (owner_messages, assistant.messages) tell such a message apart by the templates' own fixed words, in every
// language, and read the owner's lines out of it.

// voiceForm is the fixed words of one template in one language: the context block's opening up to the end of its
// first sentence, the line before the history, and the prefixes of the owner's and the voice assistant's lines.
type voiceForm struct{ open, header, me, other string }

const (
	voiceTaskMark  = "VOICE-TASK-MARK"
	voiceOwnerMark = "VOICE-OWNER-MARK"
	voiceOtherMark = "VOICE-OTHER-MARK"
	voiceClose     = "</persona-context>"
)

// voiceForms are the forms of both templates in every language they have, read off the templates.
var voiceForms = sync.OnceValue(func() []voiceForm {
	var out []voiceForm
	history := []VoiceLine{{Role: "user", Text: voiceOwnerMark}, {Role: "assistant", Text: voiceOtherMark}}
	for _, lang := range []string{"en", "ja", "zh-Hans"} {
		for _, render := range []func(string, []VoiceLine) string{
			func(task string, h []VoiceLine) string {
				return RenderVoiceDelegated(VoiceDelegated{Lang: lang, Task: task, History: h})
			},
			func(task string, h []VoiceLine) string {
				return RenderVoiceAgentMessage(VoiceAgentMessage{Lang: lang, Task: task, History: h})
			},
		} {
			bare, full := render(voiceTaskMark, nil), render(voiceTaskMark, history)
			start, end := strings.Index(bare, "<persona-context"), strings.Index(bare, voiceClose)
			if start < 0 || end < start {
				continue // a template without the block: nothing to tell its messages by
			}
			open := strings.TrimRight(bare[start:end], "\n")
			rest, ok := strings.CutPrefix(full[strings.Index(full, "<persona-context"):], open)
			if !ok {
				continue
			}
			me := strings.Index(rest, voiceOwnerMark)
			other := strings.Index(rest, voiceOtherMark)
			if me < 0 || other < me {
				continue
			}
			meLine := rest[strings.LastIndex(rest[:me], "\n")+1 : me]
			otherLine := rest[strings.LastIndex(rest[:other], "\n")+1 : other]
			out = append(out, voiceForm{open: open, header: rest[:me-len(meLine)], me: meLine, other: otherLine})
		}
	}
	return out
})

// ParseVoiceMessage says whether text is a message a voice call sent (voice/delegated or voice/agent_message, in any
// language), and gives the owner's own lines its context block carries, oldest first (none when the call had none
// yet). They are the call's transcription of what the owner said: a call's later messages repeat its earlier lines.
func ParseVoiceMessage(text string) (spoken []string, ok bool) {
	if !strings.Contains(text, "<persona-context") {
		return nil, false
	}
	for _, f := range voiceForms() {
		i := strings.Index(text, f.open)
		if i < 0 {
			continue
		}
		body := text[i+len(f.open):]
		end := strings.Index(body, voiceClose)
		if end < 0 {
			continue
		}
		body = body[:end]
		h, found := strings.CutPrefix(body, f.header)
		if !found {
			return nil, true // no lines said before
		}
		owner := false
		for _, line := range strings.Split(strings.TrimRight(h, "\n"), "\n") {
			switch {
			case strings.HasPrefix(line, f.me):
				owner = true
				spoken = append(spoken, UnescapeContextBody(strings.TrimPrefix(line, f.me)))
			case strings.HasPrefix(line, f.other):
				owner = false
			case owner && len(spoken) > 0: // a line of the owner's that went on
				spoken[len(spoken)-1] += "\n" + UnescapeContextBody(line)
			}
		}
		return spoken, true
	}
	return nil, false
}
