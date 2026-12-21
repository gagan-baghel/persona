package hooks

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/hooks/hookwire"
	"github.com/nwverse/persona/server/internal/nodeclient"
)

// event contains only the fields visible to the manager and clients. Raw tool
// arguments and the user's prompt stay on the machine.
type event struct {
	SessionID            string    `json:"session_id"`
	Event                string    `json:"event"`
	ToolName             string    `json:"tool_name"`
	Message              string    `json:"message"`
	LastAssistantMessage string    `json:"last_assistant_message"`
	Cwd                  string    `json:"cwd"`
	StopSig              string    `json:"stop_sig"`
	ReportOnly           bool      `json:"report_only,omitempty"`
	PromptSource         string    `json:"prompt_source,omitempty"`
	SpoolID              string    `json:"spool_id,omitempty"`
	SpooledAt            time.Time `json:"spooled_at,omitzero"`
}

func hookEventParams(in hookwire.Input, stopSig string, reportOnly bool) event {
	p := event{SessionID: string(in.SessionID), Event: in.HookEventName, ToolName: in.ToolName, Message: in.Message, LastAssistantMessage: Snippet(in.LastAssistantMessage, 200), Cwd: in.Cwd, StopSig: stopSig, ReportOnly: reportOnly}
	if in.HookEventName == "UserPromptSubmit" {
		p.PromptSource = HookPromptSource(in.Prompt)
	}
	return p
}

func ReportedEvent(in hookwire.Input) bool {
	return ReportedHookEvent(in.HookEventName, in.ToolName)
}

// HoldsForPhone: the hook would wait on the phone if the manager were there (AsksPhone), so in standby it is told to
// retry. A Bash PreToolUse waits only for the assistant's gated commands, which standby cannot tell: it goes on
// (a write-protected main conversation's client refuses it instead, nodeclient.Hook).
func HoldsForPhone(in hookwire.Input, req nodeclient.Request) bool {
	if req.ReportOnly || req.Attempt == "" || !AsksPhone(in) {
		return false
	}
	return !(in.HookEventName == "PreToolUse" && in.ToolName == "Bash")
}

// Spooled says whether standby keeps a hook's event: what the node reports to the manager (notifyHookEvent). A
// resumed hook was reported by the node it first reached; a global report-only one only for the events it reports.
func Spooled(in hookwire.Input, req nodeclient.Request) bool {
	if req.Resume || !nodeclient.ValidSessionID(string(in.SessionID)) {
		return false
	}
	return !req.ReportOnly || ReportedEvent(in)
}

func AsksPhone(in hookwire.Input) bool {
	switch in.HookEventName {
	case "Elicitation":
		return true
	case "PermissionRequest":
		return true
	case "PreToolUse":
		return in.ToolName == "Bash"
	}
	return false
}

func Snippet(s string, most int) string {
	s = wire.AssistantCardText(s)
	// One pass instead of strings.Fields, Join and []rune over the whole reply: runs of white space become one space,
	// leading and trailing space go, and the walk stops once there is more than most runes to show.
	var out strings.Builder
	out.Grow(min(len(s), most*utf8.UTFMax))
	runes, space := 0, false
	for i, r := range s {
		if unicode.IsSpace(r) {
			space = out.Len() > 0
			continue
		}
		if space {
			if runes == most {
				return truncatedSnippet(out.String())
			}
			out.WriteByte(' ')
			runes++
			space = false
		}
		if runes == most {
			return truncatedSnippet(out.String())
		}
		_, n := utf8.DecodeRuneInString(s[i:])
		out.WriteString(s[i : i+n])
		runes++
	}
	return out.String()
}

// truncatedSnippet ends a cut snippet with "…". Like the string([]rune) it replaces, a cut snippet has each
// invalid UTF-8 byte as U+FFFD; an uncut one keeps the bytes it had.
func truncatedSnippet(s string) string {
	if !utf8.ValidString(s) {
		s = string([]rune(s))
	}
	return s + "…"
}
