package coalesce_test

import (
	"fmt"
	"runtime"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"weak"

	"github.com/nwverse/persona/server/internal/assistant/coalesce"
)

// row stands in for one row of a large list.
type row struct {
	key string
	n   int
}

// list is key's value numbered n: one row carrying the number.
func list(key string, n int) []row { return []row{{key: key, n: n}} }

// queue stands in for an ordered work queue: one consumer runs what was queued, in order, from a bounded buffer.
type queue struct {
	ch   chan func()
	done chan struct{}
	stop sync.Once
}

func newQueue(t *testing.T, room int) *queue {
	t.Helper()
	q := &queue{ch: make(chan func(), room), done: make(chan struct{})}
	go func() {
		defer close(q.done)
		for f := range q.ch {
			f()
		}
	}()
	t.Cleanup(q.end)
	return q
}

func (q *queue) add(f func()) { q.ch <- f }

// end stops the consumer once what was queued has run, and waits for it.
func (q *queue) end() {
	q.stop.Do(func() { close(q.ch) })
	<-q.done
}

// hold keeps the consumer busy on one entry until release (at the latest when the test ends).
func (q *queue) hold(t *testing.T) (release func()) {
	t.Helper()
	held, gate := make(chan struct{}), make(chan struct{})
	q.add(func() {
		close(held)
		<-gate
	})
	<-held
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	return release
}

// drain waits until what was queued so far has run.
func (q *queue) drain(t *testing.T) {
	t.Helper()
	done := make(chan struct{})
	q.add(func() { close(done) })
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the queue did not drain")
	}
}

// handled is what the drains handed over ("key:n") and the other queued work's marks, in the queue's order.
type handled struct {
	mu  sync.Mutex
	got []string
}

func (h *handled) add(s string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.got = append(h.got, s)
}

func (h *handled) all() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.got)
}

func (h *handled) take(v []row) { h.add(fmt.Sprintf("%s:%d", v[0].key, v[0].n)) }

// Many values for a few keys while the consumer is busy: each key keeps one value and one drain waiting, keys do not
// replace each other's, and each key's newest value is handed over once.
func TestLatestKeepsTheNewestValuePerKey(t *testing.T) {
	q := newQueue(t, 4096)
	var l coalesce.Latest[string, []row]
	var h handled
	release := q.hold(t)
	keys := []string{"m1", "m2", "m3"}
	for i := range 1000 {
		for _, k := range keys {
			l.Put(k, list(k, i), q.add, h.take)
		}
	}
	if n := l.Waiting(); n != len(keys) {
		t.Fatalf("%d values waiting, want one per key (%d)", n, len(keys))
	}
	if n := len(q.ch); n != len(keys) {
		t.Fatalf("%d drains queued, want one per key (%d)", n, len(keys))
	}
	release()
	q.drain(t)
	if got, want := h.all(), []string{"m1:999", "m2:999", "m3:999"}; !slices.Equal(got, want) {
		t.Fatalf("handed %q, want %q", got, want)
	}
	if n := l.Waiting(); n != 0 {
		t.Fatalf("%d values left waiting", n)
	}
}

// With the consumer busy, putting more values than the queue has room for never waits on it.
func TestLatestNeverWaitsOnABusyQueue(t *testing.T) {
	q := newQueue(t, 4096)
	var l coalesce.Latest[string, []row]
	var h handled
	release := q.hold(t)
	const values = 5000 // more than the queue's room
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range values {
			l.Put("m1", list("m1", i), q.add, h.take)
			l.Put("m2", list("m2", i), q.add, h.take)
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		release()
		t.Fatal("a Put waited on the busy queue")
	}
	if n := len(q.ch); n != 2 {
		t.Fatalf("%d drains queued, want one per key", n)
	}
	release()
	q.drain(t)
	if got, want := h.all(), []string{"m1:4999", "m2:4999"}; !slices.Equal(got, want) {
		t.Fatalf("handed %q, want %q", got, want)
	}
}

// A replacing value waits where the replaced one waited: the other work queued keeps its order and all of it runs.
func TestLatestKeepsTheOrderOfOtherQueuedWork(t *testing.T) {
	q := newQueue(t, 4096)
	var l coalesce.Latest[string, []row]
	var h handled
	release := q.hold(t)
	mark := func(s string) { q.add(func() { h.add(s) }) }
	mark("a")
	l.Put("m1", list("m1", 1), q.add, h.take)
	mark("b")
	l.Put("m1", list("m1", 2), q.add, h.take)
	mark("c")
	l.Put("m2", list("m2", 1), q.add, h.take)
	mark("d")
	release()
	q.drain(t)
	if got, want := h.all(), []string{"a", "m1:2", "b", "c", "m2:1", "d"}; !slices.Equal(got, want) {
		t.Fatalf("ran %q, want %q", got, want)
	}
}

