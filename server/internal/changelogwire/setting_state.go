package changelogwire

import (
	"bytes"
	"fmt"
)

// SettingState represents an unset, disabled, or enabled setting. An unset state is omitted in changelog objects.
type SettingState uint8

const (
	SettingStateUnset SettingState = iota
	SettingStateDisabled
	SettingStateEnabled
)

// SettingStateFor converts a setting's known Boolean value to its wire state.
func SettingStateFor(enabled bool) SettingState {
	if enabled {
		return SettingStateEnabled
	}
	return SettingStateDisabled
}

func (s SettingState) MarshalJSON() ([]byte, error) {
	switch s {
	case SettingStateEnabled:
		return []byte("true"), nil
	case SettingStateDisabled:
		return []byte("false"), nil
	case SettingStateUnset:
		return []byte("null"), nil
	default:
		return nil, fmt.Errorf("invalid changelog setting state %d", s)
	}
}

func (s *SettingState) UnmarshalJSON(raw []byte) error {
	switch string(bytes.TrimSpace(raw)) {
	case "true":
		*s = SettingStateEnabled
	case "false":
		*s = SettingStateDisabled
	case "null":
		*s = SettingStateUnset
	default:
		return fmt.Errorf("changelog setting state must be a JSON boolean or null")
	}
	return nil
}
