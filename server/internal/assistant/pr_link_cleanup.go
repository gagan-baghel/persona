package assistant

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/todo/topology"
	"github.com/nwverse/persona/server/internal/db"
)

// prLinkRoles indexes normalized PR roles by their normalized URL. Historical empty roles remain delivery.
func prLinkRoles(rows []repository.TaskRepository) map[string]string {
	out := map[string]string{}
	for _, row := range rows {
		for _, link := range row.Links {
			if link.Kind != "pull_request" {
				continue
			}
			if key := normalizePRKey(link.CanonicalURL); key != "" {
				role, _ := repository.NormalizeLinkRole(link.Role)
				out[key] = role
			}
		}
	}
	return out
}

// prLinkEditInput keeps the repository scope of kind/number inputs, which have no canonical URL of their own.
type prLinkEditInput struct {
	repoID string
	link   repository.LinkInput
}

func prLinkEditInputs(repoID string, links []repository.LinkInput) []prLinkEditInput {
	out := make([]prLinkEditInput, 0, len(links))
	for _, link := range links {
		out = append(out, prLinkEditInput{repoID: repoID, link: link})
	}
	return out
}

// prLinkEditDelta compares the saved set before legacy import with the committed set. Explicit reference inputs are
// included even when they are new: they override an older stage mirror. An unbound legacy PR imported during the edit
// is deliberately absent from this delta and must remain untouched.
func prLinkEditDelta(before, after repository.TaskSet, explicit []prLinkEditInput) (removed, lostDelivery map[string]bool) {
	removed, lostDelivery = map[string]bool{}, map[string]bool{}
	oldRoles, newRoles := prLinkRoles(before.Repositories), prLinkRoles(after.Repositories)
	for key, oldRole := range oldRoles {
		newRole, saved := newRoles[key]
		if !saved || oldRole == repository.LinkRoleDelivery && newRole != repository.LinkRoleDelivery {
			removed[key] = true
		}
		if oldRole == repository.LinkRoleDelivery && (!saved || newRole != repository.LinkRoleDelivery) {
			lostDelivery[key] = true
		}
	}
	markReference := func(link repository.TaskLink) {
		role, _ := repository.NormalizeLinkRole(link.Role)
		if link.Kind != "pull_request" || role != repository.LinkRoleReference {
			return
		}
		if key := normalizePRKey(link.CanonicalURL); key != "" {
			removed[key], lostDelivery[key] = true, true
		}
	}
	for _, edit := range explicit {
		in := edit.link
		if in.Role != repository.LinkRoleReference {
			continue
		}
		if in.URL != "" || in.Resolved != nil {
			_, link, err := repository.ParseTaskLinkInput(in)
			if err == nil {
				markReference(link)
				continue
			}
		}
		// Built-in set APIs also accept kind/number, which ParseTaskLinkInput deliberately rejects. The committed set
		// supplies the canonical URL; repository scope prevents equal numbers in different repositories from colliding.
		if in.Kind != "pull_request" || in.Number == "" {
			continue
		}
		for _, row := range after.Repositories {
			if edit.repoID != "" && row.RepoID != edit.repoID {
				continue
			}
			for _, link := range row.Links {
				if link.Kind == in.Kind && link.Number == in.Number {
					markReference(link)
				}
			}
		}
	}
	return removed, lostDelivery
}

// reconcilePRLinkEdit applies the non-transactional follow-up to a committed association edit. The association itself
// stays committed if a later step fails; polling and readiness reuse the same exclusions and retry the cleanup later.
func (s *Service) reconcilePRLinkEdit(ctx context.Context, id string, before, after repository.TaskSet, explicit []prLinkEditInput) {
	removed, lostDelivery := prLinkEditDelta(before, after, explicit)
	if len(removed) == 0 && len(lostDelivery) == 0 {
		return
	}
	err := errors.Join(
		s.pruneTaskStagePRs(ctx, id, removed),
		s.deleteExcludedPRFollowups(ctx, id, removed),
		s.reopenStaleTodoDoneDependents(ctx, id, lostDelivery),
	)
	if err != nil {
		s.logf("task %s: repository-link follow-up cleanup needs retry: %v", id, err)
	}
}

