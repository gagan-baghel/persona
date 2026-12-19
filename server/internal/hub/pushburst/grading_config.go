// grading_config.go holds the pure push-grading configuration model: the three-state Option
// (omitted / explicit null / value), the strict JSON decoding and byte-compatible encoding, the
// owner/extension validation and the base+layer merge that produces the resolved Effective value.
// It has no Hub, Store or I/O dependency; the clock and all persistence stay in the hub root.
package pushburst

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"time"
)

// Option preserves the difference between an omitted field, an explicit null (restore the built-in
// default), and a concrete value. That distinction is needed when an extension layer is merged over
// the owner's base configuration. The exported alias names the unexported shape so the library's
// exported-record ratchet stays at zero while hub root code can still read the three states.
type option[T any] struct {
	Set   bool
	Null  bool
	Value T
}

// Option is the three-state configuration field.
type Option[T any] = option[T]

// IsZero reports whether the field was omitted; encoding/json's omitzero uses it to skip unset options.
func (o option[T]) IsZero() bool { return !o.Set }

// MarshalJSON emits null for an explicit null and the concrete value otherwise. An unset option is
// never marshaled because every field carrying one uses omitzero.
func (o option[T]) MarshalJSON() ([]byte, error) {
	if o.Null {
		return []byte("null"), nil
	}
	return json.Marshal(o.Value)
}

// UnmarshalJSON decodes a concrete value or an explicit null into the option's state.
func (o *option[T]) UnmarshalJSON(raw []byte) error {
	if isGradingNull(raw) {
		*o = option[T]{Set: true, Null: true}
		return nil
	}
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		return err
	}
	*o = option[T]{Set: true, Value: value}
	return nil
}

// Duration is a time.Duration encoded as its Go string form (for example "6h") on the wire.
type Duration time.Duration

// MarshalJSON encodes the duration as the same string the hub's map encoder emitted.
func (d Duration) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Duration(d).String())
}

// UnmarshalJSON parses the duration string.
func (d *Duration) UnmarshalJSON(raw []byte) error {
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return err
	}
	parsed, err := time.ParseDuration(text)
	if err != nil {
		return err
	}
	*d = Duration(parsed)
	return nil
}

type gradingConfig struct {
	Actions           Option[GradingActionsConfig]    `json:"actions,omitzero"`
	Cards             Option[GradingCardsConfig]      `json:"cards,omitzero"`
	DedupExemptLevels Option[[]string]                `json:"dedup_exempt_levels,omitzero"`
	DedupWindow       Option[Duration]                `json:"dedup_window,omitzero"`
	Enabled           Option[bool]                    `json:"enabled,omitzero"`
	MergeHeld         Option[bool]                    `json:"merge_held,omitzero"`
	NotifyUser        Option[GradingNotifyUserConfig] `json:"notify_user,omitzero"`
	Version           int                             `json:"version"`
}

// GradingConfig is the raw owner/extension push-grading configuration.
type GradingConfig = gradingConfig

type actionsConfig struct {
	P0 Option[string] `json:"P0,omitzero"`
	P1 Option[string] `json:"P1,omitzero"`
	P2 Option[string] `json:"P2,omitzero"`
}

// GradingActionsConfig is the per-level action layer.
type GradingActionsConfig = actionsConfig

type notifyConfig struct {
	Main      Option[string] `json:"main,omitzero"`
	Others    Option[string] `json:"others,omitzero"`
	OthersMax Option[string] `json:"others_max,omitzero"`
}

// GradingNotifyUserConfig is the notify_user level layer.
type GradingNotifyUserConfig = notifyConfig

type cardsConfig struct {
	DecisionLevel   Option[string]   `json:"decision_level,omitzero"`
	EscalateReasons Option[[]string] `json:"escalate_reasons,omitzero"`
	HoldAcceptance  Option[bool]     `json:"hold_acceptance,omitzero"`
	HoldConclusions Option[bool]     `json:"hold_conclusions,omitzero"`
	ReportLevel     Option[string]   `json:"report_level,omitzero"`
	SupervisorHold  Option[bool]     `json:"supervisor_hold,omitzero"`
}

// GradingCardsConfig is the card-policy layer.
type GradingCardsConfig = cardsConfig

type gradingActions struct {
	P0 string
	P1 string
	P2 string
}

// GradingActions is the resolved per-level action set; the alias keeps the record uncounted.
type GradingActions = gradingActions

