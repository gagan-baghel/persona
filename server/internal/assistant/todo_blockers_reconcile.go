package assistant

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/task/gates"
	"github.com/nwverse/persona/server/internal/assistant/todo/topology"
	"github.com/nwverse/persona/server/internal/db"
)

const externalPRBlockerFetchTimeout = 5 * time.Second

// todoBlockerStore is the narrow persistence seam for persistent todos_v2 blockers (#15731).
// Production *db.DB satisfies it directly without widening the core Store interface.
type todoBlockerStore interface {
	ListActiveTodoBlockers(context.Context) ([]db.TodoBlockerRow, error)
	ListTodoReadinessBlockers(context.Context, []string) ([]db.TodoBlockerRow, error)
	ListTodoBlockersByTodo(context.Context, string) ([]db.TodoBlockerRow, error)
	ListActiveTodoBlockersByTarget(context.Context, string) ([]db.TodoBlockerRow, error)
}

type todoBlockerReceiptStore interface {
	PendingTodoBlockerWakes(context.Context) ([]db.TodoBlockerRow, error)
	AckTodoBlockerWake(context.Context, db.TodoBlockerRow) error
}

func (s *Service) todoBlockerDB() todoBlockerStore {
	if s == nil {
		return nil
	}
	st, _ := s.store().(todoBlockerStore)
	return st
}

// todoBlockerReconcileSummary reports the persisted and notification outcomes of one
// pull-based blocker reconciliation pass under todos_v2.
type todoBlockerReconcileSummary struct {
	Evaluated        int
	ResolvedIDs      []string
	UnblockedTodoIDs []string
	SharedGroups     []gates.SharedGroup
	resolvedTodoIDs  []string
	failedDependents map[string]bool
}

type todoBlockerHooks struct {
	mu          sync.RWMutex
	onUnblocked func(ctx context.Context, todoID string)
	fetchPR     func(ctx context.Context, targetRef string) (todoBlockerPRFact, bool)
}

// todoBlockerHookRegistry isolates optional per-Service blocker hooks without modifying Service fields
// and cleans up entries automatically when a Service is garbage-collected.
var todoBlockerHookRegistry = struct {
	mu    sync.Mutex
	bySvc map[weak.Pointer[Service]]*todoBlockerHooks
}{
	bySvc: make(map[weak.Pointer[Service]]*todoBlockerHooks),
}

func (s *Service) todoBlockerHooks(create bool) *todoBlockerHooks {
	if s == nil {
		return nil
	}
	wp := weak.Make(s)
	todoBlockerHookRegistry.mu.Lock()
	defer todoBlockerHookRegistry.mu.Unlock()
	if h, ok := todoBlockerHookRegistry.bySvc[wp]; ok {
		return h
	}
	if !create {
		return nil
	}
	h := &todoBlockerHooks{}
	todoBlockerHookRegistry.bySvc[wp] = h
	runtime.AddCleanup(s, func(key weak.Pointer[Service]) {
		todoBlockerHookRegistry.mu.Lock()
		delete(todoBlockerHookRegistry.bySvc, key)
		todoBlockerHookRegistry.mu.Unlock()
	}, wp)
	return h
}

// setTodoBlockerUnblockedHook installs a callback fired whenever a to-do's final active blocker resolves.
func (s *Service) setTodoBlockerUnblockedHook(fn func(ctx context.Context, todoID string)) {
	if h := s.todoBlockerHooks(true); h != nil {
		h.mu.Lock()
		h.onUnblocked = fn
		h.mu.Unlock()
	}
}

// setTodoBlockerPRFetcher installs a custom PR fact fetcher for external_pr blockers.
func (s *Service) setTodoBlockerPRFetcher(fn func(ctx context.Context, targetRef string) (todoBlockerPRFact, bool)) {
	if h := s.todoBlockerHooks(true); h != nil {
		h.mu.Lock()
		h.fetchPR = fn
		h.mu.Unlock()
	}
}

func newTodoBlockerID() string { return "blk_" + randomHex(16) }

