package taskapp

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// CheckTodoAnswer refuses a body that is not one answer: more than one of option, response, text and outcome, words
// that are only space, a response or an outcome of no known kind, or a receipt that does not go with an undo.
func CheckTodoAnswer(in assistantwire.TodoAskAnswer, ownerResponses []string, decisionTextMax int) error {
	given := 0
	for _, v := range []string{in.Option, in.Response, in.Text, in.Outcome} {
		if v != "" {
			given++
		}
	}
	switch {
	case given > 1:
		return errors.New("give one of option, response, text and outcome")
	case in.Text != "" && strings.TrimSpace(in.Text) == "":
		return errors.New("text is empty")
	case utf8.RuneCountInString(strings.TrimSpace(in.Text)) > decisionTextMax: // kept whole with the decisions, or refused
		return errors.New("text is longer than 4000 characters")
	case in.Response != "" && !slices.Contains(ownerResponses, in.Response):
		return errors.New("response must be decide_yourself, not_what_i_asked or explain_first")
	case in.Outcome != "" && !slices.Contains(assistantwire.TodoAskAnswerOutcomes, in.Outcome):
		return errors.New("outcome must be later, decline or undo")
	case (in.Outcome == assistantwire.TodoAskAnswerOutcomeUndo) != (in.Receipt != ""):
		return errors.New("undo takes the receipt the decline answered, and only undo takes one")
	}
	return nil
}
