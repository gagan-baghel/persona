package repositorywire

// Delivery evidence node RPCs. They are read-only and optional: an older node answers unknown method, which the
// manager records as unverified rather than as a pass. The verifier executable and its fixed arguments live only in
// the node's trusted local configuration; these calls never carry a command.
const (
	MethodDeliveryGateStatus   = "delivery.gate_status"
	MethodDeliveryCommitExists = "delivery.commit_exists"
)

// DeliveryEvidenceParams names the repository and exact commit. Cwd is the Agent checkout when the manager knows
// it; a node-local verifier may instead supply its own checkout. Repository is the host-independent path (for
// example owner/name), RepositoryURL the canonical repository URL when available.
type DeliveryEvidenceParams struct {
	Repository    string    `json:"repository"`
	RepositoryURL string    `json:"repository_url,omitempty"`
	Commit        CommitOID `json:"commit"`
	Cwd           string    `json:"cwd,omitempty"`
}

// DeliveryGateState is a configured verifier's conclusion for one commit.
type DeliveryGateState string

const (
	DeliveryGatePassed  DeliveryGateState = "passed"
	DeliveryGateFailed  DeliveryGateState = "failed"
	DeliveryGatePending DeliveryGateState = "pending"
	DeliveryGateUnknown DeliveryGateState = "unknown"
)

// Valid reports whether s is a state the manager may interpret.
func (s DeliveryGateState) Valid() bool {
	switch s {
	case DeliveryGatePassed, DeliveryGateFailed, DeliveryGatePending, DeliveryGateUnknown:
		return true
	}
	return false
}

// DeliveryGateStatusResult is one bounded verifier observation. Output is a clipped, untrusted excerpt.
type DeliveryGateStatusResult struct {
	State    DeliveryGateState `json:"state"`
	Summary  string            `json:"summary,omitempty"`
	Output   string            `json:"output,omitempty"`
	URL      string            `json:"url,omitempty"`
	Verifier string            `json:"verifier,omitempty"`
}

// DeliveryCommitExistsResult says whether Commit resolves to a commit in the selected checkout. FullSHA is the
// resolved immutable id, HeadSHA the checkout's current HEAD and Origin its canonical local/remote origin when known.
type DeliveryCommitExistsResult struct {
	Exists  bool      `json:"exists"`
	FullSHA CommitOID `json:"full_sha,omitempty"`
	HeadSHA CommitOID `json:"head_sha,omitempty"`
	Origin  string    `json:"origin,omitempty"`
}