// AddTodoBlocker binds an explicit observable prerequisite.
func (s *Service) AddTodoBlocker(ctx context.Context, todoID, kind, targetRef, conditionJSON string) (*db.TodoBlockerRow, error) {
	return s.bindTodoBlocker(ctx, todoID, kind, targetRef, conditionJSON)
}

func (s *Service) bindTodoBlocker(ctx context.Context, todoID, kind, targetRef, conditionJSON string) (*db.TodoBlockerRow, error) {
	todoID, targetRef = strings.TrimSpace(todoID), strings.TrimSpace(targetRef)
	if todoID == "" || targetRef == "" {
		return nil, topologyBadRequestError{errors.New("todo_id and target_ref are required")}
	}
	switch kind {
	case "external_pr", topology.PRMerged:
		refs, err := gates.ParseBlockedByPRs([]string{targetRef})
		if err != nil {
			return nil, topologyBadRequestError{err}
		}
		kind, targetRef = topology.PRMerged, refs[0]
	case topology.TodoDone, topology.ManualWait:
	default:
		return nil, topologyBadRequestError{errors.New("kind must be todo_done, pr_merged, or manual_wait")}
	}
	row := db.TodoBlockerRow{ID: newTodoBlockerID(), TodoID: todoID, Kind: kind, TargetRef: targetRef,
		ConditionJSON: firstNonEmpty(conditionJSON, "{}"), CreatedAt: time.Now().UTC()}
	var bound *db.TodoBlockerRow
	var err error
	if st, ok := s.store().(topology.Store); ok {
		err = topology.TransactGraph(ctx, st, row.CreatedAt, func(w topology.Write) error {
			ids := []string{todoID}
			if kind == topology.TodoDone {
				ids = append(ids, targetRef)
			}
			locked, err := w.Lock(ctx, ids)
			if err != nil {
				return err
			}
			if locked[todoID].DoneAt != nil {
				return topology.NewConflict(db.ErrTodoCompleted)
			}
			bound, err = w.Bind(ctx, row)
			return err
		})
	} else if st, ok := s.store().(topology.Edges); ok {
		bound, err = st.Bind(ctx, row)
	}
	return bound, err
}

type todoBlockerBindings []string

func (s *Service) approvedTaskBlockerBindings(_ context.Context, task PlanTask) todoBlockerBindings {
	return task.BlockedByPR
}

func (b todoBlockerBindings) needed(after []string) bool {
	return len(b) > 0 || len(after) > 0
}

func (b todoBlockerBindings) write(ctx context.Context, st topology.Edges, id string, after *[]string, at time.Time) error {
	if st == nil && len(b) > 0 {
		return errors.New("to-do blocker store is unavailable")
	}
	if err := topology.BindPRs(ctx, st, id, b, at, newTodoBlockerID); err != nil {
		return err
	}
	if after != nil {
		return bindLegacyAfter(ctx, st, id, *after)
	}
	return nil
}

func bindLegacyAfter(ctx context.Context, st topology.Edges, id string, after []string) error {
	if st == nil {
		return nil
	}
	return topology.SetAfter(ctx, st, id, after, newTodoBlockerID)
}

// ReconcileTodoBlockers performs a pull-based reconciliation of persisted active blockers under todos_v2 (#16099).
// Pass targetRef="" for a full fallback sweep, or a specific PR URL / todo ID for targeted fast-path reconciliation.
func (s *Service) ReconcileTodoBlockers(ctx context.Context, targetRef string) (todoBlockerReconcileSummary, error) {
	return s.reconcilePersistedTodoBlockers(ctx, targetRef)
}

func blockerPRFact(ref string, status TodoPRStatus) todoBlockerPRFact {
	return todoBlockerPRFact{URL: ref, State: status.State, Merged: strings.EqualFold(status.State, "merged"), CheckedAt: status.CheckedAt}
}

// reconcileTodoBlockersForPR runs targeted blocker reconciliation using an already-observed PR status
// from pr_status.go, avoiding a redundant forge round-trip on the event-driven fast path (#16099).
func (s *Service) reconcileTodoBlockersForPR(ctx context.Context, status TodoPRStatus) (todoBlockerReconcileSummary, error) {
	norm := gates.NormalizePRRef(status.URL)
	if norm == "" {
		return todoBlockerReconcileSummary{}, nil
	}
	now := time.Now()
	s.blockerReconcile.prs.record(norm, blockerPRFact(norm, status), true, now, now)
	return s.reconcilePersistedTodoBlockers(ctx, norm)
}

