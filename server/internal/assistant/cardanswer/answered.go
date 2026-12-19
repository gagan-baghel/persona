package cardanswer

import (
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

const (
	answeredTextMax  = 4000  // one question or answer
	answeredTotalMax = 12000 // all of a record's items together
	answeredItemsMax = 20
)

// FeedBody is the record of card ix, which the user dealt with as r says, in l (the language the user had when they
// answered): the summary line, every question with its answer, and, when the assistant answered for the user, by
// whom and why. The root's answered.go appends it to the conversation of the card's task.
func FeedBody(l i18n.Lang, ix proto.Interaction, r proto.Resolution) assistantwire.FeedAnsweredBody {
	body := assistantwire.FeedAnsweredBody{Question: Question(l, ix), Answer: Answer(l, ix, r), Items: answeredItems(l, ix, r)}
	if r.AnsweredBy == proto.AnsweredByAssistant {
		body.By, body.Reason = r.AnsweredBy, r.Reason
		if r.Reason != "" {
			body.Answer = textfmt.Clip(Text(l, "by_assistant_because", i18n.Args{"answer": body.Answer, "reason": textfmt.OneLine(r.Reason)}), LineMax)
		} else {
			body.Answer = textfmt.Clip(Text(l, "by_assistant", i18n.Args{"answer": body.Answer}), LineMax)
		}
	}
	return body
}

// questionAnswers pairs a question card's questions with the answers, in the card's order (proto.QuestionAnswers).
func questionAnswers(ix proto.Interaction, r proto.Resolution) []assistantwire.FeedAnsweredItem {
	var out []assistantwire.FeedAnsweredItem
	for _, qa := range proto.QuestionAnswers(ix, r) {
		out = append(out, assistantwire.FeedAnsweredItem{Question: qa.Question, Answer: qa.Answer})
	}
	return out
}

// answeredItems is the record in full: each question with its answer, newlines kept, within the length limits.
func answeredItems(l i18n.Lang, ix proto.Interaction, r proto.Resolution) []assistantwire.FeedAnsweredItem {
	var items []assistantwire.FeedAnsweredItem
	switch {
	case len(ix.Questions) > 0 || len(r.Answers) > 0:
		answers := questionAnswers(ix, r)
		got := map[string]string{}
		for _, a := range answers {
			got[a.Question] = a.Answer
		}
		for _, q := range ix.Questions {
			a, ok := got[q.Question]
			switch {
			case r.Dismiss:
				a = Text(l, "dismissed")
			case !ok:
				a = Text(l, "not_answered")
			}
			items = append(items, assistantwire.FeedAnsweredItem{Question: q.Question, Answer: a})
		}
		for _, a := range answers[min(len(answers), countAnswered(ix, got)):] {
			items = append(items, a) // answers to questions the card does not list
		}
	case ix.Kind == proto.IxPlan:
		q := Text(l, "approve_plan")
		if p := strings.TrimSpace(ix.Plan); p != "" {
			q = Text(l, "approve_this_plan", i18n.Args{"plan": p})
		}
		items = append(items, assistantwire.FeedAnsweredItem{Question: q, Answer: DecisionAnswer(l, ix, r)})
	case ix.Kind == proto.IxScreen:
		items = append(items, assistantwire.FeedAnsweredItem{Question: ScreenQuestion(l, ix), Answer: ScreenAnswerText(l, ix, r)})
	case ix.Kind == proto.IxElicitation:
		items = append(items, assistantwire.FeedAnsweredItem{Question: ElicitationQuestion(l, ix), Answer: ElicitationAnswer(l, ix, r)})
	default: // a permission, or anything else a card asks
		items = append(items, assistantwire.FeedAnsweredItem{Question: PermissionQuestion(l, ix), Answer: DecisionAnswer(l, ix, r)})
	}
	return fitAnswered(items)
}

// countAnswered is how many of the card's own questions have an answer (they come first in questionAnswers).
func countAnswered(ix proto.Interaction, got map[string]string) int {
	n := 0
	for _, q := range ix.Questions {
		if _, ok := got[q.Question]; ok {
			n++
		}
	}
	return n
}

// fitAnswered keeps a record within its limits: each text clipped, the items stopping where the total runs out.
func fitAnswered(items []assistantwire.FeedAnsweredItem) []assistantwire.FeedAnsweredItem {
	left := answeredTotalMax
	var out []assistantwire.FeedAnsweredItem
	for _, it := range items {
		if left <= 0 || len(out) == answeredItemsMax {
			break
		}
		q := textfmt.Clip(strings.TrimSpace(it.Question), min(answeredTextMax, left))
		left -= utf8.RuneCountInString(q)
		a := textfmt.Clip(strings.TrimSpace(it.Answer), max(0, min(answeredTextMax, left)))
		if a == "…" {
			a = ""
		}
		left -= utf8.RuneCountInString(a)
		out = append(out, assistantwire.FeedAnsweredItem{Question: q, Answer: a})
	}
	return out
}
