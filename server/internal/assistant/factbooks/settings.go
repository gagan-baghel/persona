package factbooks

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// ParseConfigs strict-decodes the assistant.factbooks setting value (the whole list) and cleans/validates it. The
// outer settings boundary uses DisallowUnknownFields so a misspelled field fails the approval write.
func ParseConfigs(raw json.RawMessage) ([]assistantwire.FactbookConfig, error) {
	var in []assistantwire.FactbookConfig
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return nil, err
	}
	return CleanConfigs(in)
}

// SameConfigs reports whether the saved and parsed lists are equal after normalization.
func SameConfigs(before, after []assistantwire.FactbookConfig) bool {
	return reflect.DeepEqual(before, after)
}

// SlugList renders the configured slugs for approval-card messages, using the localized "none" word for an empty list.
func SlugList(lang i18n.Lang, books []assistantwire.FactbookConfig) string {
	if len(books) == 0 {
		return i18n.T(lang, "assistant-settings_tool.none")
	}
	names := make([]string, 0, len(books))
	for _, c := range books {
		names = append(names, c.Slug)
	}
	return strings.Join(names, ", ")
}

// UnchangedSummary is the assistant-facing summary when a set writes the same list.
func UnchangedSummary(lang i18n.Lang) string {
	return i18n.T(lang, "assistant-settings_tool.factbooks_unchanged")
}

// ChangeCardText is the localized before → after text for the owner approval card.
func ChangeCardText(lang i18n.Lang, before, after []assistantwire.FactbookConfig) string {
	return i18n.T(lang, "assistant-settings_tool.change_factbooks",
		i18n.Args{"before": SlugList(lang, before), "after": SlugList(lang, after)})
}

// SavedMessage is the localized confirmation after the setting is applied.
func SavedMessage(lang i18n.Lang, value []assistantwire.FactbookConfig) string {
	return i18n.T(lang, "assistant-settings_tool.factbooks_saved", i18n.Args{"value": SlugList(lang, value)})
}

// BadSettingsError wraps a parse/validation failure with the localized settings-tool error key.
func BadSettingsError(err error) error {
	return i18n.Err("assistant-settings_tool.bad_factbooks", i18n.Args{"err": err.Error()})
}
