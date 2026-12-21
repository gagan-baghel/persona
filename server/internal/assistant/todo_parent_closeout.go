package assistant

import (
	"context"
	"maps"
	"sort"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
)

// Deterministic parent to-do closeout wake (#13100).
// When every real part_of child of an open parent to-do (with no active Agent) reaches a terminal state (done,
// cancelled, or start_failed), emit one durable, idempotent parent_closeout wake to the parent's owning conversation
// (Main chat or Leader, never the background supervisor), reporting each child's actual outcome. Plain personal to-dos
// are never silently auto-completed.

const parentCloseoutWakesKey = "assistant.parent_closeout_wakes"

type parentCloseoutWakeMarker struct {
	Key    string    `json:"key"`
	Target string    `json:"target,omitempty"`
	At     time.Time `json:"at"`
}

type concernClosedChildren struct {
	Key      string                        `json:"key"`
	Children []prompts.ParentCloseoutChild `json:"children"`
}

func isOutsideDecisionTodo(id string) bool { return strings.HasPrefix(id, "todo_od_") }

// isPlainPersonalTodo reports whether t has no owning conversation, plan, or supervision ledger (made by hand).
func isPlainPersonalTodo(t Todo) bool {
	return strings.TrimSpace(t.Origin) == "" && strings.TrimSpace(t.PlanID) == "" && t.Supervision == nil
}

// parentCloseoutKey is the canonical idempotency key for parent's terminal child set, outcomes, and reopen generations.
func parentCloseoutKey(parent Todo, children []Todo) string {
	ids := make([]string, 0, len(children))
	for _, c := range children {
		entry := c.ID
		switch {
		case c.Cancelled():
			entry += ":cancelled"
		case c.StartError != "":
			entry += ":start_failed"
		}
		if c.ReopenedAt != nil && !c.ReopenedAt.IsZero() {
			entry += "@reopen:" + c.ReopenedAt.UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano)
		}
		ids = append(ids, entry)
	}
	sort.Strings(ids)
	key := "children:" + strings.Join(ids, ",")
	if parent.ReopenedAt != nil && !parent.ReopenedAt.IsZero() {
		key += "@reopen:" + parent.ReopenedAt.UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano)
	}
	return key
}

// childDeliveryPRs returns the deduplicated merged/delivery PR URLs for a child to-do.
func (s *Service) childDeliveryPRs(ctx context.Context, child Todo) ([]string, error) {
	delivery, err := s.todoDeliveryPRs(ctx, child)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, u := range append(s.observedMergedPRs(ctx, child, delivery), delivery...) {
		u = strings.TrimSpace(u)
		if k := normalizePRKey(u); k != "" && !seen[k] {
			seen[k] = true
			out = append(out, u)
		}
	}
	return out, nil
}

func parentCloseoutChildOutcome(c Todo) (string, string) {
	if c.Cancelled() {
		reason := strings.TrimSpace(c.CancelledReason)
		if reason == "" {
			reason = strings.TrimSpace(c.DoneReason)
		}
		if reason == "" && c.Supervision != nil {
			for i := len(c.Supervision.Reviews) - 1; i >= 0; i-- {
				if r := c.Supervision.Reviews[i]; r.Verdict == reviewCancelled && strings.TrimSpace(r.Note) != "" {
					reason = strings.TrimSpace(r.Note)
					break
				}
			}
		}
		return prompts.ParentCloseoutOutcomeCancelled, clip(reason, 300)
	}
	if c.StartError != "" {
		return prompts.ParentCloseoutOutcomeStartFailed, clip(strings.TrimSpace(c.StartError), 300)
	}
	return prompts.ParentCloseoutOutcomeDone, clip(strings.TrimSpace(c.DoneReason), 300)
}

