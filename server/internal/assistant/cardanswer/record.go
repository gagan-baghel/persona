package cardanswer

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// What a card's answer says in the conversation's record of it (feed kind "answered"; answered.go keeps the record,
// its items and their limits): the summary line, and each kind of card's question and answer in full.

// LineMax is the most a record's summary line (its question or answer) keeps, in characters.
const LineMax = 120

// Secret is what stands for a value typed into a password field: the hub keeps those nowhere.
func Secret(l i18n.Lang) string { return i18n.T(l, "assistant-answered.secret") }

// Text is one of the record's texts in l (the assistant-answered namespace).
func Text(l i18n.Lang, name string, args ...i18n.Args) string {
	return i18n.T(l, "assistant-answered."+name, args...)
}

// Question is what a card asked, in a line.
func Question(l i18n.Lang, ix proto.Interaction) string {
	switch {
	case len(ix.Questions) > 0:
		return textfmt.Clip(textfmt.OneLine(ix.Questions[0].Question), LineMax)
	case ix.Kind == proto.IxPlan:
		return Text(l, "approve_plan")
	case ix.Summary != "":
		return textfmt.Clip(textfmt.OneLine(ix.Summary), LineMax)
	case ix.Kind == proto.IxElicitation && ix.Elicitation != nil && ix.Elicitation.Message != "":
		return textfmt.Clip(textfmt.OneLine(ix.Elicitation.Message), LineMax)
	case ix.ToolName != "":
		return Text(l, "use_tool", i18n.Args{"tool": textfmt.ToolName(ix)})
	}
	return Text(l, "needs_you")
}

// Answer is the user's answer, in a line (never a typed secret: the hub keeps those nowhere).
func Answer(l i18n.Lang, ix proto.Interaction, r proto.Resolution) string {
	switch {
	case r.Cancel:
		return Text(l, "not_answered")
	case r.Dismiss:
		return Text(l, "dismissed")
	case len(r.Answers) > 0:
		var parts []string
		for _, qa := range proto.QuestionAnswers(ix, r) {
			parts = append(parts, qa.Answer)
		}
		return textfmt.Clip(textfmt.OneLine(strings.Join(parts, Text(l, "answer_sep"))), LineMax)
	case r.Approve != nil && *r.Approve, r.Allow != nil && *r.Allow:
		if r.Always {
			return Text(l, "approved_always")
		}
		return Text(l, "approved")
	case r.Approve != nil, r.Allow != nil:
		if r.Feedback != "" || r.Message != "" {
			return textfmt.Clip(textfmt.OneLine(Text(l, "denied_because", i18n.Args{"reason": r.Feedback + r.Message})), LineMax)
		}
		return Text(l, "denied")
	case r.Option != "" || len(r.Options) > 0:
		if a := ScreenAnswerText(l, ix, r); a != Text(l, "picked") {
			return textfmt.Clip(textfmt.OneLine(Text(l, "picked_option", i18n.Args{"option": a})), LineMax)
		}
		return Text(l, "picked")
	case r.Action != "":
		return elicitationAction(l, r.Action)
	}
	return Text(l, "answered")
}

// DecisionAnswer is an approve / deny in full: the reason given, the plan's mode, the card's fields.
func DecisionAnswer(l i18n.Lang, ix proto.Interaction, r proto.Resolution) string {
	if r.Dismiss {
		return Text(l, "dismissed")
	}
	var lines []string
	approved := r.Approve != nil && *r.Approve || r.Allow != nil && *r.Allow
	denied := !approved && (r.Approve != nil || r.Allow != nil)
	switch {
	case approved:
		head := Text(l, "approved")
		if mode, ok := planModes[r.Mode]; ix.Kind == proto.IxPlan && ok {
			head += " · " + Text(l, mode)
		}
		if r.Always {
			head = Text(l, "always", i18n.Args{"answer": head})
		}
		lines = append(lines, head)
	case denied:
		lines = append(lines, Text(l, "denied"))
	default:
		lines = append(lines, Answer(l, ix, r))
	}
	if why := strings.TrimSpace(strings.TrimSpace(r.Feedback) + "\n" + strings.TrimSpace(r.Message)); why != "" {
		if denied {
			lines[0] = Text(l, "denied_with_reason")
			lines = append(lines, why)
		} else {
			lines = append(lines, Text(l, "note", i18n.Args{"note": why}))
		}
	}
	if len(r.Values) > 0 {
		lines = append(lines, fieldValues(l, ix, r)...)
	}
	return strings.Join(lines, "\n")
}

