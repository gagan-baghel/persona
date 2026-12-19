// Package agentprompt holds the prompt-shape rules both the manager and the node must agree on.
//
//persona:layer library
package agentprompt

import "strings"

// Antigravity is the agent kind whose native workflow commands must stay at byte 0.
const Antigravity = "agy"

// Antigravity execution modes injected as a byte-0 slash command prefix on the first prompt.
const (
	AgyModeNone     = ""
	AgyModeBoost    = "boost"
	AgyModeGoal     = "goal"
	AgyModeTeamwork = "teamwork"
)

// AgyModes lists the non-empty Antigravity execution modes accepted on start_defaults and task_plan.
var AgyModes = []string{AgyModeBoost, AgyModeGoal, AgyModeTeamwork}

// ValidAgyMode reports whether mode is one of "", "boost", "goal", or "teamwork".
func ValidAgyMode(mode string) bool {
	switch mode {
	case AgyModeNone, AgyModeBoost, AgyModeGoal, AgyModeTeamwork:
		return true
	default:
		return false
	}
}

var antigravityWorkflowCommands = map[string]bool{
	"/boost":    true,
	"/teamwork": true,
	"/swarm":    true,
	"/goal":     true,
	"/plan":     true,
	"/grill-me": true,
	"/learn":    true,
	"/schedule": true,
	"/browser":  true,
}

// WorkflowCommand returns text with leading ASCII whitespace removed when it begins with one of
// Antigravity's native workflow slash commands. It deliberately does not trim Unicode whitespace or
// accept Unicode case/folding variants: agy recognizes the exact command token.
func WorkflowCommand(text string) (string, bool) {
	trimmed := strings.TrimLeft(text, " \t\r\n\v\f")
	if trimmed == "" || trimmed[0] != '/' {
		return "", false
	}
	end := len(trimmed)
	for i := 0; i < len(trimmed); i++ {
		if isASCIISpace(trimmed[i]) {
			end = i
			break
		}
	}
	return trimmed, antigravityWorkflowCommands[trimmed[:end]]
}

// WithContext places context before text, except for an Antigravity workflow command: there the
// command and its body stay first so agy sees "/<cmd>" at byte 0, and Persona context follows.
func WithContext(agent, text, context string) string {
	if agent == Antigravity {
		if ordered, ok := WorkflowCommand(text); ok {
			if context == "" {
				return ordered
			}
			return ordered + "\n\n" + context
		}
	}
	if context == "" {
		return text
	}
	return context + "\n\n" + text
}

// ApplyAgyMode prepends "/<mode> " at byte 0 of prompt for Antigravity starts when mode is one of
// boost, goal, or teamwork. Non-Antigravity agents, empty or invalid modes, empty/whitespace-only
// prompts, and prompts that already begin with a slash command are returned without adding a prefix.
func ApplyAgyMode(agent, mode, prompt string) string {
	if agent != Antigravity || mode == AgyModeNone || !ValidAgyMode(mode) {
		return prompt
	}
	if strings.TrimSpace(prompt) == "" {
		return prompt
	}
	trimmed := strings.TrimLeft(prompt, " \t\r\n\v\f")
	if hasLeadingSlashCommand(trimmed) {
		if ordered, ok := WorkflowCommand(prompt); ok {
			return ordered
		}
		return trimmed
	}
	return "/" + mode + " " + prompt
}

// hasLeadingSlashCommand reports whether trimmed (already stripped of leading ASCII whitespace)
// begins with a slash-command token (/name where name starts with an ASCII letter and contains only
// ASCII letters, digits, '-' or '_'). Single-segment pure-ASCII /word tokens are intentionally treated
// lexically identically to built-in and custom AGY workflow commands so ApplyAgyMode never double-prefixes
// any slash command, while multi-segment paths (/Users/example/project) and dotted files (/README.md)
// return false and still receive the mode prefix.
func hasLeadingSlashCommand(trimmed string) bool {
	if len(trimmed) < 2 || trimmed[0] != '/' {
		return false
	}
	end := len(trimmed)
	for i := 1; i < len(trimmed); i++ {
		if isASCIISpace(trimmed[i]) {
			end = i
			break
		}
	}
	name := trimmed[1:end]
	if len(name) == 0 {
		return false
	}
	if !(name[0] >= 'a' && name[0] <= 'z' || name[0] >= 'A' && name[0] <= 'Z') {
		return false
	}
	for i := 1; i < len(name); i++ {
		c := name[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func isASCIISpace(b byte) bool {
	switch b {
	case ' ', '\t', '\n', '\v', '\f', '\r':
		return true
	default:
		return false
	}
}
