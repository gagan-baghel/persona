package assistantwire

import "time"

// DeliveryVerificationSchemaVersion is the additive review-time evidence report.
const DeliveryVerificationSchemaVersion = 1

// DeliveryCheckKind identifies one of the three delivery-claim checks.
type DeliveryCheckKind string

const (
	DeliveryCheckPR     DeliveryCheckKind = "pr"
	DeliveryCheckGate   DeliveryCheckKind = "gate"
	DeliveryCheckCommit DeliveryCheckKind = "commit"
)

// Valid reports whether k is one of the known checks.
func (k DeliveryCheckKind) Valid() bool {
	switch k {
	case DeliveryCheckPR, DeliveryCheckGate, DeliveryCheckCommit:
		return true
	}
	return false
}

// DeliveryCheckStatus is the verification result. Unverified is never a pass.
type DeliveryCheckStatus string

const (
	DeliveryVerified   DeliveryCheckStatus = "verified"
	DeliveryMismatch   DeliveryCheckStatus = "mismatch"
	DeliveryUnverified DeliveryCheckStatus = "unverified"
)

// Valid reports whether s is one of the known results.
func (s DeliveryCheckStatus) Valid() bool {
	switch s {
	case DeliveryVerified, DeliveryMismatch, DeliveryUnverified:
		return true
	}
	return false
}

// DeliveryPRState is the pull request state observed by the code host.
type DeliveryPRState string

const (
	DeliveryPROpen   DeliveryPRState = "open"
	DeliveryPRDraft  DeliveryPRState = "draft"
	DeliveryPRMerged DeliveryPRState = "merged"
	DeliveryPRClosed DeliveryPRState = "closed"
)

// DeliveryGateState is the gate's answer for one exact commit.
type DeliveryGateState string

const (
	DeliveryGatePassed  DeliveryGateState = "passed"
	DeliveryGateFailed  DeliveryGateState = "failed"
	DeliveryGatePending DeliveryGateState = "pending"
	DeliveryGateUnknown DeliveryGateState = "unknown"
)

// DeliveryVerification is the automatic, advisory evidence attached to a result awaiting review. A missing or
// zero report means the task had no delivery target to check. Clients that do not know this type ignore it; the
// supervision message carries the same facts as plain text.
type DeliveryVerification struct {
	SchemaVersion int       `json:"schema_version"`
	CheckedAt     time.Time `json:"checked_at"`
	// Binding identifies the review round or report stretch this observation belongs to. Empty on reports from
	// before binding was recorded; consumers treat an empty binding as usable only when no newer round exists.
	Binding string          `json:"binding,omitempty"`
	Checks  []DeliveryCheck `json:"checks"`
}

// DeliveryCheck is one observed fact and how it compares with the Agent's claim. Reason is a stable machine code;
// Summary is a short English explanation for the supervisor. URL and Source point at the evidence. Output is an
// optional clipped excerpt from an external verifier and must be treated as untrusted data by every reader.
type DeliveryCheck struct {
	Kind        DeliveryCheckKind   `json:"kind"`
	Status      DeliveryCheckStatus `json:"status"`
	Reason      string              `json:"reason,omitempty"`
	Summary     string              `json:"summary"`
	Subject     string              `json:"subject,omitempty"`
	Repository  string              `json:"repository,omitempty"`
	URL         string              `json:"url,omitempty"`
	Source      string              `json:"source,omitempty"`
	PRState     DeliveryPRState     `json:"pr_state,omitempty"`
	GateState   DeliveryGateState   `json:"gate_state,omitempty"`
	Claim       string              `json:"claim,omitempty"`
	Commit      string              `json:"commit,omitempty"`
	FullSHA     string              `json:"full_sha,omitempty"`
	HeadSHA     string              `json:"head_sha,omitempty"`
	MergeCommit string              `json:"merge_commit,omitempty"`
	Output      string              `json:"output,omitempty"`
	ObservedAt  time.Time           `json:"observed_at,omitzero"`
}
