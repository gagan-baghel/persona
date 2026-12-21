package assistantwire

import "github.com/nwverse/persona/server/internal/wireids"

// MethodDeploymentFailure reports a local deployment failure through the reporting node's manager.
const MethodDeploymentFailure = "deployment.failure"

// DeploymentFailureTargetMain asks the manager to wake the owner's main
// conversation instead of a named task supervisor. The manager resolves the
// conversation from its own settings and only accepts the target from the
// machine that routes the main conversation; a script can never name an
// arbitrary recipient.
const DeploymentFailureTargetMain = "main"

// DeploymentFailure is an optional script report. TodoID names an existing task; the manager
// verifies an active Agent binding on the reporting machine before waking its supervisor.
//
// Target is "" (the default task-supervisor route) or DeploymentFailureTargetMain.
// TodoID is ignored when Target is "main".
type DeploymentFailure struct {
	TodoID      wireids.TodoID  `json:"todo_id"`
	Target      string          `json:"target,omitempty"`
	Batch       string          `json:"batch"`
	Stage       string          `json:"stage"`
	Log         string          `json:"log"`
	PRs         []string        `json:"prs,omitempty"`
	Fingerprint string          `json:"fingerprint"`
	Summary     string          `json:"summary"`
	Skip        *DeploymentSkip `json:"skip,omitempty"`
}

type DeploymentSkipReason string

const (
	DeploymentMainConflict    DeploymentSkipReason = "main_conflict"
	DeploymentBatchConflict   DeploymentSkipReason = "batch_conflict"
	DeploymentCombinedBuild   DeploymentSkipReason = "combined_build"
	DeploymentStackDependency DeploymentSkipReason = "stack_dependency"
)

// DeploymentSkip is a local source disposition. The manager finds its own
// recipient through the canonical PR link and the recorded deployment wait.
type DeploymentSkip struct {
	CanonicalURL string               `json:"canonical_url"`
	Head         string               `json:"head"`
	Reason       DeploymentSkipReason `json:"reason"`
	Files        []string             `json:"files,omitempty"`
	Blockers     []string             `json:"blockers,omitempty"`
	ObservedAt   string               `json:"observed_at"`
}