// checkParentCloseoutReady reports whether parent is an open to-do with no active Agent whose real part_of children
// (at least one) have all reached a terminal state (done, cancelled, or start_failed).
// A non-nil error indicates a transient repository-store read failure while collecting child delivery PRs.
func (s *Service) checkParentCloseoutReady(ctx context.Context, parent Todo) ([]Todo, []prompts.ParentCloseoutChild, bool, error) {
	if parent.DoneAt != nil || parent.Cancelled() || parent.StartError != "" ||
		isAskTodo(parent.ID) || isOutsideDecisionTodo(parent.ID) || todoHasActiveAgent(parent) {
		return nil, nil, false, nil
	}
	children := s.realPartOfChildren(parent)
	if len(children) == 0 {
		return nil, nil, false, nil
	}
	for _, c := range children {
		if c.DoneAt == nil && !c.Cancelled() && c.StartError == "" {
			return nil, nil, false, nil
		}
	}
	out := make([]prompts.ParentCloseoutChild, 0, len(children))
	for _, c := range children {
		prs, err := s.childDeliveryPRs(ctx, c)
		if err != nil {
			return nil, nil, false, err
		}
		outcome, summary := parentCloseoutChildOutcome(c)
		out = append(out, prompts.ParentCloseoutChild{
			ID: c.ID, Title: c.Title, PRs: prs, Outcome: outcome, Summary: summary,
		})
	}
	return children, out, true, nil
}

// realPartOfChildren returns parent's real children, excluding synthetic ask and outside-decision rows.
func (s *Service) realPartOfChildren(parent Todo) []Todo {
	s.todos.mu.RLock()
	var children []Todo
	for _, t := range s.todos.todos {
		if t.PartOf != parent.ID || t.ID == parent.ID || isAskTodo(t.ID) || isOutsideDecisionTodo(t.ID) {
			continue
		}
		children = append(children, copyTodoLocked(t))
	}
	s.todos.mu.RUnlock()
	sort.Slice(children, func(i, j int) bool {
		if !children[i].CreatedAt.Equal(children[j].CreatedAt) {
			return children[i].CreatedAt.Before(children[j].CreatedAt)
		}
		return children[i].ID < children[j].ID
	})
	return children
}

// parentCloseoutSupervisor resolves the owning conversation (Main chat or Leader, never the background supervisor)
// for parent's closeout wake. A parent owned by a task leader agent returns "" so leaderRoute delivers to that agent.
func (s *Service) parentCloseoutSupervisor(ctx context.Context, cfg Settings, parent Todo, children []Todo) string {
	if parent.isConcern() {
		return cfg.Main
	}
	isLiveConversation := func(id string) bool {
		if id == "" || id == cfg.Main || id == cfg.BackgroundSupervisor || s.isLeaderRef(id) {
			return false
		}
		if s.supervisionRoleOf(ctx, id).IsLeader() {
			return true
		}
		if m := s.directionMachine(ctx, cfg, id); m != "" {
			if c, ok := s.session(ctx, m, id); ok && c.Assistant {
				return true
			}
		}
		return false
	}
	if sup := supervisorOf(parent); sup != "" {
		if s.isLeaderRef(sup) {
			return ""
		}
		if isLiveConversation(sup) || sup == cfg.Main {
			return sup
		}
	}
	if orig := parent.Origin; orig != "" && (isLiveConversation(orig) || orig == cfg.Main) {
		return orig
	}
	var sharedLeader string
	ambiguous := false
	for _, c := range children {
		lead := ""
		if sup := supervisorOf(c); s.supervisionRoleOf(ctx, sup).IsLeader() {
			lead = sup
		} else if s.supervisionRoleOf(ctx, c.Origin).IsLeader() {
			lead = c.Origin
		}
		if lead == "" {
			continue
		}
		if sharedLeader == "" {
			sharedLeader = lead
		} else if sharedLeader != lead {
			ambiguous = true
			break
		}
	}
	if sharedLeader != "" && !ambiguous {
		return sharedLeader
	}
	return cfg.Main
}

