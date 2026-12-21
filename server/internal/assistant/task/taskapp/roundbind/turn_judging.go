package roundbind

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Judging counts, by task, the turn ends being handled (a receipt and the judgment after it), so that the sweep leaves
// them alone, and so that a service that stops waits until none is (Wait); once it is stopped for good (Stop), a
// judgment that ends applies nothing: it must not write after the next service has read the store. Work begun with
// Track or Go, or given a context by Ctx or Detach, has a context that Stop ends before it returns, so that whatever it
// would write or ask a model after the stop fails before it is sent. Its lock is a leaf. The zero value is ready to use.
type Judging struct {
	mu      sync.Mutex
	n       map[string]int
	idle    chan struct{} // closed once none is handled (Wait)
	stopped bool
	done    chan struct{}                      // closed by Stop (Done)
	ends    map[uint64]context.CancelCauseFunc // the contexts given out and not released yet: Stop ends them
	last    uint64
	observe func(error)                                     // told each error of a write through Write (Observe)
	bind    func(context.Context) (context.Context, func()) // optional send fence (Bind): ends contexts with the writer lease
}

// ErrStopped is the cause of the end of a context Stop ended (context.Cause).
var ErrStopped = errors.New("stopped for good: the next service takes it up")

// Stop says that no judgment ending from now on is applied (Stopped), ends the waits on Done, and ends every context
// given out, before it returns: none of them is any use after it.
func (j *Judging) Stop() {
	j.mu.Lock()
	if !j.stopped && j.done != nil {
		close(j.done)
	}
	j.stopped = true
	ends := j.ends
	j.ends = nil
	j.mu.Unlock()
	for _, end := range ends {
		end(ErrStopped)
	}
}

// Bind ties every context handed out by Ctx, Detach, Track and Go to an external send fence (the manager's writer
// lease watch): when the fence ends, outward calls under way cancel at once and none starts afterwards.
func (j *Judging) Bind(f func(context.Context) (context.Context, func())) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.bind = f
}

// Ctx is ctx that Stop ends as well, at once (and ended already once Stop was called), and bound to Bind's fence when
// set; release lets it go, and is called once its work is done.
func (j *Judging) Ctx(ctx context.Context) (_ context.Context, release func()) {
	j.mu.Lock()
	bind, stopped := j.bind, j.stopped
	j.mu.Unlock()
	if stopped {
		ctx, end := context.WithCancelCause(ctx)
		end(ErrStopped)
		return ctx, func() {}
	}
	unfence := func() {}
	if bind != nil {
		ctx, unfence = bind(ctx)
	}
	ctx, end := context.WithCancelCause(ctx)
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.stopped {
		end(ErrStopped)
		unfence()
		return ctx, func() {}
	}
	if j.ends == nil {
		j.ends = map[uint64]context.CancelCauseFunc{}
	}
	j.last++
	id := j.last
	j.ends[id] = end
	return ctx, func() {
		j.mu.Lock()
		delete(j.ends, id)
		j.mu.Unlock()
		end(context.Canceled)
		unfence()
	}
}

// Detach is Ctx of ctx's values without its end, for at most d: for work that outlasts its caller, never a stop.
func (j *Judging) Detach(ctx context.Context, d time.Duration) (_ context.Context, release func()) {
	ctx, let := j.Ctx(context.WithoutCancel(ctx))
	ctx, cancel := context.WithTimeout(ctx, d)
	return ctx, func() { cancel(); let() }
}

// Track is Enter with a context of Ctx: leave ends the count and the context. ok false: stopped, nothing is counted,
// and the caller handles nothing (the next service does).
func (j *Judging) Track(ctx context.Context, todo string) (_ context.Context, leave func(), ok bool) {
	if !j.Enter(todo) {
		return ctx, func() {}, false
	}
	ctx, release := j.Ctx(ctx)
	return ctx, func() { release(); j.Add(todo, -1) }, true
}

// After waits d and says whether it did: false when ctx ends or Stop is called first, or by the time d is up. A
// judgment waiting to ask the model again stops waiting at once: a service is not kept past its drain by a wait whose
// end applies nothing.
func (j *Judging) After(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return !j.Stopped()
	case <-ctx.Done():
	case <-j.Done():
	}
	return false
}

// Done is closed once Stop is called (After).
func (j *Judging) Done() <-chan struct{} {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.done == nil {
		j.done = make(chan struct{})
		if j.stopped {
			close(j.done)
		}
	}
	return j.done
}

// Stopped says whether Stop was called.
func (j *Judging) Stopped() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.stopped
}

// Add counts n more turn ends of task todo being handled (-1: one is done).
func (j *Judging) Add(todo string, n int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.n == nil {
		j.n = map[string]int{}
	}
	if j.n[todo] += n; j.n[todo] <= 0 {
		delete(j.n, todo)
	}
	if len(j.n) == 0 && j.idle != nil {
		close(j.idle)
		j.idle = nil
	}
}

// Enter counts one more turn end of task todo being handled, unless Stop was called: then it counts nothing and says
// false, and the caller handles nothing (the next service does), so that Wait never misses a turn end begun after it.
func (j *Judging) Enter(todo string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.stopped {
		return false
	}
	if j.n == nil {
		j.n = map[string]int{}
	}
	j.n[todo]++
	return true
}

