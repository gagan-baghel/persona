package decisionformat

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestCardActionsNumberedChoicesPreserveOriginalLabels(t *testing.T) {
	options := []assistantwire.TodoDecisionOption{
		{Label: "Proceed with the proposed schedule after confirming the dependency"},
		{Label: "Keep the schedule open while the team checks the remaining dependency"},
		{Label: "Move the target date after everyone reviews the downstream changes"},
		{Label: "Ask the reviewer for an updated estimate before choosing a date"},
	}
	for _, tc := range []struct {
		lang   i18n.Lang
		prefix string
	}{
		{i18n.En, "Option "},
		{i18n.ZhHans, "选项 "},
		{i18n.Ja, "選択肢 "},
	} {
		t.Run(string(tc.lang), func(t *testing.T) {
			const todoID = "example-todo"
			actions := CardActions(tc.lang, todoID, options[0].Label, options, []string{"decide_yourself"})
			if len(actions) != 4 || actions[0]["type"] != botcard.Primary || actions[3]["tag"] != "overflow" {
				t.Fatalf("want a recommendation, two choice buttons and overflow, got %v", actions)
			}
			for i, option := range options[1:] {
				button := actions[i+1]
				value := button["behaviors"].([]any)[0].(map[string]any)["value"]
				event := map[string]any{"tag": button["tag"], "value": value}
				caption := button["text"]
				if button["tag"] == "overflow" {
					item := button["options"].([]any)[0].(map[string]any)
					caption, event["option"] = item["text"], item["value"]
				}
				if got, want := caption.(assistantwire.BotCardText).Content, tc.prefix+strconv.Itoa(i+2); got != want {
					t.Errorf("caption = %q, want %q", got, want)
				}
				raw, err := json.Marshal(map[string]any{"action": event})
				if err != nil {
					t.Fatal(err)
				}
				var callback botcard.CardAction
				if err := json.Unmarshal(raw, &callback); err != nil {
					t.Fatal(err)
				}
				if callback.Str("a") != "accept" || callback.Str("id") != todoID || callback.Str("opt") != option.Label {
					t.Errorf("callback = %v, want accept for %q", callback.Action.Value, option.Label)
				}
			}
		})
	}
}
