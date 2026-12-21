package taskapp

import (
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// Legacy terminal controls use either the action followed by its location or the terminal followed
// by its Resume control. Match a complete instruction so an alternative, negation, or a different
// operation (such as resuming a build) remains an executable decision option.
const (
	// Each rule captures a name after "Agent"/"session", or a bare name in its place.
	// Only a name actually bound to the task can distinguish an unnamed Agent from a job such as "release-42".
	terminalName    = `([a-z0-9_.:-]+)`
	englishTarget   = `(?:(?:the |this )?(?:stopped )?(?:agent|session)(?: ` + terminalName + `)?|it|` + terminalName + `)`
	englishTerminal = `(?:(?:a|its|the|the agent['’]s) )?terminal(?: page)?`
	zhTarget        = `(?:(?:agent|会话)(?:\s+` + terminalName + `)?|它|` + terminalName + `)`         // i18n-ignore: stored option target
	jaTarget        = `(?:(?:エージェント|セッション|agent)(?:\s+` + terminalName + `)?|` + terminalName + `)` // i18n-ignore: stored option target
)

var terminalResumeInstructions = []*lazyre.Regexp{
	lazyre.New(`^(?:manually |use )?resume(?: ` + englishTarget + `)? (?:on|in|from|via) ` + englishTerminal + `$`),
	lazyre.New(`^(?:open ` + englishTerminal + ` (?:and|to) (?:click |press |use )?|use ` + englishTerminal + ` )resume(?: there| ` + englishTarget + `)?$`),
	lazyre.New(`^请?(?:(?:在|从|打开)\s*(?:(?:它|agent)\s*的\s*)?)?终端(?:页面|页)?(?:上|里|中)?\s*` + // i18n-ignore: stored terminal label
		`并?(?:手动|点击?|选择)?\s*[「“]?(?:恢复|resume)[」”]?(?:\s*` + zhTarget + `)?$`), // i18n-ignore: stored resume control
	lazyre.New(`^(?:エージェントの)?ターミナル(?:画面|ページ)?(?:で|から|の|を開いて)\s*(?:` + jaTarget + `\s*を\s*)?` + // i18n-ignore: stored terminal label
		`[「“]?(?:再開|resume)[」”]?(?:する|してください|\s*を(?:押す|選択|使ってください|選んでください))?$`), // i18n-ignore: stored resume control
}

// A legacy choice can name the full ID or the eight-character abbreviation that its card displayed.
func TerminalSessionMatches(session, name string) bool {
	return name != "" && (strings.EqualFold(session, name) || len(session) >= 8 && strings.EqualFold(session[:8], name))
}

func TerminalResumeInstruction(label string, boundSession func(string) bool) (manual bool, name string) {
	label = strings.ToLower(OptionAnswerText(label))
	for _, instruction := range terminalResumeInstructions {
		parts := instruction.FindStringSubmatch(label)
		if parts == nil {
			continue
		}
		if parts[2] == "" {
			return true, parts[1] // an instruction to resume, with or without an explicitly named Agent
		}
		bound := boundSession(parts[2])
		return bound, parts[2]
	}
	return false, ""
}

func UnquoteOption(s string) string {
	for _, quotes := range [][2]string{{"\"", "\""}, {"'", "'"}, {"“", "”"}, {"‘", "’"}, {"「", "」"}, {"『", "』"}} { // i18n-ignore: quotation marks
		inner, ok := strings.CutPrefix(s, quotes[0])
		if ok {
			if inner, ok = strings.CutSuffix(inner, quotes[1]); ok {
				return strings.TrimSpace(inner)
			}
		}
	}
	return s
}

func OptionAnswerText(text string) string {
	const stops = ".!?。！？" // i18n-ignore: matches sentence punctuation
	text = UnquoteOption(strings.TrimRight(strings.TrimSpace(text), stops))
	return strings.Join(strings.Fields(strings.TrimRight(text, stops)), " ")
}
