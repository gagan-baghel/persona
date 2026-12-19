// Package changelogwire defines the Hub's What's New HTTP responses.
//
//persona:layer contract
package changelogwire

import "encoding/json"

type SummaryStatus string

const (
	Cached   SummaryStatus = "cached"
	Fallback SummaryStatus = "fallback"
	Empty    SummaryStatus = "empty"
)

type ChangeKind string

const (
	UnknownKind ChangeKind = ""
	Feature     ChangeKind = "feature"
	Fix         ChangeKind = "fix"
	Performance ChangeKind = "performance"
	Improvement ChangeKind = "improvement"
)

// Valid reports whether the kind is one the Hub can produce.
func (k ChangeKind) Valid() bool {
	switch k {
	case Feature, Fix, Performance, Improvement:
		return true
	default:
		return false
	}
}

// UnmarshalJSON maps a newer peer's kind to UnknownKind.
func (k *ChangeKind) UnmarshalJSON(raw []byte) error {
	var name string
	if err := json.Unmarshal(raw, &name); err != nil {
		return err
	}
	value := ChangeKind(name)
	if !value.Valid() {
		value = UnknownKind
	}
	*k = value
	return nil
}

type Action string

const (
	Toggle       Action = "toggle"
	OpenSettings Action = "open_settings"
)

type Response struct {
	HeadSHA              string        `json:"head_sha"`
	SinceSHA             string        `json:"since_sha"`
	Locale               string        `json:"locale"`
	HasUserFacingChanges bool          `json:"has_user_facing_changes"`
	SummaryStatus        SummaryStatus `json:"summary_status"`
	SummaryPending       bool          `json:"summary_pending"`
	Truncated            bool          `json:"truncated"`
	Highlights           []Highlight   `json:"highlights"`
	Changes              []Change      `json:"changes"`
	AutoPopupEnabled     bool          `json:"auto_popup_enabled"`
}

type Highlight struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	PRNumber    int    `json:"pr_number,omitempty"`
	PRURL       string `json:"pr_url,omitempty"`
	TryIt       *TryIt `json:"try_it,omitempty"`
}

type Change struct {
	Kind     ChangeKind `json:"kind"`
	Title    string     `json:"title"`
	PRNumber int        `json:"pr_number,omitempty"`
	PRURL    string     `json:"pr_url,omitempty"`
}

type TryIt struct {
	Action       Action       `json:"action"`
	SettingKey   string       `json:"setting_key"`
	SettingsPath string       `json:"settings_path"`
	Enabled      SettingState `json:"enabled,omitzero"`
}

type Preference struct {
	AutoPopupEnabled bool `json:"auto_popup_enabled"`
}
