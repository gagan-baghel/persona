// Package directionwake classifies what will wake a direction conversation: running or queued work,
// scheduled follow-ups, watches, future parks and open user decisions.
//
// It is pure: the assistant root gathers plain snapshots from its stores and the predicates decide
// from them, so the same classification is unit-tested with fabricated facts and reused by the
// direction state checks (#33595, #33596). It performs no I/O and owns no persistence.
//
//persona:layer library
package directionwake

import "time"

// State is the read-only answer to "what will wake this direction now?". The zero value means the
// direction has nothing scheduled; a held can_wait decision is a blocker rather than a wake.
type State struct {
	active    int
	followups int
	watches   int
	parked    int
	ownerAsks int
	heldAsks  []string
}

// Active is open work the direction is pushing: running or queued supervised tasks.
func (w State) Active() int { return w.active }

// Followups is enabled schedule tasks sourced from the leader conversation with a next run.
func (w State) Followups() int { return w.followups }

// Watches is active park watches, external watches and agent waits on the direction's todos.
func (w State) Watches() int { return w.watches }

// Parked is parks whose Until is still in the future.
func (w State) Parked() int { return w.parked }

// OwnerAsks is open decisions or cards already pushed and waiting on the owner.
func (w State) OwnerAsks() int { return w.ownerAsks }

// HeldAsks are todo ids whose can_wait decision is held for a briefing and not pushed.
func (w State) HeldAsks() []string { return w.heldAsks }

// WithActive returns a copy with n more running/queued tasks (for in-memory admission claims).
func (w State) WithActive(n int) State {
	w.active += n
	return w
}

// Todo is one direction todo's wake-relevant facts, gathered by the root from its ledger.
type Todo struct {
	id          string
	active      bool
	watch       bool
	parkedUntil time.Time
	heldAsk     bool
	ownerAsk    bool
}

// TodoOption configures a Todo snapshot.
type TodoOption func(*Todo)

// NewTodo builds a todo snapshot.
func NewTodo(id string, opts ...TodoOption) Todo {
	t := Todo{id: id}
	for _, opt := range opts {
		opt(&t)
	}
	return t
}

// NewTodoFacts builds a todo snapshot from its primitive facts (the root adapter maps its ledger
// types to these).
func NewTodoFacts(id string, active, watch bool, parkedUntil time.Time, heldAsk, ownerAsk bool) Todo {
	return Todo{id: id, active: active, watch: watch, parkedUntil: parkedUntil, heldAsk: heldAsk, ownerAsk: ownerAsk}
}

// Active marks running or queued work (a live plan-approval card, an active linked agent or a queued plan).
func Active() TodoOption { return func(t *Todo) { t.active = true } }

// Watch marks an active park watch, external watch or agent wait.
func Watch() TodoOption { return func(t *Todo) { t.watch = true } }

// ParkedUntil sets the park's end; zero or in the past means no future park.
func ParkedUntil(at time.Time) TodoOption { return func(t *Todo) { t.parkedUntil = at } }

// HeldAsk marks a can_wait decision held for a briefing on this todo.
func HeldAsk() TodoOption { return func(t *Todo) { t.heldAsk = true } }

// OwnerAsk marks an open, already-pushed owner decision or card on this todo.
func OwnerAsk() TodoOption { return func(t *Todo) { t.ownerAsk = true } }

// Inputs are the facts Count classifies. Now is injected so tests are deterministic.
type Inputs struct {
	now       time.Time
	todos     []Todo
	followups int
	exclude   string
}

// NewInputs builds the classification inputs. exclude drops one todo from the scheduled counters
// (the decision being reviewed): its held/owner asks are still recorded. This is the "remove this
// task, then ask what remains" check.
func NewInputs(now time.Time, followups int, exclude string, todos ...Todo) Inputs {
	return Inputs{now: now, todos: todos, followups: followups, exclude: exclude}
}

// Count builds the wake state from plain facts. It never reads state and never errors: callers that
// cannot gather the facts must not call it and instead report the read as failed (fail closed).
func Count(in Inputs) State {
	w := State{followups: in.followups}
	for _, t := range in.todos {
		excluded := t.id != "" && t.id == in.exclude
		if !excluded {
			if t.active {
				w.active++
			}
			if t.watch {
				w.watches++
			}
			if !t.parkedUntil.IsZero() && in.now.Before(t.parkedUntil) {
				w.parked++
			}
		}
		if t.heldAsk {
			w.heldAsks = append(w.heldAsks, t.id)
		}
		if t.ownerAsk {
			w.ownerAsks++
		}
	}
	return w
}

// NothingScheduled reports no running or queued work, follow-up, watch or future park: nothing the
// hub will wake the direction with on its own. Held and owner decisions are blockers, not wakes.
func (w State) NothingScheduled() bool {
	return w.active == 0 && w.followups == 0 && w.watches == 0 && w.parked == 0
}

// OnlyHeldDecisionLeft reports the state #33596 acts on: after the reviewed task is removed from the
// scheduled counters, nothing remains except at least one held can_wait decision.
func (w State) OnlyHeldDecisionLeft() bool {
	return w.NothingScheduled() && len(w.heldAsks) > 0
}

// HeldFallbackDue says a decision kept for a briefing has waited long enough without being told to
// main that the no-briefing fallback (#33596 B) should tell main once. toldAt non-zero means it was
// already told (the callers persist it), so it never repeats.
func HeldFallbackDue(askedAt, toldAt, now time.Time, after time.Duration) bool {
	return toldAt.IsZero() && !askedAt.IsZero() && after > 0 && !now.Before(askedAt.Add(after))
}