// pendingConcernCloseout reports whether a pending signal carries the evidence being queued.
func (s *Service) pendingConcernCloseout(todoID string, covers func(superviseSignal) bool) bool {
	b := &s.supervise
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, g := range b.pending {
		if g.Todo == todoID && covers(g) {
			return true
		}
	}
	return false
}

// loadParentCloseoutWakesLocked loads durable wake markers once per Service lifetime.
// s.todos.parentCloseoutMu must be held.
func (s *Service) loadParentCloseoutWakesLocked(ctx context.Context) error {
	b := &s.todos
	if !b.parentCloseoutWakesLoaded {
		if st := s.store(); st != nil {
			loaded := map[string]parentCloseoutWakeMarker{}
			if _, err := st.Setting(ctx, parentCloseoutWakesKey, &loaded); err != nil {
				return err
			}
			b.parentCloseoutWakes = loaded
		}
		b.parentCloseoutWakesLoaded = true
	}
	if b.parentCloseoutWakes == nil {
		b.parentCloseoutWakes = map[string]parentCloseoutWakeMarker{}
	}
	return nil
}

// parentCloseoutWakeRecorded reports whether parent todoID already has a persisted wake marker for key.
func (s *Service) parentCloseoutWakeRecorded(ctx context.Context, todoID, key string) (bool, error) {
	b := &s.todos
	b.parentCloseoutMu.Lock()
	defer b.parentCloseoutMu.Unlock()
	if err := s.loadParentCloseoutWakesLocked(ctx); err != nil {
		return false, err
	}
	m, ok := b.parentCloseoutWakes[todoID]
	return ok && m.Key == key, nil
}

// recordParentCloseoutWakes persists parent closeout wake markers without cross-path recursion.
func (s *Service) recordParentCloseoutWakes(ctx context.Context, wakes []superviseSignal) {
	if len(wakes) == 0 {
		return
	}
	b := &s.todos
	b.parentCloseoutMu.Lock()
	defer b.parentCloseoutMu.Unlock()
	if err := s.loadParentCloseoutWakesLocked(ctx); err != nil {
		s.logf("parent_closeout: load wake markers: %v", err)
		return
	}
	next, now, changed := maps.Clone(b.parentCloseoutWakes), time.Now().UTC(), false
	for _, g := range wakes {
		if cur, ok := next[g.Todo]; !ok || cur.Key != g.Key {
			next[g.Todo], changed = parentCloseoutWakeMarker{Key: g.Key, Target: g.To, At: now}, true
		}
	}
	if !changed {
		return
	}
	if st := s.store(); st != nil {
		if err := st.PutSetting(ctx, parentCloseoutWakesKey, next); err != nil {
			s.logf("parent_closeout: persist wake markers: %v", err)
			return
		}
	}
	b.parentCloseoutWakes = next
}

// parentCloseoutTold persists idempotent wake markers for delivered or durably queued sigParentCloseout signals.
func (s *Service) parentCloseoutTold(ctx context.Context, list []superviseSignal) {
	var wakes []superviseSignal
	for _, g := range legacyTodoSignals(list) {
		if g.Kind == sigParentCloseout && g.Todo != "" && g.Key != "" {
			wakes = append(wakes, g)
		}
	}
	s.recordParentCloseoutWakes(ctx, wakes)
}

// pruneParentCloseoutWakes removes wake markers for closed or deleted parents.
func (s *Service) pruneParentCloseoutWakes(ctx context.Context) {
	b := &s.todos
	b.parentCloseoutMu.Lock()
	defer b.parentCloseoutMu.Unlock()
	if err := s.loadParentCloseoutWakesLocked(ctx); err != nil || len(b.parentCloseoutWakes) == 0 {
		if err != nil {
			s.logf("parent_closeout: load wake markers for prune: %v", err)
		}
		return
	}
	var remove []string
	b.mu.RLock()
	if b.loaded {
		for id := range b.parentCloseoutWakes {
			if t := b.todos[id]; t == nil || t.DoneAt != nil {
				remove = append(remove, id)
			}
		}
	}
	b.mu.RUnlock()
	if len(remove) == 0 {
		return
	}
	next := maps.Clone(b.parentCloseoutWakes)
	for _, id := range remove {
		delete(next, id)
	}
	if st := s.store(); st != nil {
		if err := st.PutSetting(ctx, parentCloseoutWakesKey, next); err != nil {
			s.logf("parent_closeout: prune wake markers: %v", err)
			return
		}
	}
	b.parentCloseoutWakes = next
}