func loadActiveBlockerRows(ctx context.Context, st todoBlockerStore, targetRef string) ([]db.TodoBlockerRow, error) {
	if targetRef == "" {
		return st.ListActiveTodoBlockers(ctx)
	}
	targeted, err := st.ListActiveTodoBlockersByTarget(ctx, targetRef)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(targeted))
	var rows []db.TodoBlockerRow
	for _, row := range targeted {
		if seen[row.TodoID] {
			continue
		}
		seen[row.TodoID] = true
		attached, err := st.ListTodoBlockersByTodo(ctx, row.TodoID)
		if err != nil {
			return nil, err
		}
		for _, b := range attached {
			if b.State == db.TodoBlockerStateActive {
				rows = append(rows, b)
			}
		}
	}
	return rows, nil
}

func (s *Service) reconcilePersistedTodoBlockers(ctx context.Context, targetRef string) (todoBlockerReconcileSummary, error) {
	st := s.todoBlockerDB()
	if st == nil {
		return todoBlockerReconcileSummary{}, nil
	}
	s.blockerReconcile.mu.Lock()
	summary, wakes, err := s.observeBlockerRows(ctx, st, gates.NormalizePRRef(targetRef))
	s.blockerReconcile.mu.Unlock()
	for _, todoID := range summary.resolvedTodoIDs {
		s.refreshTodoFreshness(ctx, todoID)
	}
	changed := len(summary.ResolvedIDs) > 0
	if changed {
		s.todosChanged(ctx)
	}
	if receipts, ok := st.(todoBlockerReceiptStore); ok {
		if changed || targetRef == "" {
			err = errors.Join(err, s.replayTodoBlockerWakes(ctx, receipts))
		}
	} else {
		for _, wake := range wakes {
			s.emitTodoBlockerWake(ctx, wake)
		}
	}
	if changed {
		s.sweepAdmissionQueue(ctx)
	}
	return summary, err
}

type todoBlockerWake struct {
	last db.TodoBlockerRow
}

func (s *Service) observeBlockerRows(ctx context.Context, st todoBlockerStore, targetRef string) (todoBlockerReconcileSummary, []todoBlockerWake, error) {
	rows, err := loadActiveBlockerRows(ctx, st, targetRef)
	if err != nil || len(rows) == 0 {
		return todoBlockerReconcileSummary{}, nil, err
	}
	if err := s.ensureTodosLoaded(ctx); err != nil {
		return todoBlockerReconcileSummary{}, nil, err
	}
	prs := s.localBlockerPRFacts()
	summary := todoBlockerReconcileSummary{Evaluated: len(rows)}
	lastByTodo := make(map[string]db.TodoBlockerRow)
	var remaining []db.TodoBlockerRow
	var writeErr error
	for _, edge := range rows {
		at, basis, err := s.blockerObservation(ctx, edge, prs)
		if err != nil || at.IsZero() {
			writeErr = errors.Join(writeErr, err)
			remaining = append(remaining, edge)
			continue
		}
		row, err := s.observeBlocker(ctx, edge, at, basis)
		writeErr = errors.Join(writeErr, err)
		if row == nil {
			remaining = append(remaining, edge)
			continue
		}
		summary.ResolvedIDs = append(summary.ResolvedIDs, row.ID)
		if gates.LaterResolution(*row, lastByTodo[row.TodoID]) {
			lastByTodo[row.TodoID] = *row
		}
	}
	summary.SharedGroups = gates.SharedBlockers(remaining)
	summary.failedDependents = s.failedTodoDependents(remaining)
	var wakes []todoBlockerWake
	for _, last := range lastByTodo {
		ready, err := s.blockerUnblockStillHolds(ctx, superviseSignal{Todo: last.TodoID, Key: topology.ResolutionKey(last)})
		writeErr = errors.Join(writeErr, err)
		if ready {
			summary.UnblockedTodoIDs = append(summary.UnblockedTodoIDs, last.TodoID)
			wakes = append(wakes, todoBlockerWake{last: last})
		}
	}
	slices.Sort(summary.ResolvedIDs)
	slices.Sort(summary.UnblockedTodoIDs)
	summary.resolvedTodoIDs = topology.ResolvedTodoIDs(lastByTodo)
	slices.SortFunc(wakes, func(a, b todoBlockerWake) int { return strings.Compare(a.last.TodoID, b.last.TodoID) })
	return summary, wakes, writeErr
}

