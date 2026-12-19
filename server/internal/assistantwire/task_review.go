package assistantwire

// ReviewCheck carries a task criterion, its result and the reviewer’s evidence.
// Index is an optional one-based selector resolved before the review is recorded.
type ReviewCheck struct {
	Artifacts []CriterionArtifact `json:"artifacts,omitempty"`
	Criterion string              `json:"criterion"`
	Index     *int                `json:"index,omitempty"`
	Met       bool                `json:"met"`
	Evidence  string              `json:"evidence,omitempty"`
}
