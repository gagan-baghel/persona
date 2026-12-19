package agentswitch

import (
	"context"
	"maps"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// The agents switch's test hooks (#7891): what the root's tests take of the component, because those tests still run
// the switch through the whole Service (the fleet rig's computers and node calls, the session lists, the cards, a
// restart on one store) and seed or read its queue. The component's own tests read and seed the queue through
// QueueStateForTest and SeedQueueForTest too. Each goes when the last root test that uses it moves into this package
// (docs/server/architecture.md "The assistant root package"). The component's own code keeps its unexported names; a
// hook production code could name by accident can never be deleted.

// QueuedSwitchForTest is a queued switch, as the queue keeps and saves it, for the root's tests that build or read
// queued switches; its generation stays unexported (WithSeqForTest).
type QueuedSwitchForTest = queuedSwitch

// SwitchQueueKeyForTest is the settings key the queue is saved under.
const SwitchQueueKeyForTest = switchQueueKey

// SwitchKeyForTest is the queue's key of machine's session.
func SwitchKeyForTest(machine, session string) string { return switchKey(machine, session) }

// WithSeqForTest is w with seq as its generation, which queueSwitch gives each switch it queues.
func (w QueuedSwitchForTest) WithSeqForTest(seq uint64) QueuedSwitchForTest {
	w.seq = seq
	return w
}

// QueueStateForTest is q's state, read under its lock: whether it was read from the store, and copies of the switches
// queued, of those being carried out and of the times before which one is not tried again (a nil map stays nil).
func (q *Queue) QueueStateForTest() (loaded bool, items map[string]QueuedSwitchForTest, running map[string]bool, retry map[string]time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.loaded, maps.Clone(q.items), maps.Clone(q.running), maps.Clone(q.retry)
}

// SeedQueueForTest sets q's state under its lock, as QueueStateForTest reads it; the maps become the queue's own.
func (q *Queue) SeedQueueForTest(loaded bool, items map[string]QueuedSwitchForTest, running map[string]bool, retry map[string]time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.loaded, q.items, q.running, q.retry = loaded, items, running, retry
}

// PutQueuedForTest queues, under q's lock, a switch of machine's session from launcher from to launcher, queued at at,
// with no generation, and gives its key. The queue's map is made when it has none; nothing else in q changes.
func (q *Queue) PutQueuedForTest(machine, session, from, launcher string, at time.Time) string {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.items == nil {
		q.items = map[string]QueuedSwitchForTest{}
	}
	k := switchKey(machine, session)
	q.items[k] = QueuedSwitchForTest{Machine: machine, Session: session, From: from, Launcher: launcher, At: at}
	return k
}

// UpdateQueuedForTest has change edit, under q's lock, the switch queued under key.
func (q *Queue) UpdateQueuedForTest(key string, change func(*QueuedSwitchForTest)) {
	q.mu.Lock()
	defer q.mu.Unlock()
	w := q.items[key]
	change(&w)
	q.items[key] = w
}

// LoadQueueForTest reads the queue from the store unless it was read already, as each use of the queue does.
func (c *Component) LoadQueueForTest(ctx context.Context) { c.loadSwitchQueue(ctx) }

// SaveQueueForTest writes the queue as it is now.
func (c *Component) SaveQueueForTest(ctx context.Context) { c.saveSwitchQueue(ctx) }

// QueueSwitchForTest queues agent a on m for the end of its turn, to launcher (the launcher's default model and
// effort), as asked by conversation self: what agents_switch reports for it.
func (c *Component) QueueSwitchForTest(ctx context.Context, m assistantwire.Device, a proto.Session, launcher, self string) string {
	return c.queueSwitch(ctx, &switchItem{m: m, c: a}, switchTarget{Launcher: launcher}, self)
}

// RunQueueForTest runs machine's queued switches whose agents are no longer busy, and drops those that no longer
// apply, as a session list from machine does.
func (c *Component) RunQueueForTest(ctx context.Context, machine string) {
	c.runSwitchQueue(ctx, machine)
}

// SwitchPlanForTest is what agents_switch plans for agent a on m when it is asked to move it to launcher: whether
// it refuses, and why.
func (c *Component) SwitchPlanForTest(ctx context.Context, m assistantwire.Device, a proto.Session, launcher string) (refused bool, why string) {
	it := c.switchPlan(ctx, m, a, switchTarget{Launcher: launcher})
	return it.plan == switchRefused, it.why
}
