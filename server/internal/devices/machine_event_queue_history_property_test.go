package devices

import (
	"context"
	"encoding/json"
	"fmt"
	"math/bits"
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"
	"testing/synctest"

	"github.com/nwverse/persona/server/internal/rpc"
)

type queueHistoryOp string

const (
	historyOrdinary queueHistoryOp = "notice"
	historyMetrics  queueHistoryOp = "metrics"
	historyUsage    queueHistoryOp = "usage"
	historyRevs     queueHistoryOp = "sessions.revs"
	historyPut      queueHistoryOp = "state.put"
	historyList     queueHistoryOp = "sessions.changed"
	historyPatch    queueHistoryOp = "sessions.patch"
	historyConsume  queueHistoryOp = "consume"
	historyFlush    queueHistoryOp = "flush"
)

func TestEventQueueHistoryProperties(t *testing.T) {
	const master uint64 = 0x504552534f4e41
	for history := uint64(0); history < 1024; history++ {
		if !t.Run(fmt.Sprintf("%04d", history), func(t *testing.T) {
			capacity, ops := generateQueueHistory(master, history)
			synctest.Test(t, func(t *testing.T) {
				if step, err := replayQueueHistory(t.Context(), capacity, ops); err != nil {
					shortest := shortestFailingQueueHistory(t.Context(), capacity, ops[:step])
					replayStep, replayErr := replayQueueHistory(t.Context(), capacity, shortest)
					t.Fatalf("master=%#x history=%d step=%d capacity=%d: %v\nprefix=%v\nshortest=%v (step=%d: %v)",
						master, history, step, capacity, err, ops[:step], shortest, replayStep, replayErr)
				}
			})
		}) {
			return
		}
	}
}

func generateQueueHistory(master, history uint64) (int, []queueHistoryOp) {
	rng := rand.New(rand.NewPCG(master, history+1))
	capacity := 1 + rng.IntN(4)
	ops := make([]queueHistoryOp, 8+rng.IntN(9))
	alphabet := [...]queueHistoryOp{
		historyOrdinary, historyMetrics, historyUsage, historyRevs, historyPut,
		historyList, historyPatch, historyConsume, historyFlush,
	}
	for i := range ops[:len(ops)-1] {
		ops[i] = alphabet[rng.IntN(len(alphabet))]
	}
	ops[len(ops)-1] = historyFlush

	switch history {
	case 0: // Capacity-one state.put + droppable sessions.revs + metrics + usage.
		capacity = 1
		copy(ops, []queueHistoryOp{historyPut, historyRevs, historyMetrics, historyUsage, historyFlush})
	case 1: // Puts eventually evict older puts when nothing else can be discarded.
		capacity = 2
		for i := range ops[:len(ops)-1] {
			ops[i] = historyPut
		}
	case 2: // Evict a list that already carries a gap, then deliver two consecutive patches.
		capacity = 2
		copy(ops, []queueHistoryOp{
			historyList, historyPatch, historyPatch, historyOrdinary,
			historyConsume, historyConsume, historyPatch, historyFlush,
		})
	case 3: // The final session arrival is discarded (sessions.revs) while usage survives and flush completes.
		capacity = 1
		copy(ops[len(ops)-5:], []queueHistoryOp{historyFlush, historyPut, historyUsage, historyRevs, historyFlush})
	case 4: // Multiple metrics coalesce to the latest while usage stays ordered and sessions advance.
		capacity = 2
		copy(ops, []queueHistoryOp{historyOrdinary, historyMetrics, historyMetrics, historyUsage, historyUsage, historyRevs, historyFlush})
	}
	return capacity, ops
}

type queueHistoryEntry struct {
	op           queueHistoryOp
	token        string
	previousList string
}

type queueHistoryModel struct {
	capacity     int
	hasMetrics   bool
	metrics      queueHistoryEntry
	usage        []queueHistoryEntry
	waiting      []queueHistoryEntry
	nextLane     uint8
	dropped      int64
	lastSentList string
	lastReadList string
}

func (m *queueHistoryModel) pending() int {
	n := len(m.usage) + len(m.waiting)
	if m.hasMetrics {
		n++
	}
	return n
}