type gradingNotifyUser struct {
	Main      string
	Others    string
	OthersMax string
}

// GradingNotifyUser is the resolved notify_user level set.
type GradingNotifyUser = gradingNotifyUser

type gradingCards struct {
	SupervisorHold  bool
	EscalateReasons []string
	HoldConclusions bool
	HoldAcceptance  bool
	DecisionLevel   string
	ReportLevel     string
}

// GradingCards is the resolved card-policy set.
type GradingCards = gradingCards

type gradingEffective struct {
	Enabled           bool
	Actions           GradingActions
	DedupWindow       time.Duration
	NotifyUser        GradingNotifyUser
	MergeHeld         bool
	DedupExemptLevels []string
	Cards             GradingCards
	By                map[string]string
}

// GradingEffective is the resolved configuration the evaluator and wire projection consume.
type GradingEffective = gradingEffective

// DefaultEffective returns the built-in push-grading defaults and their attribution map.
func DefaultEffective() GradingEffective {
	return GradingEffective{
		Enabled:           true,
		Actions:           GradingActions{P0: "push", P1: "hold", P2: "silence"},
		DedupWindow:       12 * time.Hour,
		NotifyUser:        GradingNotifyUser{Main: "P1", Others: "P1"},
		MergeHeld:         true,
		DedupExemptLevels: []string{"P0"},
		Cards: GradingCards{SupervisorHold: true,
			EscalateReasons: []string{"irreversible", "visible_to_others", "only_owner_knows"},
			HoldConclusions: true, HoldAcceptance: true, DecisionLevel: "P0", ReportLevel: "P1"},
		By: map[string]string{
			"enabled": "default", "actions.P0": "default", "actions.P1": "default", "actions.P2": "default",
			"dedup_window": "default", "notify_user.main": "default", "notify_user.others": "default",
			"notify_user.others_max": "default", "merge_held": "default", "dedup_exempt_levels": "default",
			"dedup_exempt_levels.P0": "floor:F2",
			"cards.supervisor_hold":  "default", "cards.escalate_reasons": "default", "cards.hold_conclusions": "default",
			"cards.hold_acceptance": "default", "cards.decision_level": "default", "cards.report_level": "default",
		},
	}
}

// ParseConfig decodes and strictly checks one raw configuration document.
func ParseConfig(raw []byte) (GradingConfig, error) {
	var cfg GradingConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return GradingConfig{}, err
	}
	return cfg, nil
}

// UnmarshalJSON implements the strict top-level decode: exact field set, no duplicates and version 1.
func (c *gradingConfig) UnmarshalJSON(raw []byte) error {
	*c = gradingConfig{}
	obj, err := decodeGradingObject(raw, "version", "enabled", "actions", "dedup_window", "notify_user", "merge_held", "dedup_exempt_levels", "cards")
	if err != nil {
		return err
	}
	version, ok := obj["version"]
	if !ok || isGradingNull(version) {
		return fmt.Errorf("push grading: version 1 is required")
	}
	if err := json.Unmarshal(version, &c.Version); err != nil || c.Version != 1 {
		return fmt.Errorf("push grading: version must be 1")
	}
	if c.Enabled, err = gradingOption(obj, "enabled", gradingValue[bool]); err != nil {
		return err
	}
	if c.Actions, err = gradingOption(obj, "actions", gradingValue[GradingActionsConfig]); err != nil {
		return err
	}
	if c.DedupWindow, err = gradingOption(obj, "dedup_window", gradingDuration); err != nil {
		return err
	}
	if c.NotifyUser, err = gradingOption(obj, "notify_user", gradingValue[GradingNotifyUserConfig]); err != nil {
		return err
	}
	if c.MergeHeld, err = gradingOption(obj, "merge_held", gradingValue[bool]); err != nil {
		return err
	}
	if c.DedupExemptLevels, err = gradingOption(obj, "dedup_exempt_levels", gradingValue[[]string]); err != nil {
		return err
	}
	if c.Cards, err = gradingOption(obj, "cards", gradingValue[GradingCardsConfig]); err != nil {
		return err
	}
	return nil
}