// clearSentParentCloseout removes in-memory sent markers for sigParentCloseout signals dropped before delivery.
func (s *Service) clearSentParentCloseout(list []superviseSignal) {
	b := &s.supervise
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, g := range list {
		if g.Kind == sigParentCloseout && b.sent[g.id()] == g.Key {
			delete(b.sent, g.id())
		}
	}
}

// resetParentCloseoutWake clears pending/sent in-memory parent_closeout signals, durable markers, and
// task-bound supervision dedup fingerprints when todoID (or a part_of child of a parent) is reopened.
func (s *Service) resetParentCloseoutWake(ctx context.Context, todoID string) {
	todoID = strings.TrimSpace(todoID)
	if todoID == "" {
		return
	}
	ids := []string{todoID}
	if t, ok := s.todoNow(todoID); ok && strings.TrimSpace(t.PartOf) != "" && t.PartOf != todoID {
		ids = append(ids, strings.TrimSpace(t.PartOf))
	}
	b := &s.supervise
	b.mu.Lock()
	for _, id := range ids {
		sigID := superviseSignal{Todo: id, Kind: sigParentCloseout}.id()
		delete(b.pending, sigID)
		delete(b.sent, sigID)
	}
	b.mu.Unlock()

	tb := &s.todos
	tb.parentCloseoutMu.Lock()
	if err := s.loadParentCloseoutWakesLocked(ctx); err != nil {
		s.logf("parent_closeout: load wake markers for reset (%s): %v", todoID, err)
	} else {
		next, changed := maps.Clone(tb.parentCloseoutWakes), false
		for _, id := range ids {
			if _, ok := next[id]; ok {
				delete(next, id)
				changed = true
			}
		}
		if changed {
			if st := s.store(); st == nil {
				tb.parentCloseoutWakes = next
			} else if err := st.PutSetting(ctx, parentCloseoutWakesKey, next); err != nil {
				s.logf("parent_closeout: clear wake marker for %s: %v", todoID, err)
			} else {
				tb.parentCloseoutWakes = next
			}
		}
	}
	tb.parentCloseoutMu.Unlock()

	for _, id := range ids {
		s.clearParentCloseoutDedup(ctx, id)
	}
}

// maybeEmitParentCloseout evaluates parent and, if all part_of children are terminal and not already woken for this
// child-outcome set, queues one sigParentCloseout supervision signal for its owning conversation.
func (s *Service) maybeEmitParentCloseout(ctx context.Context, parent Todo) {
	children, _, ready, err := s.checkParentCloseoutReady(ctx, parent)
	if err != nil || !ready {
		return
	}
	key := parentCloseoutKey(parent, children)
	if recorded, err := s.parentCloseoutWakeRecorded(ctx, parent.ID, key); err != nil || recorded {
		if err != nil {
			s.logf("parent_closeout: check wake marker for %s: %v", parent.ID, err)
		}
		return
	}
	cfg := s.settings(ctx)
	g := superviseSignal{Todo: parent.ID, Kind: sigParentCloseout, Key: key, To: s.parentCloseoutSupervisor(ctx, cfg, parent, children)}
	if parent.isConcern() {
		g.GenerationKey = concernGeneration(parent)
		if delivery, err := s.todoDeliveryPRs(ctx, parent); err == nil {
			for _, u := range delivery {
				if facts, ok := todoObservedPRState(parent, u); ok && strings.EqualFold(facts.State, "merged") {
					g.MergedPRs = append(g.MergedPRs, u)
				}
			}
		}
	}
	if err := s.enqueueTodoWake(ctx, g); err != nil {
		s.logf("parent_closeout: queue wake for %s: %v", parent.ID, err)
	}
}

