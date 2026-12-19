package assistant

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
)

// transferPendingAsks moves supervisor-held cards and untried queued signals to the current assignment.
// Owner-held cards keep their state; in-doubt relays retain their identity and cannot be replayed to the old recipient.
// routingMu is held by the caller.
func (s *Service) transferPendingAsks(ctx context.Context, t Todo) error {
	return s.retargetPendingAsksLocked(ctx, "", t.Supervision.Supervisor, map[string]bool{t.ID: true})
}

type transferRouteSnapshot struct {
	route     askRoute
	ptr       *askRoute
	createdAt time.Time
}

func (s *Service) transferCardBelongsToTodo(tid, machine, session string) bool {
	if tid == "" || session == "" {
		return false
	}
	canon := s.canonical(machine)
	if t, ok := s.openTodoOfAgent(canon, session); ok && t.ID == tid {
		return true // precise active session->task binding
	}
	t, ok := s.todoNow(tid)
	if !ok {
		return false
	}
	for _, a := range t.Agents {
		if a.SessionID != session {
			continue
		}
		if canon != "" { // definite card machine: strict match, empty agent machine is not a wildcard
			if a.MachineID != "" && s.canonical(a.MachineID) == canon {
				return true
			}
		} else if a.MachineID == "" {
			return true
		}
	}
	return false
}
func (s *Service) retargetDirectionSignalsLocked(ctx context.Context, oldID, target string, todos map[string]bool) error {
	if err := s.retargetPendingAsksLocked(ctx, oldID, target, todos); err != nil {
		return err
	}
	if oldID == "" || target == "" || oldID == target || len(todos) == 0 {
		return nil
	}
	b := &s.accept
	b.mu.Lock()
	defer b.mu.Unlock()
	if !s.loadAcceptLocked(ctx) {
		return nil
	}
	dirty := false
	for id := range todos {
		if a := b.asks[id]; a != nil && a.AcceptedAt.IsZero() && a.RaisedBy == oldID {
			a.RaisedBy, dirty = target, true
		}
	}
	if dirty {
		if err := s.saveAcceptErrLocked(ctx); err != nil {
			s.logf("direction handoff %s -> %s: update ask RaisedBy: %v", short(oldID), short(target), err)
		}
	}
	return nil
}
func (s *Service) retargetPendingAsksLocked(ctx context.Context, oldID, target string, todos map[string]bool) error {
	b, r := &s.supervise, &s.relays
	b.dedupMu.Lock()
	defer b.dedupMu.Unlock()
	cfg := s.settings(ctx)
	matchesTodo := func(todoID, queueTo string, g superviseSignal) bool {
		if todos[todoID] {
			return true
		}
		if oldID == "" || (queueTo != oldID && g.To != oldID && g.Recipient != oldID && g.RaisedBy != oldID) {
			return false
		}
		cur, ok := s.todoNow(todoID)
		if !ok || cur.closedForGood() || cur.Cancelled() {
			return false
		}
		if supervisorOf(cur) == target {
			return true
		}
		if s.agentSupervised(cur) {
			up, _ := s.supervisorAboveTask(ctx, cur)
			return up == target
		}
		return false
	}
	normalize := func(g superviseSignal) (superviseSignal, bool) {
		if !matchesTodo(g.Todo, "", g) {
			return g, false
		}
		if g.Kind == sigAsk {
			next := s.currentSupervisorSignal(g)
			if oldID != "" && next.To == oldID {
				next.To = target
			}
			return next, next.To != g.To
		}
		if g.Kind == sigEscalated || g.Kind == sigStuckEscalated || g.Kind == sigLeaderStuck || g.Kind == sigLeaderDown {
			if oldID == "" {
				return g, false
			}
			changed := false
			if g.RaisedBy == oldID {
				g.RaisedBy, changed = target, true
			}
			if g.Recipient == oldID {
				g.Recipient, changed = target, true
			}
			return g, changed
		}
		if oldID != "" && (g.Kind == sigAgentSendReplies || g.TaskResultID != "") {
			if g.To == oldID {
				g.To = target
				g.batchTo, g.batchUntil = "", time.Time{}
				return g, true
			}
			return g, false
		}
		if s.digestTo(ctx, cfg, g) == target || (oldID != "" && (g.To == oldID || g.Recipient == oldID)) {
			retargeted := g.To != target
			g.To = target
			if g.Kind == sigReview && g.Recipient != "" && g.Recipient != target || (oldID != "" && g.Recipient == oldID) {
				g.Recipient = target
				retargeted = true
			}
			if oldID != "" && g.RaisedBy == oldID {
				g.RaisedBy = target
				retargeted = true
			}
			g.batchTo, g.batchUntil = "", time.Time{}
			return g, retargeted
		}
		return g, false
	}
	// Release reservations before routes change, while old ask entries can still be reconstructed.
	r.mu.Lock()
	if !s.relayLocked(ctx) {
		r.mu.Unlock()
		return fmt.Errorf("supervisor saved; pending card queue unavailable: retry the transfer")
	}
	var release []superviseSignal
	for to, queue := range r.st.Queue {
		for _, msg := range queue {
			if msg.Tool != superviseTool || msg.Withdrawn {
				continue
			}
			signals, _ := decodeDigestSignals(msg.Signals)
			for _, g := range signals {
				if !matchesTodo(g.Todo, to, g) {
					continue
				}
				if !msg.TriedAt.IsZero() || !msg.DoubtedAt.IsZero() {
					continue
				}
				if to != target && (g.Kind == sigAsk || (oldID != "" && to == oldID) || s.digestTo(ctx, cfg, g) == target || (s.digestTarget(ctx, cfg, g) != "" && s.digestTarget(ctx, cfg, g) != to)) {
					release = append(release, g)
				}
			}
		}
	}
	r.mu.Unlock()
	if err := s.forgetSupervision(ctx, release, s.webBase(ctx)); err != nil {
		return err
	}
	previous := map[string]transferRouteSnapshot{}
	var fresh []superviseSignal
	now := time.Now()
	s.fleet.mu.Lock()
	for id, p := range s.fleet.interactions {
		route := p.route
		// A claimed card is already committing an answer and stays with its claimant. A told (delivered) rung is
		// still revoked here: leaving its ladder on the old supervisor would let that reviewer answer after the
		// ownership move. The re-targeted fresh ask tells the new owner; the old relay's identity stays.
		if p.claimed || route == nil || route.at() == "" || route.at() == target {
			continue
		}
		// Bind an unassociated route to the single moved task only after proving the source session belongs to it
		// (active session link or linked agent). A terminal fallback can move a genuinely task-owned card without
		// stamping todo; an unrelated standalone Inbox card must never gain a guessed task reviewer.
		effectiveTodo := route.todo
		if effectiveTodo == "" && len(todos) == 1 {
			for tid := range todos {
				if s.transferCardBelongsToTodo(tid, p.ix.MachineID, p.ix.SessionID) {
					effectiveTodo = tid
				}
			}
		}
		if effectiveTodo == "" || !matchesTodo(effectiveTodo, route.at(), superviseSignal{Todo: effectiveTodo, To: route.at()}) {
			continue
		}
		previous[id] = transferRouteSnapshot{route: *route, ptr: route, createdAt: p.ix.CreatedAt}
		route.ladder, route.step = []string{target}, 0
		if route.todo == "" {
			route.todo = effectiveTodo
		}
		route.since, route.held = now, now
		route.delivered, route.reminded, route.parked = false, false, false
		fresh = append(fresh, superviseSignal{Todo: route.todo, Kind: sigAsk, To: target, Machine: p.ix.MachineID,
			Session: p.ix.SessionID, Key: fmt.Sprintf("%s@0", id), At: now})
	}
	s.fleet.mu.Unlock()
	b.mu.Lock()
	b.init()
	r.mu.Lock()
	locked := true
	defer func() {
		if locked {
			r.mu.Unlock()
			b.mu.Unlock()
		}
	}()
	state := r.st
	state.Queue = maps.Clone(state.Queue)
	state.SupervisePending = maps.Clone(state.SupervisePending)
	if state.SupervisePending == nil {
		state.SupervisePending = map[string]superviseSignal{}
	}
	var moved []superviseSignal
	var retargeted []superviseSignal
	retargetedReview := map[string]bool{}
	var emptied []string
	for to, queue := range state.Queue {
		next := make([]relayMsg, 0, len(queue))
		for _, msg := range queue {
			if msg.Tool != superviseTool || !msg.TriedAt.IsZero() || !msg.DoubtedAt.IsZero() || msg.Withdrawn {
				next = append(next, msg)
				continue
			}
			signals, ok := decodeDigestSignals(msg.Signals)
			if !ok {
				if to != target && s.legacySupervisionAllStaleFor(ctx, cfg, to, msg.Text) {
					continue
				}
				next = append(next, msg)
				continue
			}
			var kept []superviseSignal
			for _, g := range signals {
				n, changed := normalize(g)
				if changed && n.Kind == sigReview {
					retargetedReview[n.Todo] = true
				}
				dest := s.digestTarget(ctx, cfg, n)
				if matchesTodo(g.Todo, to, g) && to != target && (n.To == target || (oldID != "" && to == oldID) || (dest != "" && dest != to)) {
					moved = mergeSignals(moved, []superviseSignal{n})
				} else {
					kept = append(kept, n)
				}
			}
			if len(kept) > 0 {
				msg.Signals = encodeDigestSignals(kept)
				next = append(next, msg)
			}
		}
		if len(next) == 0 {
			delete(state.Queue, to)
			emptied = append(emptied, to)
		} else {
			state.Queue[to] = next
		}
	}
	// The pending outbox is authoritative over older queued stretches. One checkpoint retires the old
	// destination and admits the new one; an idle new supervisor need not wait for the old one's turn.
	pending := mergeSignals(moved, fresh)
	for _, src := range []map[string]superviseSignal{state.SupervisePending, b.pending} {
		for _, g := range src {
			n, changed := normalize(g)
			if changed {
				retargeted = append(retargeted, n)
				if n.Kind == sigReview {
					retargetedReview[n.Todo] = true
				}
			}
			pending = mergeSignals(pending, []superviseSignal{n})
		}
	}
	state.SupervisePending = map[string]superviseSignal{}
	for _, g := range pending {
		state.SupervisePending[g.id()] = g
	}
	committed, err := s.commitRelayLocked(ctx, state)
	if err != nil {
		s.fleet.mu.Lock()
		for id, snap := range previous {
			if p := s.fleet.interactions[id]; p != nil && p.route == snap.ptr && p.ix.CreatedAt.Equal(snap.createdAt) && p.route.at() == target {
				*p.route = snap.route
			}
		}
		s.fleet.mu.Unlock()
		return fmt.Errorf("supervisor saved; pending card checkpoint failed: retry the transfer: %w", err)
	}
	b.pending = maps.Clone(committed.SupervisePending)
	for _, to := range emptied {
		if len(r.st.Queue[to]) == 0 {
			r.clearRetryLocked(to)
		}
	}
	for _, g := range moved {
		delete(b.sent, g.id())
	}
	for _, g := range retargeted {
		delete(b.sent, g.id())
	}
	for _, g := range fresh {
		delete(b.sent, g.id())
	}
	s.scheduleDigestLocked(now)
	locked = false
	r.mu.Unlock()
	b.mu.Unlock()
	for tid := range retargetedReview {
		s.retargetTurnSignalRecipient(ctx, tid, target)
	}
	return nil
}