// planModes names how an approved plan goes on (Claude Code's permission modes): the text's name in this file's
// namespace.
var planModes = map[string]string{
	"acceptEdits":       "mode_accept_edits",
	"default":           "mode_default",
	"bypassPermissions": "mode_bypass",
	"plan":              "mode_plan",
}

// fieldValues are a card's filled-in fields, label: value, a password field only said to be filled in.
func fieldValues(l i18n.Lang, ix proto.Interaction, r proto.Resolution) []string {
	var lines []string
	known := map[string]bool{}
	for _, f := range ix.Fields {
		known[f.Key] = true
		v, ok := r.Values[f.Key]
		if !ok || v == "" {
			continue
		}
		label := f.Label
		if label == "" {
			label = f.Key
		}
		if f.Secret || secretName.MatchString(f.Key) {
			v = Secret(l)
		}
		lines = append(lines, Text(l, "field", i18n.Args{"label": label, "value": v}))
	}
	var rest []string
	for k := range r.Values {
		if !known[k] && r.Values[k] != "" {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range rest { // a field the card does not describe: kept only by name
		lines = append(lines, Text(l, "field", i18n.Args{"label": k, "value": Secret(l)}))
	}
	return lines
}

// secretName is a field or property name that holds a credential whatever the card says about it.
var secretName = lazyre.New(`(?i)pass|secret|token|credential|api[_-]?key|private|otp|pin\b`)

// SecretName is whether a field or property name holds a credential whatever the card says about it.
func SecretName(name string) bool { return secretName.MatchString(name) }

// PermissionQuestion is what a permission card asked in full: the tool, what it would do, why the agent asks.
func PermissionQuestion(l i18n.Lang, ix proto.Interaction) string {
	var lines []string
	if ix.ToolName != "" {
		lines = append(lines, Text(l, "use_tool", i18n.Args{"tool": textfmt.ToolName(ix)}))
	}
	if s := strings.TrimSpace(ix.Summary); s != "" {
		lines = append(lines, s)
	}
	if s := strings.TrimSpace(ix.Reason); s != "" {
		lines = append(lines, Text(l, "reason", i18n.Args{"reason": s}))
	}
	if len(lines) == 0 {
		return Question(l, ix)
	}
	return strings.Join(lines, "\n")
}

// ScreenQuestion is a terminal dialog's question with the lines that belong to it (the command asked about).
func ScreenQuestion(l i18n.Lang, ix proto.Interaction) string {
	if d := ix.Dialog; d != nil && strings.TrimSpace(d.Question) != "" {
		var lines []string
		for _, s := range []string{d.Warning, d.Detail, d.Question} {
			if s = strings.TrimSpace(s); s != "" {
				lines = append(lines, s)
			}
		}
		return strings.Join(lines, "\n")
	}
	if s := strings.TrimSpace(ix.Summary); s != "" {
		return s
	}
	return Question(l, ix)
}

// ScreenAnswerText is the options picked on a terminal dialog, with the text typed into one — never what was typed at a
// password prompt, nor keys sent straight to the terminal.
func ScreenAnswerText(l i18n.Lang, ix proto.Interaction, r proto.Resolution) string {
	switch {
	case r.Dismiss:
		return Text(l, "dismissed")
	case r.Option != "" || len(r.Options) > 0:
		lines := []string{}
		if a := pickedOptions(l, ix, r); a != "" {
			lines = append(lines, a)
		}
		if t := strings.TrimSpace(r.Text); t != "" && !ix.Secret {
			lines = append(lines, t)
		}
		if len(lines) == 0 {
			return Text(l, "picked")
		}
		return strings.Join(lines, "\n")
	case ix.Secret && (r.Text != "" || len(r.Keys) > 0):
		return Text(l, "typed_password")
	}
	return Answer(l, ix, r)
}

// pickedOptions names the options a terminal dialog's answer picked, by their labels.
func pickedOptions(l i18n.Lang, ix proto.Interaction, r proto.Resolution) string {
	keys := r.Options
	if r.Option != "" {
		keys = []string{r.Option}
	}
	var labels []string
	for _, k := range keys {
		label := k
		if ix.Dialog != nil {
			for _, o := range ix.Dialog.Options {
				if o.Key == k && o.Label != "" {
					label = o.Label
					if o.Kind == "type_something" {
						label = "" // its text follows on its own line
					}
				}
			}
		}
		if label != "" {
			labels = append(labels, label)
		}
	}
	return strings.Join(labels, Text(l, "list_sep"))
}

func ElicitationQuestion(l i18n.Lang, ix proto.Interaction) string {
	if e := ix.Elicitation; e != nil {
		var lines []string
		for _, s := range []string{e.Message, e.URL} {
			if s = strings.TrimSpace(s); s != "" {
				lines = append(lines, s)
			}
		}
		if len(lines) > 0 {
			return strings.Join(lines, "\n")
		}
	}
	return Question(l, ix)
}

func elicitationAction(l i18n.Lang, action string) string {
	switch action {
	case "accept":
		return Text(l, "submitted")
	case "decline":
		return Text(l, "denied")
	case "cancel":
		return Text(l, "cancelled")
	}
	return Text(l, "answered")
}

// ElicitationAnswer is what was submitted to an MCP server's form: its fields by their titles, a password-like one
// only said to be filled in.
func ElicitationAnswer(l i18n.Lang, ix proto.Interaction, r proto.Resolution) string {
	if r.Dismiss {
		return Text(l, "dismissed")
	}
	lines := []string{elicitationAction(l, r.Action)}
	if r.Action != "accept" || len(r.Content) == 0 {
		return lines[0]
	}
	var schema struct {
		Properties map[string]struct {
			Title     string `json:"title"`
			Format    string `json:"format"`
			WriteOnly bool   `json:"writeOnly"`
		} `json:"properties"`
	}
	if ix.Elicitation != nil {
		_ = json.Unmarshal(ix.Elicitation.RequestedSchema, &schema)
	}
	keys := make([]string, 0, len(r.Content))
	for k := range r.Content {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		p := schema.Properties[k]
		label := k
		if p.Title != "" {
			label = p.Title
		}
		var v string
		switch x := r.Content[k].(type) {
		case string:
			v = x
		case nil:
			continue
		default:
			b, _ := json.Marshal(x)
			v = string(b)
		}
		if p.Format == "password" || p.WriteOnly || secretName.MatchString(k) {
			v = Secret(l)
		}
		lines = append(lines, Text(l, "field", i18n.Args{"label": label, "value": v}))
	}
	return strings.Join(lines, "\n")
}

// RedactedValue stands for what was typed into a secret field (or a terminal) wherever the answer is kept or told.
const RedactedValue = "<redacted>"

// Redacted is the resolution as the history keeps it: secret fields say they were filled in, not what with. A secret
// card's typed text is masked here too; a terminal's other text reaches the channels as typed and only the history masks
// it (resolveRemembered's kept).
func Redacted(ix proto.Interaction, r proto.Resolution) proto.Resolution {
	if ix.Secret && r.Text != "" {
		r.Text = RedactedValue
	}
	if len(r.Values) > 0 {
		secret := map[string]bool{}
		for _, f := range ix.Fields {
			secret[f.Key] = f.Secret
		}
		vals := make(map[string]string, len(r.Values))
		for k, v := range r.Values {
			if secret[k] || SecretName(k) {
				v = RedactedValue
			}
			vals[k] = v
		}
		r.Values = vals
	}
	if len(r.Content) > 0 {
		var schema struct {
			Properties map[string]struct {
				Format    string `json:"format"`
				WriteOnly bool   `json:"writeOnly"`
			} `json:"properties"`
		}
		if ix.Elicitation != nil {
			_ = json.Unmarshal(ix.Elicitation.RequestedSchema, &schema)
		}
		content := make(map[string]any, len(r.Content))
		for k, v := range r.Content {
			p := schema.Properties[k]
			if p.Format == "password" || p.WriteOnly || SecretName(k) {
				v = RedactedValue
			}
			content[k] = v
		}
		r.Content = content
	}
	return r
}

// Honest is r without an Always the card does not keep (AlwaysHonored false): an older app, or one that does not
// read the field, may still send it, and the answer's history must not say "always allowed" for a grant no one keeps.
// An approved plan likewise uses the mode its start recorded, not an older client's hard-coded mode.
func Honest(ix proto.Interaction, r proto.Resolution) proto.Resolution {
	if ix.Kind == proto.IxPlan && r.Approve != nil && *r.Approve {
		if mode := proto.PlanAfterMode(ix.PlanThen); mode != "" {
			r.Mode = mode
		}
	}
	if ix.AlwaysHonored != nil && !*ix.AlwaysHonored {
		r.Always = false
	}
	return r
}
