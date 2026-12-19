package histguard

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// page is a decoded source page as the manager's history reader has it: items each reader folds and strips.
type page struct {
	Items []string `json:"items"`
}

func ownPage(p page) page {
	p.Items = slices.Clone(p.Items)
	return p
}

// Identical requests in flight share one fetch and one decode, and each reader gets its own items: one reader's
// changes never reach another's.
func TestReadsShareOneFetchAndDecodeAmongIdenticalRequests(t *testing.T) {
	synctest.Test(t, readsShareOneFetchAndDecode)
}

func readsShareOneFetchAndDecode(t *testing.T) {
	var r Reads[page]
	release := make(chan struct{})
	var fetches, decodes atomic.Int32
	fetch := func(context.Context) (page, error) {
		fetches.Add(1)
		<-release
		var p page
		decodes.Add(1)
		err := json.Unmarshal([]byte(`{"items":["a","b","c"]}`), &p)
		return p, err
	}
	const readers = 8
	got := make([]page, readers)
	var wg sync.WaitGroup
	var entered atomic.Int32
	for i := range readers {
		wg.Go(func() {
			entered.Add(1)
			p, err := r.Do(t.Context(), nil, "same", "m/s", fetch, ownPage)
			if err != nil {
				t.Errorf("reader %d: %v", i, err)
			}
			got[i] = p
		})
	}
	synctest.Wait() // every reader has joined the read in flight
	if fetches.Load() != 1 || entered.Load() != readers {
		t.Fatalf("fetches %d, readers in %d; want 1 and %d", fetches.Load(), entered.Load(), readers)
	}
	close(release)
	wg.Wait()
	if fetches.Load() != 1 || decodes.Load() != 1 {
		t.Fatalf("fetches %d, decodes %d; want one each for %d readers", fetches.Load(), decodes.Load(), readers)
	}
	got[0].Items[0] = "changed"
	for i := 1; i < readers; i++ {
		if !slices.Equal(got[i].Items, []string{"a", "b", "c"}) {
			t.Fatalf("reader %d sees %v after reader 0 changed its own", i, got[i].Items)
		}
	}
}

// Distinct requests of one conversation are read perConversation at a time; another conversation is not held up.
func TestReadsAdmitAFewDistinctReadsPerConversation(t *testing.T) {
	synctest.Test(t, readsAdmitAFewPerConversation)
}

func readsAdmitAFewPerConversation(t *testing.T) {
	var r Reads[page]
	release := make(chan struct{})
	var running, most atomic.Int32
	fetch := func(context.Context) (page, error) {
		n := running.Add(1)
		for {
			m := most.Load()
			if n <= m || most.CompareAndSwap(m, n) {
				break
			}
		}
		<-release
		running.Add(-1)
		return page{}, nil
	}
	var wg sync.WaitGroup
	for i := range 5 {
		wg.Go(func() {
			if _, err := r.Do(t.Context(), nil, string(rune('a'+i)), "m/busy", fetch, ownPage); err != nil {
				t.Error(err)
			}
		})
	}
	synctest.Wait() // the admitted reads are fetching, the others wait for a slot
	if n := running.Load(); n != perConversation {
		t.Fatalf("%d reads of one conversation in flight, want %d", n, perConversation)
	}
	other := make(chan error, 1)
	go func() {
		quick := func(context.Context) (page, error) { return page{}, nil }
		_, err := r.Do(t.Context(), nil, "other", "m/quiet", quick, ownPage)
		other <- err
	}()
	select {
	case err := <-other:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("another conversation waited for a busy one")
	}
	synctest.Wait()
	if n := running.Load(); n != perConversation {
		t.Fatalf("%d reads of one conversation in flight, want %d", n, perConversation)
	}
	close(release)
	wg.Wait()
	if most.Load() != perConversation {
		t.Fatalf("at most %d in flight, want %d", most.Load(), perConversation)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.slots) != 0 || len(r.users) != 0 {
		t.Fatalf("slots left behind: %v %v", r.slots, r.users)
	}
}

