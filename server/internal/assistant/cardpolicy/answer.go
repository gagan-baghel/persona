package cardpolicy

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/screen"
)

// interactionAnswerValuePresent distinguishes an omitted/null field from an explicitly supplied answer value.
func interactionAnswerValuePresent(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && !bytes.Equal(raw, []byte("null"))
}

// ValidateAnswerForms checks that at most one answer form is present.
func ValidateAnswerForms(legacy, structured json.RawMessage) error {
	if interactionAnswerValuePresent(legacy) && interactionAnswerValuePresent(structured) {
		return errors.New("only one of answers and answer_items may be provided")
	}
	return nil
}

// AnswerRaw normalizes answer_items into the legacy question-keyed form, so both ordinary and internal
// question and screen cards share the existing option validation and resolution paths. Duplicate questions, unknown
// fields, and empty options are errors rather than values that can be discarded.
func AnswerRaw(ix proto.Interaction, legacy, structured json.RawMessage) (json.RawMessage, error) {
	if !interactionAnswerValuePresent(structured) {
		return legacy, nil
	}
	var items []struct {
		Question *string  `json:"question"`
		Options  []string `json:"options"`
	}
	decoder := json.NewDecoder(bytes.NewReader(structured))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&items); err != nil {
		return nil, errors.New("answer_items must be an array of objects with a string question and string options")
	}
	if len(items) == 0 {
		return nil, errors.New("answer_items must not be empty")
	}
	raw := make(map[string]json.RawMessage, len(items))
	for i, item := range items {
		if item.Question == nil {
			return nil, fmt.Errorf("answer_items[%d].question is required", i)
		}
		if _, duplicate := raw[*item.Question]; duplicate {
			return nil, fmt.Errorf("answer_items has duplicate question %q", *item.Question)
		}
		if len(item.Options) == 0 {
			return nil, fmt.Errorf("answer_items[%d].options must contain at least one string", i)
		}
		if ix.Kind != proto.IxScreen {
			for _, q := range ix.Questions {
				if q.Question != *item.Question || len(q.Options) == 0 {
					continue
				}
				for j, option := range item.Options {
					label := optionLabel(q, option)
					valid := false
					for _, offered := range q.Options {
						if label == offered.Label {
							valid = true
							break
						}
					}
					if !valid {
						return nil, fmt.Errorf("%q is not one of %q's options: %s", label, q.Question, OptionLabels(q))
					}
					item.Options[j] = label
				}
			}
		}
		var encoded json.RawMessage
		var err error
		if ix.Kind == proto.IxScreen {
			if len(item.Options) != 1 {
				return nil, fmt.Errorf("answer_items[%d] takes exactly one option for a terminal dialog", i)
			}
			encoded, err = json.Marshal(item.Options[0])
		} else {
			encoded, err = json.Marshal(item.Options)
		}
		if err != nil {
			return nil, err
		}
		raw[*item.Question] = encoded
	}
	return json.Marshal(raw)
}

// ScreenPick is the option of terminal dialog ix that answers (the dialog's question → a label or a number) or allow
// name: only an option to pick (not a free-text row, not "Chat about this", not the usage-limit question's usage
// credits, which spend the user's money: screen.LimitQuestionSpends), one only.
func ScreenPick(ix proto.Interaction, answers json.RawMessage, allow *bool) (screen.Option, error) {
	d := ix.Dialog
	var choices []string
	for _, o := range d.Options {
		if o.Kind == "" && o.Label != "" {
			choices = append(choices, o.Key+". "+o.Label)
		}
	}
	list := strings.Join(choices, " / ")
	if d.Multi {
		return screen.Option{}, fmt.Errorf("interaction %s is a multi-select terminal question: hand it to the user with ask_escalate, or tell the agent with agent_send", ix.ID)
	}
	var want string
	switch {
	case len(answers) > 0 && string(answers) != "null":
		var raw map[string]json.RawMessage
		if json.Unmarshal(answers, &raw) != nil || len(raw) != 1 {
			return screen.Option{}, fmt.Errorf("answers takes one entry for a terminal dialog: %q → one of its options (%s)", d.Question, list)
		}
		for k, v := range raw {
			if d.Question != "" && k != d.Question {
				return screen.Option{}, fmt.Errorf("%q is not the terminal dialog's question; it asks %q", k, d.Question)
			}
			if json.Unmarshal(v, &want) != nil {
				return screen.Option{}, fmt.Errorf("%q takes one option label or number: %s", d.Question, list)
			}
		}
	case allow != nil:
		prefix := "no"
		if *allow {
			prefix = "yes"
		}
		for _, o := range d.Options {
			if l := strings.ToLower(strings.TrimSpace(o.Label)); o.Kind == "" && (l == prefix || strings.HasPrefix(l, prefix+",") || strings.HasPrefix(l, prefix+" ")) {
				return o, nil
			}
		}
		return screen.Option{}, fmt.Errorf("interaction %s has no yes/no option for allow: name one in answers (%q → %s)", ix.ID, d.Question, list)
	default:
		return screen.Option{}, fmt.Errorf("answers is required for a terminal dialog: %q → one of its options (%s)", d.Question, list)
	}
	want = strings.TrimSpace(unquoted(want))
	for _, o := range d.Options {
		if o.Kind != "" || o.Label == "" {
			continue
		}
		if want == o.Label || want == o.Key || want == o.Key+". "+o.Label || strings.EqualFold(want, o.Label) {
			if screen.LimitQuestionSpends(d, o) {
				// Claude Code's usage-limit question stays with the supervisor for its choices that wait; this one
				// spends the user's money, so it is theirs alone.
				return screen.Option{}, fmt.Errorf("%q spends the user's money (usage credits): only the user picks it; pick a choice that waits, or hand it to them with ask_escalate", o.Label)
			}
			return o, nil
		}
	}
	return screen.Option{}, fmt.Errorf("%q is not one of %q's options: %s", want, d.Question, list)
}

