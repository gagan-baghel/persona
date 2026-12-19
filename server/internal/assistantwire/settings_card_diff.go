package assistantwire

// CardDiff is the optional presentation in a persona_settings approval's tool_input.
// It is never used as approval input or as the proposal's concurrency check.
type CardDiff struct {
	Version int             `json:"version"`
	Labels  CardDiffLabels  `json:"labels"`
	Groups  []CardDiffGroup `json:"groups"`
	Context string          `json:"context,omitempty"`
}

type CardDiffLabels struct {
	Order      string `json:"order"`
	Model      string `json:"model"`
	Effort     string `json:"effort"`
	Permission string `json:"permission"`
	Details    string `json:"details"`
}

type CardDiffGroup struct {
	Title      string          `json:"title"`
	Candidates []CandidateDiff `json:"candidates,omitempty"`
	Fields     []CardDiffField `json:"fields,omitempty"`
	Note       string          `json:"note,omitempty"`
}

type ApprovalModelID string

type CandidateDiff struct {
	Change      string          `json:"change"`
	ChangeLabel string          `json:"change_label"`
	Order       string          `json:"order"`
	Launcher    string          `json:"launcher"`
	Model       string          `json:"model"`
	ModelID     ApprovalModelID `json:"model_id,omitempty"`
	Effort      string          `json:"effort"`
	Permission  string          `json:"permission"`
	Options     string          `json:"options,omitempty"`
}

// An absent After shows a single value, for example an unchanged description.
type CardDiffField struct {
	Label  string  `json:"label"`
	Before string  `json:"before"`
	After  *string `json:"after,omitempty"`
}
