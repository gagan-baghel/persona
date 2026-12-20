package cardpolicy

import (
	"strings"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// WakeContextRunes bounds a wake question or answer excerpt so a long card cannot
// fill the wake context.
const WakeContextRunes = 300

// AskAnswerSummary builds the one-line question/answer summary stored on a relay
// when an ask is answered. It keeps paired choices compact and falls back to the
// single question when the answer carries no structured choices.
func AskAnswerSummary(ix proto.Interaction, r proto.Resolution) (question, answer string) {
	question = textfmt.Clip(textfmt.OneLine(prompts.QuestionLine(ix)), WakeContextRunes)
	var pairs []prompts.AskTodoChoice
	for _, q := range ix.Questions {
		if ans, ok := r.Answers[q.Question]; ok {
			pairs = append(pairs, prompts.AskTodoChoice{
				Question: strings.TrimSpace(q.Question),
				Choice:   strings.TrimSpace(ans),
			})
		}
	}
	if len(pairs) == 0 {
		return question, ""
	}
	if len(ix.Questions) == 1 && len(pairs) == 1 {
		return question, textfmt.Clip(textfmt.OneLine(pairs[0].Choice), WakeContextRunes)
	}
	parts := make([]string, 0, len(pairs))
	for _, p := range pairs {
		parts = append(parts, p.Question+" → "+p.Choice)
	}
	return question, textfmt.Clip(textfmt.OneLine(strings.Join(parts, " / ")), WakeContextRunes)
}

// WakeQA resolves the question/answer text a wake presents, preferring the card's
// stored fields and otherwise parsing the ask-later answer pairs from the relay
// text.
func WakeQA(cardQuestion, cardAnswer, text string) (question, answer string) {
	question = strings.TrimSpace(cardQuestion)
	answer = strings.TrimSpace(cardAnswer)
	if question != "" && answer != "" {
		return question, answer
	}
	pairs := prompts.ParseAskLaterAnswers(text)
	if len(pairs) == 0 {
		return question, answer
	}
	if question == "" {
		qs := make([]string, 0, len(pairs))
		for _, p := range pairs {
			if p.Question != "" {
				qs = append(qs, p.Question)
			}
		}
		question = textfmt.Clip(textfmt.OneLine(strings.Join(qs, " / ")), WakeContextRunes)
	}
	if answer == "" {
		if len(pairs) == 1 {
			answer = textfmt.Clip(textfmt.OneLine(pairs[0].Choice), WakeContextRunes)
		} else {
			parts := make([]string, 0, len(pairs))
			for _, p := range pairs {
				parts = append(parts, p.Question+" → "+p.Choice)
			}
			answer = textfmt.Clip(textfmt.OneLine(strings.Join(parts, " / ")), WakeContextRunes)
		}
	}
	return question, answer
}