// Answers checks a question's answers against the questions themselves: every question answered, by the
// wording it was asked, with options it offers (an option written out with its description counts as its label,
// optionLabel). A multi-select takes several labels and becomes the app's own form, "A, B". A question without
// offered options takes exactly one nonempty text answer, preserved as written.
func Answers(ix proto.Interaction, args json.RawMessage) (map[string]string, error) {
	var raw map[string]json.RawMessage
	if len(args) == 0 || json.Unmarshal(args, &raw) != nil {
		return nil, fmt.Errorf("answers is required: an object of question → option label")
	}
	asked := map[string]bool{}
	for _, q := range ix.Questions {
		asked[q.Question] = true
	}
	for k := range raw {
		if !asked[k] {
			return nil, fmt.Errorf("%q is not a question this interaction asks; it asks: %s", k, askedQuestions(ix))
		}
	}
	answers := make(map[string]string, len(ix.Questions))
	for _, q := range ix.Questions {
		v, ok := raw[q.Question]
		if !ok {
			return nil, fmt.Errorf("every question needs an answer, %q has none (options: %s)", q.Question, OptionLabels(q))
		}
		if len(q.Options) == 0 {
			var text string
			if json.Unmarshal(v, &text) != nil {
				var texts []string
				if json.Unmarshal(v, &texts) != nil || len(texts) != 1 {
					return nil, fmt.Errorf("%q takes exactly one text answer", q.Question)
				}
				text = texts[0]
			}
			if strings.TrimSpace(text) == "" {
				return nil, fmt.Errorf("%q needs a nonempty text answer", q.Question)
			}
			answers[q.Question] = text
			continue
		}
		var one string
		var many []string
		if json.Unmarshal(v, &many) != nil {
			if json.Unmarshal(v, &one) != nil {
				return nil, fmt.Errorf("%q takes an option label or an array of them (options: %s)", q.Question, OptionLabels(q))
			}
			if !q.MultiSelect {
				answers[q.Question] = optionLabel(q, one)
			} else {
				many = []string{one}
			}
		}
		if many != nil {
			if !q.MultiSelect && len(many) > 1 {
				return nil, fmt.Errorf("%q takes one option; pick one of: %s", q.Question, OptionLabels(q))
			}
			for i, a := range many {
				many[i] = optionLabel(q, a)
			}
			answers[q.Question] = strings.Join(many, ", ")
		}
		if err := CheckOptions(q, answers[q.Question]); err != nil {
			return nil, err
		}
	}
	return answers, nil
}