// UnmarshalJSON implements the strict actions decode.
func (c *actionsConfig) UnmarshalJSON(raw []byte) error {
	*c = actionsConfig{}
	obj, err := decodeGradingObject(raw, "P0", "P1", "P2")
	if err != nil {
		return err
	}
	if c.P0, err = gradingOption(obj, "P0", gradingValue[string]); err != nil {
		return err
	}
	if c.P1, err = gradingOption(obj, "P1", gradingValue[string]); err != nil {
		return err
	}
	if c.P2, err = gradingOption(obj, "P2", gradingValue[string]); err != nil {
		return err
	}
	return nil
}

// UnmarshalJSON implements the strict notify_user decode.
func (c *notifyConfig) UnmarshalJSON(raw []byte) error {
	*c = notifyConfig{}
	obj, err := decodeGradingObject(raw, "main", "others", "others_max")
	if err != nil {
		return err
	}
	if c.Main, err = gradingOption(obj, "main", gradingValue[string]); err != nil {
		return err
	}
	if c.Others, err = gradingOption(obj, "others", gradingValue[string]); err != nil {
		return err
	}
	if c.OthersMax, err = gradingOption(obj, "others_max", gradingValue[string]); err != nil {
		return err
	}
	return nil
}

// UnmarshalJSON implements the strict cards decode.
func (c *cardsConfig) UnmarshalJSON(raw []byte) error {
	*c = cardsConfig{}
	obj, err := decodeGradingObject(raw, "supervisor_hold", "escalate_reasons", "hold_conclusions", "hold_acceptance", "decision_level", "report_level")
	if err != nil {
		return err
	}
	if c.SupervisorHold, err = gradingOption(obj, "supervisor_hold", gradingValue[bool]); err != nil {
		return err
	}
	if c.EscalateReasons, err = gradingOption(obj, "escalate_reasons", gradingValue[[]string]); err != nil {
		return err
	}
	if c.HoldConclusions, err = gradingOption(obj, "hold_conclusions", gradingValue[bool]); err != nil {
		return err
	}
	if c.HoldAcceptance, err = gradingOption(obj, "hold_acceptance", gradingValue[bool]); err != nil {
		return err
	}
	if c.DecisionLevel, err = gradingOption(obj, "decision_level", gradingValue[string]); err != nil {
		return err
	}
	if c.ReportLevel, err = gradingOption(obj, "report_level", gradingValue[string]); err != nil {
		return err
	}
	return nil
}

func gradingOption[T any](obj map[string]json.RawMessage, name string, parse func(json.RawMessage) (T, error)) (Option[T], error) {
	raw, ok := obj[name]
	if !ok {
		return Option[T]{}, nil
	}
	if isGradingNull(raw) {
		return Option[T]{Set: true, Null: true}, nil
	}
	value, err := parse(raw)
	if err != nil {
		return Option[T]{}, fmt.Errorf("push grading: %s: %w", name, err)
	}
	return Option[T]{Set: true, Value: value}, nil
}

func gradingValue[T any](raw json.RawMessage) (T, error) {
	var value T
	err := json.Unmarshal(raw, &value)
	return value, err
}

func gradingDuration(raw json.RawMessage) (Duration, error) {
	var duration Duration
	err := duration.UnmarshalJSON(raw)
	return duration, err
}

// GradingNull reports whether raw is an explicit JSON null after surrounding whitespace.
func GradingNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func isGradingNull(raw json.RawMessage) bool { return GradingNull(raw) }

// DecodeGradingObject strictly decodes one JSON object whose field names are all in allowed,
// rejecting duplicates, unknown fields and trailing JSON values.
func DecodeGradingObject(raw []byte, allowed ...string) (map[string]json.RawMessage, error) {
	return decodeGradingObject(raw, allowed...)
}

func decodeGradingObject(raw []byte, allowed ...string) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	open, err := dec.Token()
	if err != nil || open != json.Delim('{') {
		return nil, fmt.Errorf("push grading: expected an object")
	}
	obj := map[string]json.RawMessage{}
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return nil, err
		}
		name, ok := token.(string)
		if !ok {
			return nil, fmt.Errorf("push grading: expected a field name")
		}
		if _, exists := obj[name]; exists {
			return nil, fmt.Errorf("push grading: duplicate field %s", name)
		}
		if !slices.Contains(allowed, name) {
			return nil, fmt.Errorf("push grading: unknown field %s", name)
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		obj[name] = value
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("push grading: trailing JSON value")
	}
	return obj, nil
}

