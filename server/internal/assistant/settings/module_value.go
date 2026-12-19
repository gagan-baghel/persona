package settings

import (
	"bytes"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
)

// ModuleChangeText is the approval card's line for a change to module setting m: its card template (cardKey, in
// assistant-settings_tool) with the values before and after as m describes them, all in l.
func ModuleChangeText(l i18n.Lang, cardKey string, m modapi.Setting, before, after json.RawMessage) string {
	return i18n.T(l, "assistant-settings_tool."+cardKey, i18n.Args{"before": m.Describe(before, string(l)), "after": m.Describe(after, string(l))})
}

// ModuleValue is a module's stored JSON. A null decodes to nil so an unset value can be omitted from settings.
type ModuleValue json.RawMessage

func (v ModuleValue) MarshalJSON() ([]byte, error) {
	if len(v) == 0 {
		return []byte("null"), nil
	}
	return json.RawMessage(v).MarshalJSON()
}

func (v *ModuleValue) UnmarshalJSON(data []byte) error {
	if string(bytes.TrimSpace(data)) == "null" {
		*v = nil
		return nil
	}
	*v = append(ModuleValue(nil), data...) // never reuse bytes another copy of the settings might hold
	return nil
}
