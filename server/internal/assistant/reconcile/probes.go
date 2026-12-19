package reconcile

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// PRFact is an already cached forge observation. SnapshotProbe implementations never fetch from a forge or network.
type PRFact = assistantwire.ReconcilePRFact
type Snapshot = assistantwire.ReconcileTodoSnapshot
type Protection = assistantwire.ReconcileProtection

type SnapshotProbe func(ctx context.Context, row db.TodoRow) (Snapshot, error)

// CloseFunc is the root's existing autoDoneTodo path. closeGuard runs under the normal todo writer boundary immediately
// before the database close, so reconcile can revalidate dynamic protection without holding a database transaction.
type CloseFunc func(ctx context.Context, todoID, doneReason string, workSince time.Time, closeGuard db.TodoProtectionGuard) (bool, error)

// probe accepts only the pr_merged built-in. Satisfied blockers and machine recovery are wake-up signals, never proof
// that the downstream task completed, so neither has an evidence-probe path here or in the owner confirmation handler.
func (r *Reconciler) probe(ctx context.Context, row db.TodoRow) (Evidence, bool) {
	if r.snapshot == nil {
		return Evidence{Grade: GradeC}, false
	}
	snapshot, err := r.snapshot(ctx, row)
	if err != nil {
		return Evidence{Grade: GradeC}, false
	}
	facts, err := r.completePRFacts(ctx, row.ID, snapshot.PR)
	if err != nil || len(facts) == 0 {
		return Evidence{Grade: GradeC}, false
	}
	blocked, err := r.prCompletionBlocked(ctx, row.ID, snapshot)
	if err != nil || blocked {
		return Evidence{Grade: GradeC}, false
	}
	return mergedPREvidence(row, facts)
}

// completePRFacts takes the union of the in-memory PR list and persisted follow-ups before judging completion. Dedup is
// by normalized URL; newer observations win, ties and timestamp-less conflicts fail closed to the non-merged state.
func (r *Reconciler) completePRFacts(ctx context.Context, todoID string, memory []PRFact) ([]PRFact, error) {
	persisted, err := r.store.ListTodoPRMergeObservations(ctx, todoID)
	if err != nil {
		return nil, err
	}
	byURL := map[string]PRFact{}
	for _, fact := range memory {
		mergePRFact(byURL, fact)
	}
	for _, observation := range persisted {
		fact := PRFact{URL: observation.URL, State: assistantwire.ReconcilePRState(observation.State)}
		if observation.ObservedAt != nil {
			fact.ObservedAt = *observation.ObservedAt
		}
		mergePRFact(byURL, fact)
	}
	keys := make([]string, 0, len(byURL))
	for key := range byURL {
		keys = append(keys, key)
	}
	// Sorting keeps evidence IDs stable across map and cold-start iteration order.
	slices.Sort(keys)
	facts := make([]PRFact, 0, len(keys))
	for _, key := range keys {
		facts = append(facts, byURL[key])
	}
	return facts, nil
}

func normalizePRURL(raw string) string { return strings.TrimRight(strings.TrimSpace(raw), "/") }

func barePRRef(f PRFact) bool {
	return strings.TrimSpace(string(f.State)) == "" && !f.Merged && f.ObservedAt.IsZero()
}

func mergePRFact(byURL map[string]PRFact, fact PRFact) {
	fact.URL = normalizePRURL(fact.URL)
	if fact.URL == "" {
		return
	}
	key := strings.ToLower(fact.URL)
	previous, exists := byURL[key]
	if !exists {
		byURL[key] = fact
		return
	}
	if barePRRef(fact) {
		return // a bare binding never downgrades a real observation
	}
	if barePRRef(previous) {
		byURL[key] = fact
		return
	}
	if previous.ObservedAt.IsZero() || fact.ObservedAt.IsZero() || previous.ObservedAt.Equal(fact.ObservedAt) {
		// A timestamp-less or simultaneous conflict never upgrades to merged.
		byURL[key] = conservativePRFact(previous, fact)
		return
	}
	if fact.ObservedAt.After(previous.ObservedAt) {
		byURL[key] = fact
	}
}