// Validate checks the resolved-input constraints. extension marks a layer supplied by an extension,
// which may neither switch grading off nor downgrade P0 action.
func (c GradingConfig) Validate(extension bool) error {
	if extension && c.Enabled.Set {
		return fmt.Errorf("push grading: enabled is owner-only")
	}
	if c.Actions.Set && !c.Actions.Null {
		for name, option := range map[string]Option[string]{"P0": c.Actions.Value.P0, "P1": c.Actions.Value.P1, "P2": c.Actions.Value.P2} {
			if !option.Set || option.Null {
				continue
			}
			if !slices.Contains([]string{"push", "hold", "silence"}, option.Value) {
				return fmt.Errorf("push grading: actions.%s must be push, hold or silence", name)
			}
			if extension && name == "P0" && option.Value != "push" {
				return fmt.Errorf("push grading: an extension cannot hold or silence P0")
			}
		}
	}
	if c.DedupWindow.Set && !c.DedupWindow.Null && (time.Duration(c.DedupWindow.Value) < 0 || time.Duration(c.DedupWindow.Value) > 48*time.Hour) {
		return fmt.Errorf("push grading: dedup_window must be between 0s and 48h")
	}
	if c.NotifyUser.Set && !c.NotifyUser.Null {
		for name, option := range map[string]Option[string]{"main": c.NotifyUser.Value.Main, "others": c.NotifyUser.Value.Others, "others_max": c.NotifyUser.Value.OthersMax} {
			if !option.Set || option.Null {
				continue
			}
			if name == "others_max" && option.Value == "" {
				continue
			}
			if !slices.Contains([]string{"P0", "P1", "P2"}, option.Value) {
				return fmt.Errorf("push grading: notify_user.%s must be P0, P1 or P2", name)
			}
		}
	}
	if c.DedupExemptLevels.Set && !c.DedupExemptLevels.Null {
		if err := ValidateGradingStrings(c.DedupExemptLevels.Value, "P0", "P1", "P2"); err != nil {
			return fmt.Errorf("push grading: dedup_exempt_levels: %w", err)
		}
	}
	if c.Cards.Set && !c.Cards.Null {
		if c.Cards.Value.EscalateReasons.Set && !c.Cards.Value.EscalateReasons.Null {
			if err := ValidateGradingStrings(c.Cards.Value.EscalateReasons.Value, "irreversible", "visible_to_others", "only_owner_knows"); err != nil {
				return fmt.Errorf("push grading: cards.escalate_reasons: %w", err)
			}
		}
		for name, option := range map[string]Option[string]{"decision_level": c.Cards.Value.DecisionLevel, "report_level": c.Cards.Value.ReportLevel} {
			if option.Set && !option.Null && !slices.Contains([]string{"P0", "P1", "P2"}, option.Value) {
				return fmt.Errorf("push grading: cards.%s must be P0, P1 or P2", name)
			}
		}
	}
	return nil
}

// ValidateGradingStrings rejects unsupported or duplicated allowed values.
func ValidateGradingStrings(values []string, allowed ...string) error {
	seen := map[string]bool{}
	for _, value := range values {
		if !slices.Contains(allowed, value) {
			return fmt.Errorf("unsupported value %q", value)
		}
		if seen[value] {
			return fmt.Errorf("duplicate value %q", value)
		}
		seen[value] = true
	}
	return nil
}