// A value that comes while the key's last one is handled is handed over after it, the newest of those that came.
func TestLatestHandsOverAValueThatCameWhileItRan(t *testing.T) {
	q := newQueue(t, 4096)
	var l coalesce.Latest[string, []row]
	var h handled
	inside, gate := make(chan struct{}), make(chan struct{})
	var first, opened sync.Once
	open := func() { opened.Do(func() { close(gate) }) }
	t.Cleanup(open)
	handle := func(v []row) {
		h.take(v)
		first.Do(func() {
			close(inside)
			<-gate
		})
	}
	l.Put("m1", list("m1", 1), q.add, handle)
	select {
	case <-inside:
	case <-time.After(10 * time.Second):
		t.Fatal("the first value was not handed over")
	}
	l.Put("m1", list("m1", 2), q.add, handle)
	l.Put("m1", list("m1", 3), q.add, handle)
	if n := l.Waiting(); n != 1 {
		t.Fatalf("%d values waiting, want the newest one", n)
	}
	open()
	q.drain(t)
	if got, want := h.all(), []string{"m1:1", "m1:3"}; !slices.Equal(got, want) {
		t.Fatalf("handed %q, want %q", got, want)
	}
}

// Producers on several goroutines while the consumer runs: each key's values are handed over in order, none twice,
// and its last value is handed over last.
func TestLatestUnderConcurrentPuts(t *testing.T) {
	q := newQueue(t, 64)
	var l coalesce.Latest[string, []row]
	var mu sync.Mutex
	seen := map[string][]int{}
	handle := func(v []row) {
		mu.Lock()
		defer mu.Unlock()
		seen[v[0].key] = append(seen[v[0].key], v[0].n)
	}
	keys := []string{"m1", "m2", "m3", "m4"}
	const values = 2000
	var wg sync.WaitGroup
	for _, k := range keys {
		wg.Go(func() {
			for i := range values {
				l.Put(k, list(k, i), q.add, handle)
			}
		})
	}
	wg.Wait()
	q.drain(t)
	mu.Lock()
	defer mu.Unlock()
	for _, k := range keys {
		got := seen[k]
		if len(got) == 0 || got[len(got)-1] != values-1 || !slices.IsSorted(got) || len(slices.Compact(slices.Clone(got))) != len(got) {
			t.Fatalf("%s handed %v, want rising numbers ending at %d", k, got, values-1)
		}
	}
	if n := l.Waiting(); n != 0 {
		t.Fatalf("%d values left waiting", n)
	}
}

// putWeakly puts key's value n and returns a weak pointer to its rows, so the caller holds nothing of it.
//
//go:noinline
func putWeakly(l *coalesce.Latest[string, []row], q *queue, key string, n int) weak.Pointer[row] {
	v := list(key, n)
	l.Put(key, v, q.add, func([]row) {})
	return weak.Make(&v[0])
}

// A replaced value is garbage at once, and the newest one once it is handed over: nothing waiting keeps old values.
func TestLatestLetsReplacedValuesGo(t *testing.T) {
	q := newQueue(t, 4096)
	var l coalesce.Latest[string, []row]
	release := q.hold(t)
	rows := make([]weak.Pointer[row], 0, 100)
	for i := range 100 {
		rows = append(rows, putWeakly(&l, q, "m1", i))
	}
	runtime.GC()
	runtime.GC()
	for i, r := range rows[:len(rows)-1] {
		if r.Value() != nil {
			t.Fatalf("replaced value %d is still reachable", i)
		}
	}
	if rows[len(rows)-1].Value() == nil {
		t.Fatal("the waiting value was collected before it was handed over")
	}
	release()
	q.drain(t)
	runtime.GC()
	runtime.GC()
	if rows[len(rows)-1].Value() != nil {
		t.Fatal("the value handed over is still reachable")
	}
}

// Once the queue has settled nothing waits, and ending the queue leaves no goroutine blocked (the bubble fails on one).
func TestLatestLeavesNothingBehind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newQueue(t, 4096)
		var l coalesce.Latest[string, []row]
		var h handled
		for i := range 200 {
			l.Put("m1", list("m1", i), q.add, h.take)
			l.Put("m2", list("m2", i), q.add, h.take)
		}
		synctest.Wait()
		if n := l.Waiting(); n != 0 {
			t.Fatalf("%d values left waiting", n)
		}
		last := map[string]string{}
		got := h.all()
		for _, e := range got {
			last[e[:2]] = e
		}
		if len(got) > 400 || last["m1"] != "m1:199" || last["m2"] != "m2:199" {
			t.Fatalf("handed %q, want each key's newest value last", got)
		}
		q.end()
	})
}