// splitOptionLabels partitions answer into one or more offered option labels separated by ", ".
// Exact matches against options are checked first and longer labels precede shorter prefixes so
// option labels that contain ", " are preserved instead of split apart.
func splitOptionLabels(options []proto.QuestionOption, answer string) ([]string, bool) {
	if answer == "" {
		for _, o := range options {
			if o.Label == "" {
				return []string{""}, true
			}
		}
		return nil, false
	}
	for _, o := range options {
		if o.Label == answer {
			return []string{answer}, true
		}
	}
	labels := make([]string, 0, len(options))
	seen := make(map[string]bool, len(options))
	for _, o := range options {
		if o.Label == "" || seen[o.Label] {
			continue
		}
		seen[o.Label] = true
		labels = append(labels, o.Label)
	}
	slices.SortFunc(labels, func(a, b string) int {
		if c := cmp.Compare(len(b), len(a)); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	dead := make([]bool, len(answer)+1)
	var picked []string
	var match func(pos int) bool
	match = func(pos int) bool {
		if dead[pos] {
			return false
		}
		for _, label := range labels {
			if !strings.HasPrefix(answer[pos:], label) {
				continue
			}
			next := pos + len(label)
			if next == len(answer) {
				picked = append(picked, label)
				return true
			}
			if strings.HasPrefix(answer[next:], ", ") && match(next+2) {
				picked = append(picked, label)
				return true
			}
		}
		dead[pos] = true
		return false
	}
	if !match(0) {
		return nil, false
	}
	slices.Reverse(picked)
	return picked, true
}

// CheckOptions refuses an answer whose labels are not the question's options, listing them.
func CheckOptions(q proto.Question, answer string) error {
	if picked, ok := splitOptionLabels(q.Options, answer); ok {
		if !q.MultiSelect && len(picked) > 1 {
			return fmt.Errorf("%q takes one option; pick one of: %s", q.Question, OptionLabels(q))
		}
		return nil
	}
	if !q.MultiSelect {
		return fmt.Errorf("%q is not one of %q's options: %s", answer, q.Question, OptionLabels(q))
	}
	offered := map[string]bool{}
	for _, o := range q.Options {
		offered[o.Label] = true
	}
	for _, label := range strings.Split(answer, ", ") {
		if !offered[label] {
			return fmt.Errorf("%q is not one of %q's options: %s", label, q.Question, OptionLabels(q))
		}
	}
	return fmt.Errorf("%q is not one of %q's options: %s", answer, q.Question, OptionLabels(q))
}

// optionLabel is the label of the option answer names: answer itself when it is a label. The delegation input lists
// an option as "label：description" (prompts/agents/delegate_input.md), and a model sometimes copies the whole line
// (#3929), so an answer that writes out exactly one option, its label and then its own description, is that option's
// label too: with "：", ":" or a dash between them, or the description in brackets, and spaces or quotes around the
// label or the whole answer. Anything else, the model's own words after a label or text that reads as two options,
// comes back as it is, for CheckOptions to refuse.
func optionLabel(q proto.Question, answer string) string {
	for _, o := range q.Options {
		if o.Label == answer {
			return answer
		}
	}
	label := ""
	for _, o := range q.Options {
		if !writesOut(answer, o) {
			continue
		}
		if label != "" && label != o.Label {
			return answer
		}
		label = o.Label
	}
	if label == "" {
		return answer
	}
	return label
}

// labelSeparators may come between an option's label and its description; a longer one before its prefix.
var labelSeparators = []string{"——", "--", "：", ":", "—", "–", "－", "-"} // i18n-ignore: punctuation matched in a model's answer

// descBrackets may hold the description after an option's label.
var descBrackets = [][2]string{{"（", "）"}, {"(", ")"}} // i18n-ignore: punctuation matched in a model's answer

// labelQuotes may wrap an option's label, or a whole answer.
var labelQuotes = [][2]string{{`"`, `"`}, {"'", "'"}, {"`", "`"}, {"“", "”"}, {"‘", "’"}, {"「", "」"}, {"『", "』"}} // i18n-ignore: punctuation matched in a model's answer

// writesOut: answer is option o written out, its label alone or followed by its own description.
func writesOut(answer string, o proto.QuestionOption) bool {
	label := strings.TrimSpace(o.Label)
	if label == "" {
		return false
	}
	s := unquoted(answer)
	if s == label {
		return true
	}
	desc := plainDescription(o.Description)
	if desc == "" {
		return false
	}
	rest, ok := cutLabel(s, label)
	if !ok {
		return false
	}
	rest = strings.TrimSpace(rest)
	for _, sep := range labelSeparators {
		if d, ok := strings.CutPrefix(rest, sep); ok {
			return plainDescription(d) == desc
		}
	}
	for _, b := range descBrackets {
		if d, ok := strings.CutPrefix(rest, b[0]); ok {
			d, ok = strings.CutSuffix(d, b[1])
			return ok && plainDescription(d) == desc
		}
	}
	return false
}

// unquoted is s without the spaces and quotes around it.
func unquoted(s string) string {
	s = strings.TrimSpace(s)
	for again := true; again; {
		again = false
		for _, p := range labelQuotes {
			if len(s) > len(p[0])+len(p[1]) && strings.HasPrefix(s, p[0]) && strings.HasSuffix(s, p[1]) {
				s, again = strings.TrimSpace(s[len(p[0]):len(s)-len(p[1])]), true
				break
			}
		}
	}
	return s
}

// cutLabel is what follows label at the start of s, the label bare or in quotes.
func cutLabel(s, label string) (string, bool) {
	if rest, ok := strings.CutPrefix(s, label); ok {
		return rest, true
	}
	for _, p := range labelQuotes {
		if rest, ok := strings.CutPrefix(s, p[0]+label+p[1]); ok {
			return rest, true
		}
	}
	return "", false
}

// plainDescription is an option's description as compared: its words one space apart, no full stop at the end.
func plainDescription(s string) string {
	return strings.TrimRight(strings.Join(strings.Fields(s), " "), "。.") // i18n-ignore: punctuation matched in a model's answer
}

// OptionLabels lists the labels of the options offered by q.
func OptionLabels(q proto.Question) string {
	labels := make([]string, len(q.Options))
	for i, o := range q.Options {
		labels[i] = o.Label
	}
	return strings.Join(labels, ", ")
}

func askedQuestions(ix proto.Interaction) string {
	qs := make([]string, len(ix.Questions))
	for i, q := range ix.Questions {
		qs[i] = q.Question
	}
	return strings.Join(qs, "; ")
}
