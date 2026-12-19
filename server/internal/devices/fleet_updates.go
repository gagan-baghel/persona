package devices

import (
	"cmp"
	"context"
	"sync"
	"time"
)

// fleetUpdates is the one queue of the node updates the manager starts by itself (#28256): the fleet update after the
// hub's own (updateNodes), a machine back on another build (updateOnConnect), and an update queued for a machine that
// was offline, on its next connection (nodeUpdateConnected). Each of them started its update at once before, so after
// a hub restart every computer that came back on the old build was updated, and restarted, at the same time, beside
// the fleet update's one at a time.
//
// Now they take turns: the next update starts only once no other machine is updating (fleetHold), so the computers are
// updated one by one, and bringing them all up to date after a hub restart takes longer than it did. Each waiting
// update looks again at its turn whether it is still due (the machine may have gone, or been updated meanwhile). A
// manual Redeploy is not queued and goes at once; the queue waits for it as for any other update.
//
// Whoever queues an update while nobody works the queue works it (workFleetUpdates): a free fleet starts the update
// at once in the caller, as before, and a busy one leaves the caller's update to the worker.
type fleetUpdates struct {
	mu      sync.Mutex
	queue   []fleetUpdate
	queued  map[*Machine]bool // in queue: a machine waits once, whichever path asks again
	working bool              // someone works the queue
	// moved is closed when an update stops holding the others (fleetMoved); made by the first wait that needs it.
	moved chan struct{}
	// turnCap is how long an update holds the others at most (fleetTurnCap when zero; tests set it).
	turnCap time.Duration
}

// fleetUpdate is one machine's turn: start looks again whether its update is due and starts it.
type fleetUpdate struct {
	m     *Machine
	start func(context.Context)
}

// fleetTurnCap is the longest an update holds the rest of the fleet (the fleet update's 500 looks two seconds apart,
// before the queue): one that hangs does not keep every other computer on the old build. It goes on by itself.
const fleetTurnCap = 1000 * time.Second

// fleetRecheck is how often a waiting turn looks at the fleet again when no update said it stopped holding it.
const fleetRecheck = 2 * time.Second

// add queues m's update unless it is queued already, and reports whether the caller is to work the queue: nobody
// does yet, and it is the caller's now.
func (q *fleetUpdates) add(m *Machine, start func(context.Context)) bool {
	return q.put(m, start, false)
}

// addAgain is add for an update that is running already and must get its turn whatever else of m's is queued.
func (q *fleetUpdates) addAgain(m *Machine, start func(context.Context)) bool {
	return q.put(m, start, true)
}

func (q *fleetUpdates) put(m *Machine, start func(context.Context), again bool) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if again || !q.queued[m] {
		if q.queued == nil {
			q.queued = map[*Machine]bool{}
		}
		q.queued[m] = true
		q.queue = append(q.queue, fleetUpdate{m: m, start: start})
	}
	if q.working {
		return false
	}
	q.working = true
	return true
}

// next takes the first queued update off the queue; false when there is none (or ctx ended: the rest are dropped,
// the manager is stopping), and the caller no longer works the queue.
func (q *fleetUpdates) next(ctx context.Context) (fleetUpdate, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.queue) == 0 || ctx.Err() != nil {
		q.queue, q.queued, q.working = nil, nil, false
		return fleetUpdate{}, false
	}
	u := q.queue[0]
	q.queue = q.queue[1:]
	return u, true
}

// taken: m's turn has come, and a path that asks again from now on queues it again.
func (q *fleetUpdates) taken(m *Machine) {
	q.mu.Lock()
	delete(q.queued, m)
	q.mu.Unlock()
}

// wake is what a waiting turn waits on besides time (fleetMoved closes it), and the cap on how long one update holds
// the others.
func (q *fleetUpdates) wake() (<-chan struct{}, time.Duration) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.moved == nil {
		q.moved = make(chan struct{})
	}
	return q.moved, cmp.Or(q.turnCap, fleetTurnCap)
}

// fleetMoved: an update ended or began to wait for its busy node, so a turn waiting for it may go. Called with the
// machine's mu held (endDeployLocked, holdFleet): q.mu is only ever taken after it.
func (d *Devices) fleetMoved() {
	q := &d.fleetUpdates
	q.mu.Lock()
	if q.moved != nil {
		close(q.moved)
		q.moved = nil
	}
	q.mu.Unlock()
}

