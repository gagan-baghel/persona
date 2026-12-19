package taskworkspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/nwverse/persona/server/internal/modapi"
)

// errOwnerWordsTriageValue is the Check error, which the model reads: English. The approval card's line (Describe) is
// in the owner's language, through the host's catalog (Prompts().Translate; the module reaches Persona only through
// modapi, TestModulesUseOnlyTheSPI).
var errOwnerWordsTriageValue = errors.New("Use true or false, or null to restore the default (off).")

func ownerWordsTriageSetting(prompts modapi.PromptPort) modapi.Setting {
	check := func(proposed json.RawMessage) (json.RawMessage, error) {
		value := bytes.Trim(proposed, " \t\r\n")
		switch string(value) {
		case "true", "false":
			return value, nil
		case "null":
			return nil, nil
		default:
			return nil, errOwnerWordsTriageValue
		}
	}
	return modapi.Setting{
		Key: modapi.OwnerWordsTriageEnabledKey,
		Value: func(stored json.RawMessage) json.RawMessage {
			value, _ := check(stored)
			if value == nil {
				return json.RawMessage("false")
			}
			return value
		},
		Check: check,
		Describe: func(value json.RawMessage, lang string) string {
			if string(value) == "true" {
				return prompts.Translate(lang, "assistant-settings_tool.owner_words_triage_on", nil)
			}
			return prompts.Translate(lang, "assistant-settings_tool.owner_words_triage_off", nil)
		},
	}
}

// errOwnerWordsTriageEvery is the interval's Check error, which the model reads: English, as errOwnerWordsTriageValue.
var errOwnerWordsTriageEvery = fmt.Errorf("Use whole minutes from %d to %d, or null to restore the default (%d).",
	modapi.OwnerWordsTriageEveryLeast, modapi.OwnerWordsTriageEveryMost, modapi.OwnerWordsTriageEveryDefault)

// ownerWordsTriageEveryMinutes is the interval in force for what is stored: the default when nothing valid is.
func ownerWordsTriageEveryMinutes(stored json.RawMessage) int {
	if minutes, ok := modapi.OwnerWordsTriageEveryMinutes(stored); ok {
		return minutes
	}
	return modapi.OwnerWordsTriageEveryDefault
}

// ownerWordsTriageEverySetting is the longest a pending line waits for a round of the triage (#28876), as the core
// shows and changes it; the triage reads the stored value at each check (docs/assistant/owner-utterances.md "Triage").
func ownerWordsTriageEverySetting(prompts modapi.PromptPort) modapi.Setting {
	return modapi.Setting{
		Key: modapi.OwnerWordsTriageEveryKey,
		Value: func(stored json.RawMessage) json.RawMessage {
			return json.RawMessage(strconv.Itoa(ownerWordsTriageEveryMinutes(stored)))
		},
		Check: func(proposed json.RawMessage) (json.RawMessage, error) {
			if string(bytes.TrimSpace(proposed)) == "null" {
				return nil, nil
			}
			minutes, ok := modapi.OwnerWordsTriageEveryMinutes(proposed)
			if !ok {
				return nil, errOwnerWordsTriageEvery
			}
			return json.RawMessage(strconv.Itoa(minutes)), nil
		},
		Describe: func(value json.RawMessage, lang string) string {
			return prompts.Translate(lang, "assistant-settings_tool.owner_words_triage_every_line",
				map[string]any{"minutes": strconv.Itoa(ownerWordsTriageEveryMinutes(value))})
		},
	}
}