// Resolve merges the owner base and an extension layer over the built-in defaults and attributes every
// resolved field to its source. A nil layer is skipped. The F2 P0 floor is always applied.
func Resolve(base, layer *GradingConfig, layerSource string) GradingEffective {
	out := DefaultEffective()
	defaults := DefaultEffective()
	apply := func(cfg *GradingConfig, source string) {
		if cfg == nil {
			return
		}
		if cfg.Actions.Set {
			if cfg.Actions.Null {
				out.Actions = defaults.Actions
				for _, field := range []string{"actions.P0", "actions.P1", "actions.P2"} {
					out.By[field] = source
				}
			} else {
				applyGradingScalar(out.By, "actions.P0", cfg.Actions.Value.P0, &out.Actions.P0, defaults.Actions.P0, source)
				applyGradingScalar(out.By, "actions.P1", cfg.Actions.Value.P1, &out.Actions.P1, defaults.Actions.P1, source)
				applyGradingScalar(out.By, "actions.P2", cfg.Actions.Value.P2, &out.Actions.P2, defaults.Actions.P2, source)
			}
		}
		applyGradingDuration(out.By, "dedup_window", cfg.DedupWindow, &out.DedupWindow, defaults.DedupWindow, source)
		if cfg.NotifyUser.Set {
			if cfg.NotifyUser.Null {
				out.NotifyUser = defaults.NotifyUser
				for _, field := range []string{"notify_user.main", "notify_user.others", "notify_user.others_max"} {
					out.By[field] = source
				}
			} else {
				applyGradingScalar(out.By, "notify_user.main", cfg.NotifyUser.Value.Main, &out.NotifyUser.Main, defaults.NotifyUser.Main, source)
				applyGradingScalar(out.By, "notify_user.others", cfg.NotifyUser.Value.Others, &out.NotifyUser.Others, defaults.NotifyUser.Others, source)
				applyGradingScalar(out.By, "notify_user.others_max", cfg.NotifyUser.Value.OthersMax, &out.NotifyUser.OthersMax, defaults.NotifyUser.OthersMax, source)
			}
		}
		applyGradingScalar(out.By, "merge_held", cfg.MergeHeld, &out.MergeHeld, defaults.MergeHeld, source)
		applyGradingSlice(out.By, "dedup_exempt_levels", cfg.DedupExemptLevels, &out.DedupExemptLevels, defaults.DedupExemptLevels, source)
		if cfg.Cards.Set {
			if cfg.Cards.Null {
				out.Cards = defaults.Cards
				for _, field := range []string{"cards.supervisor_hold", "cards.escalate_reasons", "cards.hold_conclusions", "cards.hold_acceptance", "cards.decision_level", "cards.report_level"} {
					out.By[field] = source
				}
			} else {
				applyGradingScalar(out.By, "cards.supervisor_hold", cfg.Cards.Value.SupervisorHold, &out.Cards.SupervisorHold, defaults.Cards.SupervisorHold, source)
				applyGradingSlice(out.By, "cards.escalate_reasons", cfg.Cards.Value.EscalateReasons, &out.Cards.EscalateReasons, defaults.Cards.EscalateReasons, source)
				applyGradingScalar(out.By, "cards.hold_conclusions", cfg.Cards.Value.HoldConclusions, &out.Cards.HoldConclusions, defaults.Cards.HoldConclusions, source)
				applyGradingScalar(out.By, "cards.hold_acceptance", cfg.Cards.Value.HoldAcceptance, &out.Cards.HoldAcceptance, defaults.Cards.HoldAcceptance, source)
				applyGradingScalar(out.By, "cards.decision_level", cfg.Cards.Value.DecisionLevel, &out.Cards.DecisionLevel, defaults.Cards.DecisionLevel, source)
				applyGradingScalar(out.By, "cards.report_level", cfg.Cards.Value.ReportLevel, &out.Cards.ReportLevel, defaults.Cards.ReportLevel, source)
			}
		}
	}
	apply(base, "base")
	apply(layer, layerSource)
	switch {
	case base != nil && base.Enabled.Set && !base.Enabled.Null:
		out.Enabled = base.Enabled.Value
		out.By["enabled"] = "base"
	default:
		out.Enabled = true
		out.By["enabled"] = "default"
	}
	// F2 is a floor, not a preference: configuration may add exemptions but can never remove P0.
	// Keep it first so the resolved value is deterministic.
	if !slices.Contains(out.DedupExemptLevels, "P0") {
		out.DedupExemptLevels = append([]string{"P0"}, out.DedupExemptLevels...)
	}
	out.By["dedup_exempt_levels.P0"] = "floor:F2"
	return out
}

func applyGradingScalar[T any](by map[string]string, field string, option Option[T], destination *T, defaultValue T, source string) {
	if !option.Set {
		return
	}
	if option.Null {
		*destination = defaultValue
	} else {
		*destination = option.Value
	}
	by[field] = source
}

func applyGradingDuration(by map[string]string, field string, option Option[Duration], destination *time.Duration, defaultValue time.Duration, source string) {
	if !option.Set {
		return
	}
	if option.Null {
		*destination = defaultValue
	} else {
		*destination = time.Duration(option.Value)
	}
	by[field] = source
}

func applyGradingSlice(by map[string]string, field string, option Option[[]string], destination *[]string, defaultValue []string, source string) {
	if !option.Set {
		return
	}
	if option.Null {
		*destination = slices.Clone(defaultValue)
	} else {
		*destination = slices.Clone(option.Value)
	}
	by[field] = source
}
