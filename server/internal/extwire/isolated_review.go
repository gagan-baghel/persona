package extwire

import "github.com/nwverse/persona/server/internal/wireids"

type WebBundleReviewModelID string

type WebBundleReviewerSelection struct {
	Provider string `json:"provider"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
}

type WebBundleReviewModel struct {
	ID            WebBundleReviewModelID `json:"id"`
	Name          string                 `json:"name,omitempty"`
	Efforts       []string               `json:"efforts,omitempty"`
	DefaultEffort string                 `json:"default_effort,omitempty"`
	NoEffort      bool                   `json:"no_effort,omitempty"`
	Default       bool                   `json:"default,omitempty"`
}

type WebBundleReviewOption struct {
	WebBundleReviewerSelection
	Label     string                 `json:"label"`
	Default   bool                   `json:"default,omitempty"`
	Agent     string                 `json:"agent,omitempty"`
	Direct    bool                   `json:"direct,omitempty"`
	MachineID wireids.MachineID      `json:"machine_id,omitempty"`
	Models    []WebBundleReviewModel `json:"models,omitempty"`
}