func (s *Service) blockerObservation(ctx context.Context, edge db.TodoBlockerRow, prs map[string]todoBlockerPRFact) (time.Time, *db.TodoRow, error) {
	at := time.Now().UTC()
	switch edge.Kind {
	case topology.TodoDone:
		dep, available := s.todoBlockerPrerequisite(edge.TargetRef)
		if !available {
			break
		}
		ready := dep.DoneAt != nil
		if edge.LegacyAfter {
			downstream, _ := s.todoNow(edge.TodoID)
			if s.hasRequestGate(downstream.PartOf) {
				ready = s.requestPrerequisiteAccepted(ctx, dep, downstream.PartOf)
			} else {
				var err error
				_, ready, err = s.prerequisiteSatisfied(ctx, dep, downstream.RequireAcceptedAfter, true)
				if err != nil {
					return time.Time{}, nil, err
				}
			}
		}
		if ready {
			row := todoRowOf(dep)
			return at, &row, nil
		}
	case topology.PRMerged:
		f := prs[externalPRObservationKey(edge.TargetRef)]
		if polled, ok := s.blockerReconcile.prs.lookup(edge.TargetRef, at); ok && preferBlockerPRFact(polled, f) {
			f = polled
		}
		if f.merged() && !f.CheckedAt.Before(edge.CreatedAt) {
			return f.CheckedAt, nil, nil
		}
	}
	return time.Time{}, nil, nil
}

func (s *Service) todoBlockerPrerequisite(id string) (Todo, bool) {
	todo, ok := s.todoNow(id)
	return todo, ok && todo.StartError == "" && !todo.Cancelled()
}

func (s *Service) observeBlocker(ctx context.Context, edge db.TodoBlockerRow, at time.Time, basis *db.TodoRow) (*db.TodoBlockerRow, error) {
	if st, ok := s.store().(topology.Store); ok {
		var saved *db.TodoBlockerRow
		err := topology.Transact(ctx, st, time.Now(), func(w topology.Write) error {
			var err error
			saved, err = w.Observe(ctx, edge, at, basis)
			return err
		})
		return saved, err
	}
	st, ok := s.store().(interface {
		Observe(context.Context, db.TodoBlockerRow, time.Time, *db.TodoRow) (*db.TodoBlockerRow, error)
	})
	if !ok {
		return nil, nil
	}
	return st.Observe(ctx, edge, at, basis)
}

// collectUpstreamPRURLs gathers deduplicated upstream PR URLs observed on prerequisite to-dos and resolved
// external_pr blockers so sigTodoReady wakeups immediately expose upstream deliverable links.
func (s *Service) collectUpstreamPRURLs(ctx context.Context, todoID string, extraPRs []string) []string {
	seen := make(map[string]struct{})
	var out []string
	addURL := func(raw string) {
		u := strings.TrimRight(strings.TrimSpace(raw), "/")
		if u == "" {
			return
		}
		key := strings.ToLower(gates.NormalizePRRef(u))
		if key == "" {
			return
		}
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		out = append(out, u)
	}
	seenDep := make(map[string]struct{})
	addDep := func(depID string) {
		depID = strings.TrimSpace(depID)
		if depID == "" {
			return
		}
		if _, dup := seenDep[depID]; dup {
			return
		}
		seenDep[depID] = struct{}{}
		dep, ok := s.todoNow(depID)
		if !ok {
			return
		}
		excluded, err := s.stagePRExclusions(ctx, depID)
		if err != nil {
			return
		}
		addDelivery := func(raw string) {
			if !excluded[normalizePRKey(raw)] {
				addURL(raw)
			}
		}
		if dep.PRStatus != nil {
			addDelivery(dep.PRStatus.URL)
		}
		addDelivery(dep.PRURL)
		for _, u := range dep.PRs {
			addDelivery(u)
		}
		for _, other := range dep.OtherPRs {
			addDelivery(other.URL)
		}
	}

	for _, u := range extraPRs {
		addURL(u)
	}
	if st := s.todoBlockerDB(); st != nil {
		if rows, err := st.ListTodoBlockersByTodo(ctx, todoID); err == nil {
			for _, r := range rows {
				if r.State != db.TodoBlockerStateSatisfied {
					continue
				}
				switch r.Kind {
				case topology.PRMerged:
					addURL(r.TargetRef)
				case topology.TodoDone:
					addDep(r.TargetRef)
				}
			}
		}
	}
	return out
}

