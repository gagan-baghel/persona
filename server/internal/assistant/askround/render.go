package askround

import "github.com/nwverse/persona/server/internal/prompts"

// RenderAnswer renders a question's owner choices with every free-text part sanitized for its transcript.
func RenderAnswer(m prompts.AskTodoAnswer, questions []string, choices []prompts.AskTodoChoice, contextText func(string) string) string {
	for _, q := range questions {
		m.Questions = append(m.Questions, contextText(q))
	}
	for _, c := range choices {
		m.Choices = append(m.Choices, prompts.AskTodoChoice{
			Question: contextText(c.Question), Choice: contextText(c.Choice), Reason: contextText(c.Reason),
		})
	}
	return prompts.RenderAskTodoAnswer(m)
}