// evaluateParentCloseoutForChild checks the part_of parent of terminal childID.
func (s *Service) evaluateParentCloseoutForChild(ctx context.Context, childID string) {
	childID = strings.TrimSpace(childID)
	if childID == "" || isAskTodo(childID) || isOutsideDecisionTodo(childID) {
		return
	}
	// The same terminal transition may be the covering task of a covered-by relation (#31238): emit its look-back.
	s.evaluateCoveredByForTarget(ctx, childID)
	child, ok := s.todoNow(childID)
	if !ok || strings.TrimSpace(child.PartOf) == "" || child.PartOf == child.ID {
		return
	}
	if parent, ok := s.todoNow(child.PartOf); ok {
		s.maybeEmitParentCloseout(ctx, parent)
	}
}

// sweepParentCloseout reconciles open parent to-dos on startup / supervision sweeps so wakes lost before delivery
// are recovered while already-delivered wakes stay suppressed by their persisted markers.
func (s *Service) sweepParentCloseout(ctx context.Context) {
	if s.ensureTodosLoaded(ctx) != nil {
		return
	}
	s.pruneParentCloseoutWakes(ctx)
	s.todos.mu.RLock()
	parentIDs := map[string]bool{}
	for _, t := range s.todos.todos {
		if t.PartOf != "" && t.PartOf != t.ID && !isAskTodo(t.ID) && !isOutsideDecisionTodo(t.ID) {
			parentIDs[t.PartOf] = true
		}
	}
	var parents []Todo
	for id := range parentIDs {
		if p := s.todos.todos[id]; p != nil && p.DoneAt == nil {
			parents = append(parents, copyTodoLocked(p))
		}
	}
	s.todos.mu.RUnlock()
	sort.Slice(parents, func(i, j int) bool { return parents[i].ID < parents[j].ID })
	for _, p := range parents {
		s.maybeEmitParentCloseout(ctx, p)
	}
}

// parentCloseoutDigestEntry builds and revalidates a sigParentCloseout supervision entry at delivery time.
func (s *Service) parentCloseoutDigestEntry(ctx context.Context, g superviseSignal, web string) (prompts.SuperviseEntry, bool, bool) {
	t, ok := s.todoNow(g.Todo)
	if !ok || t.DoneAt != nil || len(g.MergedPRs) > 0 && !t.isConcern() {
		return prompts.SuperviseEntry{}, false, false
	}
	children, promptChildren, ready, err := s.checkParentCloseoutReady(ctx, t)
	if err != nil {
		return prompts.SuperviseEntry{}, false, true
	}
	if !ready || parentCloseoutKey(t, children) != g.Key {
		return prompts.SuperviseEntry{}, false, false
	}
	var doneWhen []string
	if t.Supervision != nil {
		doneWhen = t.Supervision.DoneWhen
	}
	lang := answerLanguage(string(s.botLang(ctx)))
	if g.To == "" && t.Supervision != nil && s.isLeaderRef(t.Supervision.Supervisor) {
		lang = "English"
	}
	e := prompts.SuperviseEntry{
		ID: t.ID, Title: t.Title, Kind: sigParentCloseout, DoneWhen: doneWhen,
		Link: todoLink(web, t.ID), Quiet: t.Quiet,
		ParentCloseout: prompts.RenderParentCloseoutWake(prompts.ParentCloseoutWake{
			Language: lang, Personal: isPlainPersonalTodo(t), Concern: t.isConcern(),
			Children: promptChildren, MergedPRs: g.MergedPRs, Notes: clip(strings.TrimSpace(t.Notes), 1000),
		}),
	}
	s.setEntryTaskContext(ctx, t, web, &e)
	return e, true, false
}
