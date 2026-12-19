package assistant

import (
	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/task/gates"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The execution gates' rules live in task/gates. The one-line forwarders and aliases below keep the names the files
// #19908's lane owns (and todo_after_ready.go, held by #24898) call, so those files compile unchanged
// (server/scripts/assistant_extract/gates.map).
type (
	repoGatePR   = gates.RepoPR
	repoGateRepo = gates.Repo
)

func normalizeTodoBlockerPRRef(raw string) string           { return gates.NormalizePRRef(raw) }
func parseBlockedByPRURLs(raw []string) ([]string, error)   { return gates.ParseBlockedByPRs(raw) }
func repoGateOpenNonDraftPR(g *assistantwire.RepoGate) bool { return gates.OpenNonDraftPR(g) }
func repoGateProjection(g *assistantwire.RepoGate) *assistantwire.TodoWait {
	return gates.RepoGateWait(g)
}
func assessRepoDelivery(repos []repoGateRepo) (*assistantwire.RepoGate, []string) {
	return gates.AssessDelivery(repos)
}

// Weakest-link delivery gate states across a to-do's bound Target Repos under todos_v2.
const (
	repoGateBlockedCI       = assistantwire.TodoRepoGateStateBlockedCi
	repoGateBlockedConflict = assistantwire.TodoRepoGateStateBlockedConflict
	repoGateBlockedChanges  = assistantwire.TodoRepoGateStateBlockedChanges
	repoGateAwaitingReview  = assistantwire.TodoRepoGateStateAwaitingReview
	repoGateChecksPending   = assistantwire.TodoRepoGateStateChecksPending
	repoGateMissingPR       = assistantwire.TodoRepoGateStateMissingPr
)

func projectRepoGate(t Todo, bound []repository.TaskRepository) *assistantwire.RepoGate {
	gate := gates.RepoGate(buildRepoGateInputs(t, bound))
	if gate != nil && gate.State == repoGateMissingPR {
		// Keep the target count and missing_pr state. Without a delivery PR there is no blocker to name.
		gate.BlockingRepo = ""
	}
	return gate
}