// currentSupervisorSignal uses the same persisted ordinary recipient at admission, dispatch and queue recheck.
// Ask rungs and owner escalations retain their distinct state. It also repairs a supervisor-write/queue-checkpoint crash.
func (s *Service) currentSupervisorSignal(g superviseSignal) superviseSignal {
	if g.matterWake() || g.Kind == sigAgentSendReplies || g.TaskResultID != "" || g.Kind == sigLeaderStuck || g.Kind == sigLeaderDown || (g.Kind == sigDecide && g.Unreachable && g.Recipient != "") {
		return g // a send already bound to a conversation keeps its destination
	}
	if g.Kind != sigAsk {
		if t, ok := s.todoNow(g.Todo); ok && t.Supervision.assigned() && g.Kind != sigEscalated && g.Kind != sigStuckEscalated {
			to := t.Supervision.Supervisor
			if g.todoV2Wake() && s.agentSupervised(t) {
				to = "" // the worker signal goes through leaderRoute to the assigned Agent session
			}
			if g.To != to {
				g.batchTo, g.batchUntil = "", time.Time{}
			}
			g.To = to
		}
		return g
	}
	id, step, _ := strings.Cut(g.Key, "@")
	s.fleet.mu.Lock()
	defer s.fleet.mu.Unlock()
	if p := s.fleet.interactions[id]; p != nil && !p.claimed && !p.told && p.route != nil &&
		p.route.todo == g.Todo && p.route.step == 0 && !p.route.delivered {
		g.To = p.route.at()
		g.batchTo, g.batchUntil = "", time.Time{}
	} else if s.fleet.interactions[id] == nil && step == "0" {
		if t, ok := s.todoNow(g.Todo); ok && t.Supervision != nil && t.Supervision.assigned() {
			g.To = t.Supervision.Supervisor
		}
	}
	return g
}
func (s *Service) askRelayDelivered(to string, msg relayMsg) {
	signals, _ := decodeDigestSignals(msg.Signals)
	s.fleet.mu.Lock()
	defer s.fleet.mu.Unlock()
	for _, g := range signals {
		if g.Kind != sigAsk {
			continue
		}
		for _, p := range s.fleet.interactions {
			if r := p.route; r != nil && r.todo == g.Todo && r.at() == to && (len(g.Cards) == 0 || slices.ContainsFunc(g.Cards, func(card prompts.SuperviseAsk) bool { return card.ID == p.ix.ID })) {
				r.delivered = true
			}
		}
	}
}

// A restored card already represented by a durable queued ask must not create a second notification while that
// queue is being retargeted. The structured ask is rendered from the current held cards at the last boundary.
func (s *Service) askAlreadyQueued(todo, to string) bool {
	r := &s.relays
	r.mu.Lock()
	defer r.mu.Unlock()
	if !s.relayLocked(context.Background()) {
		return false
	}
	for _, queue := range r.st.Queue {
		for _, msg := range queue {
			if msg.Tool != superviseTool || !msg.TriedAt.IsZero() || msg.Withdrawn {
				continue
			}
			list, _ := decodeDigestSignals(msg.Signals)
			for _, g := range list {
				if g.Todo == todo && g.Kind == sigAsk && s.currentSupervisorSignal(g).To == to {
					return true
				}
			}
		}
	}
	return false
}
