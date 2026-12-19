package assistantwire

// First-run scenario preset routes. The manager serves them only when
// OnboardPresetsFeatureKey is enabled.
const (
	RouteOnboardPresets       = "GET /api/v1/assistant/onboard-presets"
	RouteOnboardPresetPreview = "POST /api/v1/assistant/onboard-presets/preview"
	RouteOnboardPresetApply   = "POST /api/v1/assistant/onboard-presets/apply"
	OnboardPresetsFeatureKey  = "assistant.onboard_presets"
)

func init() {
	Routes = append(Routes, RouteOnboardPresets, RouteOnboardPresetPreview, RouteOnboardPresetApply)
}

// OnboardPresetID identifies one built-in first-run scenario.
type OnboardPresetID string

const (
	OnboardPresetIDDaily        OnboardPresetID = "daily"
	OnboardPresetIDDevelopment  OnboardPresetID = "development"
	OnboardPresetIDMultiMachine OnboardPresetID = "multi_machine"
	OnboardPresetIDReadOnly     OnboardPresetID = "read_only"
)

// Valid reports whether id names a built-in scenario.
func (id OnboardPresetID) Valid() bool {
	switch id {
	case OnboardPresetIDDaily, OnboardPresetIDDevelopment, OnboardPresetIDMultiMachine, OnboardPresetIDReadOnly:
		return true
	default:
		return false
	}
}

// OnboardPresetKey is one setting a scenario may change. No module-switch key
// is a member of this closed set.
type OnboardPresetKey string

const (
	OnboardPresetKeyReadOnlyMode        OnboardPresetKey = "assistant.readonly_mode"
	OnboardPresetKeyWorkspacePreference OnboardPresetKey = "assistant.task_workspace_preference"
	OnboardPresetKeySupervisionMode     OnboardPresetKey = "assistant.auto_supervision_mode"
	OnboardPresetKeyAutopullIdle        OnboardPresetKey = "assistant.autopull_idle_directions"
)

// Valid reports whether key is in the preset write whitelist.
func (key OnboardPresetKey) Valid() bool {
	switch key {
	case OnboardPresetKeyReadOnlyMode, OnboardPresetKeyWorkspacePreference,
		OnboardPresetKeySupervisionMode, OnboardPresetKeyAutopullIdle:
		return true
	default:
		return false
	}
}

// OnboardPresetValueKind distinguishes a text setting from a boolean setting.
type OnboardPresetValueKind string

const (
	OnboardPresetValueText    OnboardPresetValueKind = "text"
	OnboardPresetValueBoolean OnboardPresetValueKind = "boolean"
)

// Valid reports whether kind is known.
func (kind OnboardPresetValueKind) Valid() bool {
	return kind == OnboardPresetValueText || kind == OnboardPresetValueBoolean
}

// OnboardPresetValue is one strongly typed setting value. Text is set exactly
// when Kind is text; Boolean carries the value when Kind is boolean.
type OnboardPresetValue struct {
	Kind    OnboardPresetValueKind `json:"kind"`
	Text    string                 `json:"text,omitempty"`
	Boolean bool                   `json:"boolean,omitempty"`
}

// OnboardPresetText makes a text setting value.
func OnboardPresetText(text string) OnboardPresetValue {
	return OnboardPresetValue{Kind: OnboardPresetValueText, Text: text}
}

// OnboardPresetBoolean makes a boolean setting value.
func OnboardPresetBoolean(value bool) OnboardPresetValue {
	return OnboardPresetValue{Kind: OnboardPresetValueBoolean, Boolean: value}
}

// Valid reports whether the value has exactly one known representation.
func (value OnboardPresetValue) Valid() bool {
	switch value.Kind {
	case OnboardPresetValueText:
		return value.Text != "" && !value.Boolean
	case OnboardPresetValueBoolean:
		return value.Text == ""
	default:
		return false
	}
}

// OnboardPresetSetting pairs a whitelisted key with its desired value.
type OnboardPresetSetting struct {
	Key   OnboardPresetKey   `json:"key"`
	Value OnboardPresetValue `json:"value"`
}

// OnboardPreset is one built-in scenario and every setting it proposes.
type OnboardPreset struct {
	ID       OnboardPresetID        `json:"id"`
	Settings []OnboardPresetSetting `json:"settings"`
}

// OnboardPresetCatalog lists the built-in scenarios in display order.
type OnboardPresetCatalog struct {
	Presets []OnboardPreset `json:"presets"`
}

// OnboardPresetRequest selects a scenario. Changes optionally override values
// for keys already in that scenario; it never extends the write whitelist.
type OnboardPresetRequest struct {
	Preset  OnboardPresetID        `json:"preset"`
	Changes []OnboardPresetSetting `json:"changes,omitempty"`
}

// OnboardPresetDiff is one key whose stored value would change. Before is
// omitted when the setting has no stored value.
type OnboardPresetDiff struct {
	Key    OnboardPresetKey    `json:"key"`
	Before *OnboardPresetValue `json:"before,omitempty"`
	After  OnboardPresetValue  `json:"after"`
}

// OnboardPresetPreview is the complete read-only proposal to approve.
type OnboardPresetPreview struct {
	Preset  OnboardPreset       `json:"preset"`
	Changes []OnboardPresetDiff `json:"changes"`
}

// OnboardPresetApplyResponse returns the approved diff and whether it wrote.
type OnboardPresetApplyResponse struct {
	Preview OnboardPresetPreview `json:"preview"`
	Applied bool                 `json:"applied"`
}