func (m *queueHistoryModel) send(op queueHistoryOp, token string) {
	entry := queueHistoryEntry{op: op, token: token}
	switch op {
	case historyMetrics:
		m.metrics = entry
		m.hasMetrics = true
		return
	case historyUsage:
		m.usage = append(m.usage, entry)
		return
	}
	if op.isList() {
		entry.previousList, m.lastSentList = m.lastSentList, token
	}
	m.waiting = append(m.waiting, entry)
	if len(m.waiting) <= m.capacity {
		return
	}

	// Rank all candidates in the session lane, including the new arrival. Their order breaks ties.
	victim := 0
	for i := 1; i < len(m.waiting); i++ {
		if m.priority(i) < m.priority(victim) {
			victim = i
		}
	}
	m.waiting = slices.Delete(m.waiting, victim, victim+1)
	m.dropped++
}

func (m *queueHistoryModel) priority(i int) int {
	if m.waiting[i].op == historyRevs {
		return 0
	}
	if i == len(m.waiting)-1 {
		return 3
	}
	if m.waiting[i].op == historyPut {
		return 2
	}
	return 1
}

func (op queueHistoryOp) isList() bool {
	return op == historyList || op == historyPatch
}

func (m *queueHistoryModel) read() []string {
	var entry queueHistoryEntry
	for i := uint8(0); i < eventLaneCount; i++ {
		lane := (m.nextLane + i) % eventLaneCount
		switch lane {
		case eventLaneMetrics:
			if m.hasMetrics {
				entry = m.metrics
				m.metrics = queueHistoryEntry{}
				m.hasMetrics = false
				m.nextLane = eventLaneUsage
				return []string{string(entry.op) + " " + entry.token}
			}
		case eventLaneUsage:
			if len(m.usage) > 0 {
				entry = m.usage[0]
				m.usage = m.usage[1:]
				m.nextLane = eventLaneSession
				return []string{string(entry.op) + " " + entry.token}
			}
		case eventLaneSession:
			if len(m.waiting) > 0 {
				entry = m.waiting[0]
				m.waiting = m.waiting[1:]
				m.nextLane = eventLaneMetrics
				trace := make([]string, 0, 2)
				if entry.op.isList() {
					// The wire predecessor is independent of queue survivors. If it was missed,
					// this event needs a gap marker before it can establish the next baseline.
					if entry.previousList != m.lastReadList {
						trace = append(trace, "list gap")
					}
					m.lastReadList = entry.token
				}
				return append(trace, string(entry.op)+" "+entry.token)
			}
		}
	}
	return nil
}

type queueHistoryRun struct {
	queue    machineEventQueue
	model    queueHistoryModel
	trace    []string
	gate     <-chan struct{}
	dropLogs int64
}

func replayQueueHistory(ctx context.Context, capacity int, ops []queueHistoryOp) (step int, err error) {
	r := queueHistoryRun{
		queue: machineEventQueue{maxDepth: capacity, wake: make(chan struct{}, 1)},
		model: queueHistoryModel{capacity: capacity},
	}
	r.queue.handle = func(_ *rpc.Peer, event string, params json.RawMessage) {
		if r.gate != nil {
			<-r.gate
		}
		r.trace = append(r.trace, event+" "+string(params))
	}
	r.queue.onListGap = func() { r.trace = append(r.trace, "list gap") }
	r.queue.logf = func(string, ...any) { r.dropLogs++ }
	for i, op := range ops {
		switch op {
		case historyConsume:
			err = r.consume(nil)
		case historyFlush:
			err = r.flush(ctx)
		default:
			token := strconv.Itoa(i + 1)
			r.model.send(op, token)
			if !r.queue.enqueue(nil, string(op), json.RawMessage(token)) {
				err = fmt.Errorf("enqueue(%s) requested synchronous fallback", op)
			}
		}
		if err == nil {
			err = r.checkQueue()
		}
		if err != nil {
			return i + 1, err
		}
	}
	return len(ops), nil
}

