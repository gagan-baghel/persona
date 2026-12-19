package assistantwire

// TaskEstimateEvidence says what the plan knew when it chose this estimate.
// It exposes counts and groups, without private machine or repository names.
type TaskEstimateEvidence struct {
	Minutes     int    `json:"minutes"`
	SampleCount int    `json:"sample_count"`
	Cohort      string `json:"cohort"`
}