// queueFleetUpdate puts m's automatic update in the fleet's queue, start to run at its turn, and works the queue when
// nobody does.
func (d *Devices) queueFleetUpdate(m *Machine, start func(context.Context)) {
	if d.fleetUpdates.add(m, start) {
		d.workFleetUpdates()
	}
}

// workFleetUpdates starts the queued updates one at a time, each once no other machine is updating, until the queue is
// empty. It runs on the manager's context: the caller who works the queue starts other machines' updates too.
func (d *Devices) workFleetUpdates() {
	ctx := d.deployContext()
	for {
		u, ok := d.fleetUpdates.next(ctx)
		if !ok {
			return
		}
		// Switched off meanwhile: no turn to wait for, as each start looks at the switch itself and starts nothing (a
		// running update waiting to go again only stops waiting).
		if d.config().AutoUpdateNodes && !d.waitFleetTurn(ctx, u.m) {
			continue // the manager is stopping: next drops the rest
		}
		d.fleetUpdates.taken(u.m)
		u.start(ctx)
	}
}

// waitFleetTurn waits until no machine but next holds the fleet (fleetHold) for less than the turn cap since the queue
// first saw it do so; false when ctx ends first.
func (d *Devices) waitFleetTurn(ctx context.Context, next *Machine) bool {
	waitingFor, passed := "", map[string]bool{}
	for {
		moved, turnCap := d.fleetUpdates.wake()
		now := time.Now()
		var holder *Machine
		var left time.Duration
		for _, o := range d.machinesNow() {
			if o == next {
				continue
			}
			since, holds := o.fleetHold(now)
			if !holds {
				continue
			}
			l := turnCap - now.Sub(since)
			if l <= 0 {
				if !passed[o.cfg.ID] {
					passed[o.cfg.ID] = true
					d.logf("[%s] node update goes on: [%s]'s has held the others for %s", next.cfg.ID, o.cfg.ID, turnCap)
				}
				continue
			}
			if holder == nil || l < left {
				holder, left = o, l
			}
		}
		if holder == nil {
			return true
		}
		if waitingFor != holder.cfg.ID {
			waitingFor = holder.cfg.ID
			d.logf("[%s] node update waits for [%s]'s to finish first", next.cfg.ID, holder.cfg.ID)
		}
		select {
		case <-ctx.Done():
			return false
		case <-moved:
		case <-time.After(min(left, fleetRecheck)):
		}
	}
}

// fleetHold reports whether m's update holds the rest of the fleet's, and since when the queue has seen it do so (the
// first call that found it). An update holds them while it runs, a manual Redeploy's too, but not while it waits for
// its busy node to go idle (#23086): the others go on meanwhile, and once idle it holds them again, afresh.
func (m *Machine) fleetHold(now time.Time) (time.Time, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.deploying || m.deployIdleHeld || m.deployRun == nil {
		return time.Time{}, false
	}
	if m.deployRun.fleetSince.IsZero() {
		m.deployRun.fleetSince = now
	}
	return m.deployRun.fleetSince, true
}

// awaitFleetTurn puts the running update of a machine whose node was busy, and is idle now, back in the fleet's queue
// (waitAutoDeployIdle): while it waited, the others' updates went on, and it goes again only once none of them is
// updating. It returns nil at its turn, from which the update holds the others again, and ctx's error when ctx ends
// first (a manual Redeploy ends it: it goes at once).
func (m *Machine) awaitFleetTurn(ctx context.Context) error {
	m.mu.Lock()
	run := m.deployRun
	m.mu.Unlock()
	turn := make(chan struct{})
	start := func(context.Context) { // a queued update runs once
		m.mu.Lock()
		if m.deployRun == run && m.deployRun != nil {
			m.deployIdleHeld = false // holds the others before the next turn looks
		}
		m.mu.Unlock()
		close(turn)
	}
	// Queued even when the machine is queued already (an update after the hub's, which only joins this one at its
	// turn), and worked on another goroutine: this one waits for the turn, so it cannot also give it.
	if m.d.fleetUpdates.addAgain(m, start) {
		go m.d.workFleetUpdates()
	}
	select {
	case <-turn:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
