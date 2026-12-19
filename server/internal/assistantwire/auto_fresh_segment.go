package assistantwire

import (
	"bytes"
	"errors"
	"fmt"
)

// AutoFreshSegmentEnabled is the optional enabled override. Its zero value inherits the saved or file setting.
type AutoFreshSegmentEnabled uint8

const (
	AutoFreshSegmentEnabledUnset AutoFreshSegmentEnabled = iota
	AutoFreshSegmentEnabledOff
	AutoFreshSegmentEnabledOn
)

// MarshalJSON keeps the boolean representation. AutoFreshSegmentPatch omits the unset value.
func (e AutoFreshSegmentEnabled) MarshalJSON() ([]byte, error) {
	switch e {
	case AutoFreshSegmentEnabledUnset:
		return []byte("null"), nil
	case AutoFreshSegmentEnabledOff:
		return []byte("false"), nil
	case AutoFreshSegmentEnabledOn:
		return []byte("true"), nil
	}
	return nil, fmt.Errorf("invalid automatic chat section enabled state %d", e)
}

// UnmarshalJSON reads a boolean override or null to inherit.
func (e *AutoFreshSegmentEnabled) UnmarshalJSON(data []byte) error {
	switch string(bytes.TrimSpace(data)) {
	case "null":
		*e = AutoFreshSegmentEnabledUnset
	case "false":
		*e = AutoFreshSegmentEnabledOff
	case "true":
		*e = AutoFreshSegmentEnabledOn
	default:
		return errors.New("auto_fresh_segment.enabled must be a boolean or null")
	}
	return nil
}

// AutoFreshSegmentPatch carries the named overrides saved by PUT /assistant.
// An absent field inherits the saved override or the manager's configuration.
type AutoFreshSegmentPatch struct {
	Enabled        AutoFreshSegmentEnabled `json:"enabled,omitempty"`
	IdleMinutes    *int                    `json:"idle_minutes,omitempty"`
	MinCompactions *int                    `json:"min_compactions,omitempty"`
	MaxItems       *int                    `json:"max_items,omitempty"`
	MaxTokens      *int64                  `json:"max_tokens,omitempty"`
}

// AutoFreshSegmentValues are the effective options the owner can edit.
type AutoFreshSegmentValues struct {
	Enabled        bool  `json:"enabled"`
	IdleMinutes    int   `json:"idle_minutes"`
	MinCompactions int   `json:"min_compactions"`
	MaxItems       int   `json:"max_items"`
	MaxTokens      int64 `json:"max_tokens"`
}

// AutoFreshSegmentSettings is the /assistant response with effective values, defaults, and bounds.
type AutoFreshSegmentSettings struct {
	AutoFreshSegmentValues
	IdleMinutesDefault    int   `json:"idle_minutes_default"`
	IdleMinutesMin        int   `json:"idle_minutes_min"`
	IdleMinutesMax        int   `json:"idle_minutes_max"`
	MinCompactionsDefault int   `json:"min_compactions_default"`
	MinCompactionsMax     int   `json:"min_compactions_max"`
	MaxItemsDefault       int   `json:"max_items_default"`
	MaxItemsMax           int   `json:"max_items_max"`
	MaxTokensDefault      int64 `json:"max_tokens_default"`
	MaxTokensMax          int64 `json:"max_tokens_max"`
}