func (r *queueHistoryRun) checkQueue() error {
	r.queue.mu.Lock()
	defer r.queue.mu.Unlock()
	if r.queue.hasMetrics != r.model.hasMetrics {
		return fmt.Errorf("hasMetrics=%t, want %t", r.queue.hasMetrics, r.model.hasMetrics)
	}
	if r.queue.hasMetrics && (r.queue.pendingMetrics.event != string(r.model.metrics.op) || string(r.queue.pendingMetrics.params) != r.model.metrics.token) {
		return fmt.Errorf("metrics=%s %s, want %s %s", r.queue.pendingMetrics.event, r.queue.pendingMetrics.params, r.model.metrics.op, r.model.metrics.token)
	}
	if len(r.queue.usageItems) != len(r.model.usage) {
		return fmt.Errorf("usage depth=%d, want %d", len(r.queue.usageItems), len(r.model.usage))
	}
	for i, queued := range r.queue.usageItems {
		want := r.model.usage[i]
		if queued.event != string(want.op) || string(queued.params) != want.token {
			return fmt.Errorf("usage[%d]=%s %s, want %s %s", i, queued.event, queued.params, want.op, want.token)
		}
	}
	if depth := len(r.queue.items); depth > r.model.capacity || depth != len(r.model.waiting) {
		return fmt.Errorf("depth=%d, want %d (capacity=%d)", depth, len(r.model.waiting), r.model.capacity)
	}
	for i, queued := range r.queue.items {
		want := r.model.waiting[i]
		if queued.event != string(want.op) || string(queued.params) != want.token {
			return fmt.Errorf("queue[%d]=%s %s, want %s %s", i, queued.event, queued.params, want.op, want.token)
		}
	}
	if dropped := r.queue.dropped.Load(); dropped != r.model.dropped {
		return fmt.Errorf("dropped=%d, want %d", dropped, r.model.dropped)
	}
	// The virtual clock is stationary throughout the history, so all drops share one logging window.
	if wantLogs := min(r.model.dropped, 1); r.dropLogs != wantLogs {
		return fmt.Errorf("drop logs=%d, want %d", r.dropLogs, wantLogs)
	}
	return nil
}

func (r *queueHistoryRun) consume(flushed <-chan bool) error {
	r.queue.mu.Lock()
	event, ok := r.queue.popLocked()
	r.queue.mu.Unlock()
	if ok != (r.model.pending() > 0) {
		return fmt.Errorf("consume returned event=%t with %d expected survivors", ok, r.model.pending())
	}
	if !ok {
		return nil
	}

	r.trace = r.trace[:0]
	want := r.model.read()
	if flushed == nil {
		r.queue.dispatch(event)
	} else {
		gate := make(chan struct{})
		r.gate = gate
		go r.queue.dispatch(event)
		synctest.Wait()
		var early error
		select {
		case done := <-flushed:
			early = fmt.Errorf("flush returned %t while dispatch of %s %s was held", done, event.event, event.params)
		default:
		}
		close(gate)
		synctest.Wait()
		r.gate = nil
		if early != nil {
			return early
		}
	}
	if !slices.Equal(r.trace, want) {
		return fmt.Errorf("dispatch trace=%q, want %q", r.trace, want)
	}
	return nil
}

func (r *queueHistoryRun) flush(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	flushed := make(chan bool, 1)
	go func() { flushed <- r.queue.flush(ctx) }()
	synctest.Wait()
	for r.model.pending() > 0 {
		select {
		case done := <-flushed:
			return fmt.Errorf("flush returned %t with %d events left", done, r.model.pending())
		default:
		}
		if err := r.consume(flushed); err != nil {
			return err
		}
	}
	select {
	case done := <-flushed:
		if done {
			return nil
		}
		return fmt.Errorf("flush failed after all survivors completed")
	default:
		return fmt.Errorf("flush still waiting after all survivors completed")
	}
}

// A history has at most 16 operations. Only on failure, search its subsequences
// for the shortest counterexample at the same capacity.
func shortestFailingQueueHistory(ctx context.Context, capacity int, ops []queueHistoryOp) []queueHistoryOp {
	best := ops
	candidate := make([]queueHistoryOp, 0, len(ops))
	for mask := uint(1); mask < 1<<len(ops); mask++ {
		if bits.OnesCount(mask) >= len(best) {
			continue
		}
		candidate = candidate[:0]
		for i, op := range ops {
			if mask&(1<<i) != 0 {
				candidate = append(candidate, op)
			}
		}
		if _, err := replayQueueHistory(ctx, capacity, candidate); err != nil {
			best = slices.Clone(candidate)
		}
	}
	return best
}
