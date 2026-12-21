package assistantwire

// MemoryDreamProposalFingerprint identifies the exact proposal content admitted by a regression report.
type MemoryDreamProposalFingerprint string

// MemoryDreamRegressionPromptVersion identifies the prompt used for a recorded replay.
type MemoryDreamRegressionPromptVersion string

// MemoryDreamRegressionModelVersion identifies the model used for a recorded replay.
type MemoryDreamRegressionModelVersion string

// MemoryDreamRegressionStatus is the verified outcome of a replay, never an approval decision by itself.
type MemoryDreamRegressionStatus string

const (
	MemoryDreamRegressionStatusPass       MemoryDreamRegressionStatus = "pass"
	MemoryDreamRegressionStatusFail       MemoryDreamRegressionStatus = "fail"
	MemoryDreamRegressionStatusUnverified MemoryDreamRegressionStatus = "unverified"
)

// Valid reports whether v is a known regression status.
func (v MemoryDreamRegressionStatus) Valid() bool {
	switch v {
	case MemoryDreamRegressionStatusPass, MemoryDreamRegressionStatusFail, MemoryDreamRegressionStatusUnverified:
		return true
	default:
		return false
	}
}

// MemoryDreamRegressionBinding ties a recorded response to one proposal and one execution configuration.
type MemoryDreamRegressionBinding struct {
	ProposalFingerprint MemoryDreamProposalFingerprint     `json:"proposal_fingerprint"`
	PromptVersion       MemoryDreamRegressionPromptVersion `json:"prompt_version"`
	ModelVersion        MemoryDreamRegressionModelVersion  `json:"model_version"`
}

// MemoryDreamRegressionRecordedResponse is one replay input. Its masked output is never copied into a report.
type MemoryDreamRegressionRecordedResponse struct {
	CaseID         MemoryDreamRegressionID      `json:"case_id"`
	Binding        MemoryDreamRegressionBinding `json:"binding"`
	OutputMasked   string                       `json:"output_masked"`
	HardBlockCodes []string                     `json:"hard_block_codes,omitempty"`
}

// MemoryDreamRegressionReport contains only aggregate results and the binding that produced them.
type MemoryDreamRegressionReport struct {
	Binding         MemoryDreamRegressionBinding `json:"binding"`
	Status          MemoryDreamRegressionStatus  `json:"status"`
	PassCount       int                          `json:"pass"`
	FailCount       int                          `json:"fail"`
	UnverifiedCount int                          `json:"unverified"`
	ExecutableCount int                          `json:"executable_count"`
	HardBlockCount  int                          `json:"hard_block_count"`
}

// MemoryDreamRegressionReportBook persists immutable reports for a proposal and execution binding.
type MemoryDreamRegressionReportBook struct {
	Reports []MemoryDreamRegressionReport `json:"reports,omitempty"`
}
