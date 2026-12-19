package assistant

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// A deploy's optional head_oid pins the checked commit, not the build's identity.
// Missing historical pins remain unverified; a renamed build alone cannot invalidate proof.
func (s *Service) observeCriterionDeployment(ctx context.Context, build, hub string, at time.Time) {
	s.todos.mu.RLock()
	tasks := make([]Todo, 0)
	for _, task := range s.todos.todos {
		if task.DoneAt == nil {
			tasks = append(tasks, copyTodoLocked(task))
		}
	}
	s.todos.mu.RUnlock()
	list := s.deployedListFor(hub)
	states := map[string]assistantwire.CriterionObservedState{}
	reads := 0
	for _, task := range tasks {
		for _, artifact := range registeredDeliverables(task) {
			if artifact.Kind != assistantwire.CriterionArtifactKindDeploy || artifact.URL != "" {
				continue
			}
			state, ok := states[artifact.HeadOid]
			if !ok {
				state = "unknown"
				if artifact.HeadOid != "" && list != nil {
					if list.Contains(artifact.HeadOid) {
						state = "included"
					} else if reads < 8 {
						reads++
						call, cancel := context.WithTimeout(ctx, 5*time.Second)
						contains, found, err := s.forge().Contains(call, list.Repository(), artifact.HeadOid, hub)
						cancel()
						if err == nil && found {
							if contains {
								state = "included"
							} else {
								state = "not_in"
							}
						}
					}
				}
				states[artifact.HeadOid] = state
			}
			observation := assistantwire.CriterionArtifact{Kind: artifact.Kind, HeadOid: artifact.HeadOid, CurrentBuild: build, CurrentHeadOid: hub, ObservedState: state, ObservedAt: at.UTC().Format(time.RFC3339Nano)}
			if err := s.recordCriterionObservation(ctx, task.ID, observation); err != nil {
				s.logf("task %s: criterion deployment observation: %v", task.ID, err)
			}
		}
	}
}
