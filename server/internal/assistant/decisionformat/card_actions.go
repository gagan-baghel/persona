package decisionformat

import (
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
)

// CardActions builds Feishu decision actions using the numbers in the card's
// option list. Callbacks retain the original choice label.
func CardActions(l i18n.Lang, todoID, recommend string, options []assistantwire.TodoDecisionOption, responses []string) []botcard.Button {
	var buttons []botcard.Button
	var menu []botcard.MenuItem
	if recommend != "" {
		buttons = append(buttons, botcard.Btn(i18n.T(l, "assistant-reports.verdict_take"), botcard.Primary, map[string]any{"a": "accept", "id": todoID}))
	}
	for i, option := range options {
		if i == 0 && recommend != "" && option.Label == recommend {
			continue
		}
		label := i18n.T(l, "assistant-reports.decision_pick_option", i18n.Args{"n": i + 1})
		if len(buttons) < 3 {
			buttons = append(buttons, botcard.Btn(label, botcard.Default, map[string]any{"a": "accept", "id": todoID, "opt": option.Label}))
			continue
		}
		menu = append(menu, botcard.MenuItem{Label: label, Value: map[string]any{"opt": option.Label}})
	}
	for _, response := range responses {
		menu = append(menu, botcard.MenuItem{Label: i18n.T(l, "assistant-reports.decision_response_"+response), Value: map[string]any{"resp": response}})
	}
	return append(buttons, botcard.Overflow(map[string]any{"a": "accept", "id": todoID}, menu...))
}