// pruneTaskStagePRs removes only the explicitly removed or demoted PR mirrors, preserving unrelated legacy history.
// The current PR is replaced by the newest remaining earlier PR so its facts and the persisted stage stay aligned.
func (s *Service) pruneTaskStagePRs(ctx context.Context, id string, excluded map[string]bool) error {
	if len(excluded) == 0 {
		return nil
	}
	b := &s.reports
	b.stageWriting.Lock()
	defer b.stageWriting.Unlock()
	b.mu.Lock()
	if !s.loadStagesLocked(ctx) {
		b.mu.Unlock()
		return errors.New("stage ledger could not be read")
	}
	cur := b.stages[id]
	matches := func(raw string) bool { return excluded[normalizePRKey(raw)] }
	changed := matches(cur.PR)
	history := slices.DeleteFunc(slices.Clone(cur.PRs), func(raw string) bool {
		remove := matches(raw)
		changed = changed || remove
		return remove
	})
	facts := maps.Clone(cur.EarlierPRStatus)
	for raw := range facts {
		if matches(raw) {
			delete(facts, raw)
			changed = true
		}
	}
	removedCurrent := matches(cur.PR)
	if cur.Deploy != nil && (matches(cur.Deploy.PR) || removedCurrent) {
		cur.Deploy = nil
		changed = true
	}
	if !changed {
		b.mu.Unlock()
		return nil
	}
	cur.PRs = history
	if removedCurrent {
		cur.PR, cur.PRStatus = "", nil
		if len(cur.PRs) > 0 {
			cur.PR = cur.PRs[len(cur.PRs)-1]
			cur.PRs = cur.PRs[:len(cur.PRs)-1]
			if fact, ok := facts[cur.PR]; ok {
				cp := fact
				cur.PRStatus = &cp
				delete(facts, cur.PR)
			}
		}
		if cur.Delivery != nil && (cur.Delivery.State == deliveryPR || cur.Delivery.State == deliveryMerged) {
			cur.Delivery = nil
		}
		if cur.PR == "" && !cur.Verified && (cur.Stage == "review" || cur.Stage == "merge") {
			cur.Stage = "develop"
		}
	}
	cur.EarlierPRStatus = facts
	cur.Check = clearCheckEvidence(cur.Check)
	cur.pruneDeployments()
	if err := s.keepTodoStageLocked(ctx, id, cur); err != nil {
		b.mu.Unlock()
		return err
	}
	b.mu.Unlock()
	s.publishRuntimeStage(id, cur)
	s.deploy.mu.Lock()
	delete(s.deploy.seen, id)
	s.deploy.mu.Unlock()
	s.todosChanged(ctx)
	return nil
}

func (s *Service) deleteExcludedPRFollowups(ctx context.Context, id string, excluded map[string]bool) error {
	if len(excluded) == 0 {
		return nil
	}
	st := s.prFollowupDB()
	if st == nil {
		return nil
	}
	subs, err := st.ListPRFollowups(ctx)
	if err != nil {
		return err
	}
	var failures error
	for _, sub := range subs {
		if sub.TodoID == id && excluded[normalizePRKey(sub.PRURL)] {
			if err := st.DeletePRFollowup(ctx, sub.ID); err != nil {
				failures = errors.Join(failures, err)
			}
		}
	}
	return failures
}

// todoBlockerResetStore is the narrow production seam for reopening stale satisfied dependency rounds. The DB applies
// its own lifecycle predicates again; the returned IDs are the only rows whose wake markers may be reset.
type todoBlockerResetStore interface {
	todoBlockerStore
	TodoBlockerDependents(context.Context, string) ([]string, error)
	ReopenSatisfiedTodoDoneDependents(context.Context, string, []string, time.Time) ([]string, error)
}

func (s *Service) reopenStaleTodoDoneDependents(ctx context.Context, prerequisiteID string, lostDelivery map[string]bool) error {
	if len(lostDelivery) == 0 {
		return nil
	}
	prerequisite, ok := s.todoNow(prerequisiteID)
	if !ok || prerequisite.DoneAt != nil {
		return nil
	}
	merged, err := s.todoPrerequisiteMergedPRs(ctx, prerequisite)
	if err != nil || len(merged) > 0 {
		return err
	}
	st, ok := s.store().(todoBlockerResetStore)
	if !ok {
		return nil
	}
	dependents, err := st.TodoBlockerDependents(ctx, prerequisiteID)
	if err != nil {
		return err
	}
	var candidates []string
	for _, id := range dependents {
		candidate, ok := s.todoNow(id)
		if !ok || candidate.DoneAt != nil || candidate.Cancelled() || todoHasActiveAgent(candidate) {
			continue
		}
		rows, err := st.ListTodoBlockersByTodo(ctx, id)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(rows, func(row db.TodoBlockerRow) bool {
			return row.Kind == topology.TodoDone && row.LegacyAfter && row.TargetRef == prerequisiteID && row.State == db.TodoBlockerStateSatisfied
		}) {
			candidates = append(candidates, id)
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	reopened, err := st.ReopenSatisfiedTodoDoneDependents(ctx, prerequisiteID, candidates, time.Now().UTC())
	if err != nil {
		return err
	}
	for _, id := range reopened {
		s.resetTodoReadyWake(ctx, id)
	}
	return nil
}