// Write is the gate of task supervision's store writes. Once Stop was called it writes nothing and says ErrStopped,
// whatever ctx the caller has. Until then write runs counted, so that Wait waits for it: a write begun before the stop
// lands before the drain ends (half of a change is never left for the next service), none after it. ctx is the caller's:
// a path that must not outlast the stop has one from Track, Go, Ctx or Detach. A write's error is told to Observe's f too.
func (j *Judging) Write(ctx context.Context, write func(context.Context) error) error {
	if !j.Enter("") {
		return ErrStopped
	}
	defer j.Add("", -1)
	err := write(ctx)
	if err != nil {
		j.mu.Lock()
		observe := j.observe
		j.mu.Unlock()
		if observe != nil {
			observe(err)
		}
	}
	return err
}

// Observe has f told each error of a write through Write (the manager's: a lost writer lease stops it).
func (j *Judging) Observe(f func(error)) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.observe = f
}

// ErrStale is the error of a whole write over a revision other than the one read or written last (ReadWhole,
// WriteWhole): another service wrote the setting since.
var ErrStale = errors.New("written by another service since read here")

// RevisionStore is a RoundStore that keeps a revision of each setting (the manager database).
type RevisionStore interface {
	SettingWithRevision(ctx context.Context, key string, out any) (int64, bool, error)
	CompareSettingRevision(ctx context.Context, key string, expectedRev int64, value any) (int64, bool, error)
}

// ReadWhole reads setting key of st into out, with its revision when st keeps them (RevisionStore; else 0).
func ReadWhole(ctx context.Context, st RoundStore, key string, out any) (rev int64, found bool, err error) {
	if rs, ok := st.(RevisionStore); ok {
		return rs.SettingWithRevision(ctx, key, out)
	}
	found, err = st.Setting(ctx, key, out)
	return 0, found, err
}

// WriteWhole writes value whole as setting key of st, through Write: when st keeps revisions, only over *rev, the one
// read or written last (else ErrStale, and nothing is written), and *rev is the new one once it is written.
func (j *Judging) WriteWhole(ctx context.Context, st RoundStore, key string, rev *int64, value any) error {
	return j.Write(ctx, func(ctx context.Context) error {
		rs, ok := st.(RevisionStore)
		if !ok {
			return st.PutSetting(ctx, key, value)
		}
		next, saved, err := rs.CompareSettingRevision(ctx, key, *rev, value)
		if err == nil && !saved {
			return ErrStale
		}
		if saved {
			*rev = next
		}
		return err
	})
}

// Gated is st with its writes through Write (nil: nil); its reads are st's.
func (j *Judging) Gated(st RoundStore) RoundStore {
	if st == nil {
		return nil
	}
	return gatedStore{st, j}
}

// Put writes key to st through Write (nil st is a no-op).
func (j *Judging) Put(ctx context.Context, st RoundStore, key string, value any) error {
	if st == nil {
		return nil
	}
	return j.Write(ctx, func(ctx context.Context) error { return st.PutSetting(ctx, key, value) })
}

// DetachPut writes key to st through Write on a detached context bounded by d (ended by Stop and any Bind fence).
func (j *Judging) DetachPut(ctx context.Context, d time.Duration, st RoundStore, key string, value any) error {
	if st == nil {
		return nil
	}
	wctx, cancel := j.Detach(ctx, d)
	defer cancel()
	return j.Put(wctx, st, key, value)
}

// TrackTimeout is Track with a timeout of d, returning ok=false once stopped or when the bound fence already ended.
func (j *Judging) TrackTimeout(ctx context.Context, todo string, d time.Duration) (_ context.Context, leave func(), ok bool) {
	ctx, stop, admitted := j.Track(ctx, todo)
	if !admitted {
		return ctx, func() {}, false
	}
	if ctx.Err() != nil {
		stop()
		return ctx, func() {}, false
	}
	ctx, cancel := context.WithTimeout(ctx, d)
	return ctx, func() { cancel(); stop() }, true
}

// RunTimeout runs fn under TrackTimeout when not stopped and the bound fence holds.
func (j *Judging) RunTimeout(ctx context.Context, todo string, d time.Duration, fn func(context.Context)) {
	ctx, leave, ok := j.TrackTimeout(ctx, todo, d)
	if !ok {
		return
	}
	defer leave()
	fn(ctx)
}

type gatedStore struct {
	RoundStore
	j *Judging
}

func (g gatedStore) PutSetting(ctx context.Context, key string, value any) error {
	return g.j.Write(ctx, func(ctx context.Context) error { return g.RoundStore.PutSetting(ctx, key, value) })
}

// Go runs f on a goroutine of its own, counted as a turn end of task todo being handled, with ctx as Track gives it,
// unless Stop was called: then it runs nothing and says false.
func (j *Judging) Go(ctx context.Context, todo string, f func(context.Context)) bool {
	ctx, leave, ok := j.Track(ctx, todo)
	if !ok {
		return false
	}
	go func() {
		defer leave()
		f(ctx)
	}()
	return true
}

// Has says whether a turn end of task todo is being handled.
func (j *Judging) Has(todo string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.n[todo] > 0
}

// Wait returns once no turn end is being handled.
func (j *Judging) Wait() {
	j.mu.Lock()
	if len(j.n) == 0 {
		j.mu.Unlock()
		return
	}
	if j.idle == nil {
		j.idle = make(chan struct{})
	}
	idle := j.idle
	j.mu.Unlock()
	<-idle
}