func (s *Service) emitTodoBlockerWake(ctx context.Context, wake todoBlockerWake) {
	if _, err := s.queueTodoBlockerWake(ctx, wake); err != nil {
		s.logf("todo %s: queue blocker wake: %v", wake.last.TodoID, err)
	}
}

func (s *Service) replayTodoBlockerWakes(ctx context.Context, st todoBlockerReceiptStore) error {
	s.blockerReconcile.wakeMu.Lock()
	defer s.blockerReconcile.wakeMu.Unlock()
	pending, err := st.PendingTodoBlockerWakes(ctx)
	if err != nil || len(pending) == 0 {
		return err
	}
	if err := s.ensureTodosLoaded(ctx); err != nil {
		return err
	}
	for _, row := range pending {
		settled, writeErr := s.queueTodoBlockerWake(ctx, todoBlockerWake{last: row})
		if settled {
			writeErr = st.AckTodoBlockerWake(ctx, row)
		}
		err = errors.Join(err, writeErr)
	}
	return err
}

// queueTodoBlockerWake hands off a valid receipt to the durable supervision outbox.
// The live After path and the blocker path use the same todo_ready key when both apply.
func (s *Service) queueTodoBlockerWake(ctx context.Context, wake todoBlockerWake) (bool, error) {
	last := wake.last
	todo, ok := s.todoNow(last.TodoID)
	if !ok {
		return false, nil // the row can be committed just before it enters the local to-do book
	}
	if todo.DoneAt != nil || todo.Cancelled() {
		return true, nil
	}
	unblocked := superviseSignal{Todo: todo.ID, Kind: sigBlockersUnblocked, Key: topology.ResolutionKey(last)}
	ready, err := s.blockerUnblockStillHolds(ctx, unblocked)
	if !ready || err != nil {
		return err == nil, err // an obsolete or intermediate transition owes no wake
	}
	g, recorded, err := s.todoReadySignal(ctx, todo)
	if err != nil {
		return false, err
	}
	if recorded {
		return true, nil
	}
	if g.Kind == "" {
		g = superviseSignal{
			Todo:       todo.ID,
			Kind:       sigBlockersUnblocked,
			Key:        unblocked.Key,
			To:         s.todoReadySupervisor(ctx, s.settings(ctx), todo),
			BlockerPRs: s.collectUpstreamPRURLs(ctx, todo.ID, nil),
		}
	}
	if !s.supervisionAllowed(ctx, g) || s.reporterStopped(ctx, todo.Origin) {
		return true, nil
	}
	if err := s.enqueueTodoWake(ctx, g); err != nil {
		return false, err
	}
	if h := s.todoBlockerHooks(false); h != nil {
		h.mu.RLock()
		fn := h.onUnblocked
		h.mu.RUnlock()
		if fn != nil {
			fn(ctx, todo.ID)
		}
	}
	return true, nil
}

// blockerUnblockStillHolds checks both the current wait and the persisted resolution that ended this round.
func (s *Service) blockerUnblockStillHolds(ctx context.Context, g superviseSignal) (bool, error) {
	st := s.todoBlockerDB()
	todo, ok := s.todoNow(g.Todo)
	if st == nil || !ok || todo.DoneAt != nil || todo.Cancelled() {
		return false, nil
	}
	rows, err := st.ListTodoBlockersByTodo(ctx, g.Todo)
	if err != nil {
		return false, err
	}
	var latest db.TodoBlockerRow
	for _, row := range rows {
		if gates.LaterResolution(row, latest) {
			latest = row
		}
	}
	if g.Key == "" || g.Key != topology.ResolutionKey(latest) {
		return false, nil
	}
	task, err := s.readinessPlan(ctx, todo)
	if err != nil {
		return false, err
	}
	readiness, err := s.evaluateTodoReadiness(ctx, todo, task, rows)
	return err == nil && readiness.ready(), err
}