func conservativePRFact(a, b PRFact) PRFact {
	at := a.ObservedAt
	if b.ObservedAt.After(at) {
		at = b.ObservedAt
	}
	if mergedPRFact(a) && mergedPRFact(b) {
		return PRFact{URL: a.URL, State: "merged", Merged: true, ObservedAt: at}
	}
	fact := a
	if mergedPRFact(a) {
		fact = b
	}
	fact.Merged, fact.ObservedAt = false, at
	if fact.State == "merged" {
		fact.State = "unknown"
	}
	return fact
}

func mergedPRFact(f PRFact) bool {
	return f.Merged || strings.EqualFold(strings.TrimSpace(string(f.State)), "merged")
}

func mergedPREvidence(row db.TodoRow, facts []PRFact) (Evidence, bool) {
	if len(facts) == 0 {
		return Evidence{Grade: GradeC}, false
	}
	refs := make([]string, 0, len(facts))
	observed := time.Time{}
	proof := ""
	for _, fact := range facts {
		ref := normalizePRURL(fact.URL)
		if ref == "" || !mergedPRFact(fact) || fact.ObservedAt.IsZero() || fact.ObservedAt.Before(row.CreatedAt) {
			return Evidence{Grade: GradeC}, false
		}
		refs = append(refs, ref)
		if fact.ObservedAt.After(observed) {
			observed = fact.ObservedAt
		}
		if proof == "" && validHTTPSProof(ref) {
			proof = ref
		}
	}
	return Evidence{Grade: GradeA, Kind: KindPRMerged, Source: "forge_cache", ExternalRef: strings.Join(refs, ","),
		ProofURL: proof, Summary: fmt.Sprintf("All %d associated PR(s) are merged in cached forge state", len(facts)),
		ObservedAt: observed}, true
}

func (r *Reconciler) prCompletionBlocked(ctx context.Context, todoID string, snapshot Snapshot) (bool, error) {
	if snapshot.OpenChildren {
		return true, nil
	}
	blockers, err := r.store.ListTodoBlockersByTodo(ctx, todoID)
	if err != nil {
		return true, err
	}
	for _, blocker := range blockers {
		if blocker.State != db.TodoBlockerStateSatisfied && blocker.State != db.TodoBlockerStateCancelled {
			return true, nil
		}
	}
	return false, nil
}

func autoProtectionFromParts(row db.TodoRow, snapshot Snapshot, blockers []db.TodoBlockerRow) Protection {
	protection := Protection{WhyOwner: snapshot.WhyOwner}
	protection.Protected = row.LifecycleProtected || snapshot.LifecycleProtected ||
		strings.HasPrefix(row.ID, "todo_ask_") || strings.HasPrefix(row.ID, "todo_od_") || snapshot.OutsidePending ||
		snapshot.PendingAccept || snapshot.ReviewState == "user_check" || snapshot.ReviewState == "needs_user" ||
		snapshot.UnverifiedCriteria || snapshot.OpenChildren
	for _, blocker := range blockers {
		if blocker.State == db.TodoBlockerStateActive {
			protection.Protected = true
			break
		}
	}
	return protection
}

// autoProtection always returns a usable result. Snapshot/store failures deliberately become Protected=true so
// the proposal remains available for owner review while auto-close is suppressed.
func (r *Reconciler) autoProtection(ctx context.Context, row db.TodoRow) Protection {
	fail := Protection{Protected: true}
	if r.snapshot == nil {
		return fail
	}
	snapshot, err := r.snapshot(ctx, row)
	if err != nil {
		return fail
	}
	blockers, err := r.store.ListTodoBlockersByTodo(ctx, row.ID)
	if err != nil {
		return fail
	}
	return autoProtectionFromParts(row, snapshot, blockers)
}

func permanentRecipientCode(code int) bool {
	switch code {
	case 311176, 230006, 230013:
		return true
	}
	return false
}