// A reader gives up at its own deadline while the shared read goes on for the others; a waiting read stops when the
// service does; an error reaches every reader.
func TestReadsDeadlinesStopAndErrors(t *testing.T) {
	synctest.Test(t, readsDeadlinesStopAndErrors)
}

func readsDeadlinesStopAndErrors(t *testing.T) {
	var r Reads[page]
	release := make(chan struct{})
	slow := func(ctx context.Context) (page, error) {
		select {
		case <-release:
			return page{Items: []string{"x"}}, nil
		case <-ctx.Done():
			return page{}, ctx.Err()
		}
	}
	short, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := r.Do(short, nil, "k", "m/s", slow, ownPage); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("short reader: %v", err)
	}
	done := make(chan page, 1)
	go func() {
		p, _ := r.Do(t.Context(), nil, "k", "m/s", slow, ownPage)
		done <- p
	}()
	synctest.Wait() // the second reader has joined the read the short one started
	close(release)
	if p := <-done; !slices.Equal(p.Items, []string{"x"}) {
		t.Fatalf("the read the short reader started answered %v", p.Items)
	}

	stop, stopService := context.WithCancel(context.Background())
	blocked := func(ctx context.Context) (page, error) { <-ctx.Done(); return page{}, ctx.Err() }
	stopped := make(chan error, 1)
	go func() {
		_, err := r.Do(t.Context(), stop, "stopping", "m/s", blocked, ownPage)
		stopped <- err
	}()
	synctest.Wait() // the read is waiting in its fetch
	stopService()
	select {
	case err := <-stopped:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("stopped read: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the read outlived the service")
	}

	boom := errors.New("node gone")
	if _, err := r.Do(t.Context(), nil, "fails", "m/s", func(context.Context) (page, error) { return page{}, boom }, ownPage); !errors.Is(err, boom) {
		t.Fatalf("error: %v", err)
	}
}

// Three timeouts within a minute start a 30 s hold; timeouts further apart do not; holds that follow each other double
// up to five minutes, and one after a quiet spell starts at 30 s again.
func TestPressureHoldsAfterRepeatedTimeoutsAndBacksOff(t *testing.T) {
	var p Pressure
	t0 := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	at := func(d time.Duration) time.Time { return t0.Add(d) }

	if p.Holding(t0) {
		t.Fatal("the zero Pressure holds")
	}
	for _, d := range []time.Duration{0, 40 * time.Second, 80 * time.Second, 120 * time.Second} {
		if hold := p.Failed(at(d)); hold != 0 {
			t.Fatalf("timeouts 40 s apart started a hold of %s at %s", hold, d)
		}
	}
	if hold := p.Failed(at(130 * time.Second)); hold != firstHold {
		t.Fatalf("third timeout within a minute: hold %s, want %s", hold, firstHold)
	}
	if !p.Holding(at(130*time.Second)) || !p.Holding(at(159*time.Second)) || p.Holding(at(160*time.Second)) {
		t.Fatal("the hold does not last exactly 30 s")
	}
	if hold := p.Failed(at(140 * time.Second)); hold != 0 {
		t.Fatalf("a timeout during a hold started another: %s", hold)
	}

	now := at(160 * time.Second)
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, maxHold, maxHold}
	for i, w := range want {
		hold := failUntilHold(&p, now)
		now = now.Add(strikes * time.Second)
		if hold != w {
			t.Fatalf("hold %d: %s, want %s", i+2, hold, w)
		}
		now = now.Add(hold)
	}

	now = now.Add(maxHold + time.Minute)
	if hold := failUntilHold(&p, now); hold != firstHold {
		t.Fatalf("after a quiet spell: hold %s, want %s", hold, firstHold)
	}
}

// failUntilHold records timeouts a second apart from now until one starts a hold (at most strikes) and returns it.
func failUntilHold(p *Pressure, now time.Time) time.Duration {
	for i := range strikes {
		if hold := p.Failed(now.Add(time.Duration(i) * time.Second)); hold != 0 {
			return hold
		}
	}
	return 0
}