func (s *Service) localBlockerPRFacts() map[string]todoBlockerPRFact {
	facts := make(map[string]todoBlockerPRFact)
	keep := func(status TodoPRStatus) {
		key := externalPRObservationKey(status.URL)
		if key != "" {
			fact := blockerPRFact(status.URL, status)
			if preferBlockerPRFact(fact, facts[key]) {
				facts[key] = fact
			}
		}
	}
	s.todos.mu.RLock()
	defer s.todos.mu.RUnlock()
	for _, t := range s.todos.todos {
		if t.PRStatus != nil {
			keep(*t.PRStatus)
		}
		for _, other := range t.OtherPRs {
			keep(other)
		}
	}
	return facts
}

func (s *Service) fetchBlockerPRFact(ctx context.Context, targetRef string) (todoBlockerPRFact, bool) {
	if h := s.todoBlockerHooks(false); h != nil {
		h.mu.RLock()
		fn := h.fetchPR
		h.mu.RUnlock()
		if fn != nil {
			return fn(ctx, targetRef)
		}
	}
	return s.fetchExternalPRBlockerFact(ctx, targetRef)
}

func parseGitHubPRBlockerRef(targetRef string) (repo string, number int, ok bool) {
	if m := ciPRURL.FindStringSubmatch(targetRef); m != nil {
		n, err := strconv.Atoi(m[2])
		if err == nil && n > 0 {
			return m[1], n, true
		}
		return "", 0, false
	}
	if !strings.Contains(targetRef, "://") {
		if repoPart, numPart, found := strings.Cut(targetRef, "#"); found {
			parts := strings.Split(repoPart, "/")
			if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
				if n, err := strconv.Atoi(numPart); err == nil && n > 0 {
					return repoPart, n, true
				}
			}
		}
	}
	return "", 0, false
}

// fetchExternalPRBlockerFact resolves live remote PR status for an external_pr blocker edge
// using the configured GitHub forge or supported code host, bounded by a short timeout so a
// single network failure never stalls blocker reconciliation.
func (s *Service) fetchExternalPRBlockerFact(ctx context.Context, targetRef string) (todoBlockerPRFact, bool) {
	targetRef = gates.NormalizePRRef(targetRef)
	if targetRef == "" {
		return todoBlockerPRFact{}, false
	}
	fetchCtx, cancel := context.WithTimeout(ctx, externalPRBlockerFetchTimeout)
	defer cancel()
	observedAt := time.Now().UTC() // the earliest instant the direct forge read can observe
	observed := func(st TodoPRStatus) (todoBlockerPRFact, bool) {
		if st.CheckedAt.IsZero() {
			st.CheckedAt = observedAt
		}
		return blockerPRFact(targetRef, st), true
	}

	if repo, number, ok := parseGitHubPRBlockerRef(targetRef); ok {
		f, hasForge := s.forge().(prStatusForge)
		if !hasForge {
			return todoBlockerPRFact{}, false
		}
		st, err := f.PRStatus(fetchCtx, repo, number)
		if err != nil {
			s.logf("todo_blockers: fetch external PR %s: %v", targetRef, err)
			return todoBlockerPRFact{}, false
		}
		return observed(st)
	}

	if repository.OtherReviewLink(targetRef) {
		other, _ := s.codeHostFor(fetchCtx, targetRef)
		if other == nil {
			return todoBlockerPRFact{}, false
		}
		st, err := otherPRStatus(fetchCtx, other, targetRef)
		if err != nil {
			s.logf("todo_blockers: fetch external PR %s: %v", targetRef, err)
			return todoBlockerPRFact{}, false
		}
		return observed(st)
	}

	return todoBlockerPRFact{}, false
}
