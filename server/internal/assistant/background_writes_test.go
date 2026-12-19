package assistant

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

type workWriteFaultStore struct {
	workMemStore
	put func(context.Context, db.SessionWork) error
	add func(context.Context, db.WorkEvent) error
}

func (st *workWriteFaultStore) PutSessionWork(ctx context.Context, w db.SessionWork) error {
	return st.put(ctx, w)
}

func (st *workWriteFaultStore) AddWorkEvent(ctx context.Context, e db.WorkEvent) error {
	return st.add(ctx, e)
}

func TestSessionWorkRetryPreservesOrderAndAllowsOtherSessions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := &workWriteFaultStore{}
		s := New(Options{Store: func() Store { return st }})
		older := db.SessionWork{MachineID: "box", SessionID: "one", Work: proto.WorkState{Line: "older"}}
		newer := older
		newer.Work.Line = "newer"
		started, release := make(chan struct{}), make(chan struct{})
		var writes []string
		st.put = func(ctx context.Context, w db.SessionWork) error {
			if w.SessionID == older.SessionID {
				writes = append(writes, w.Work.Line)
				if len(writes) == 1 {
					close(started)
					<-release
					return syscall.ECONNRESET
				}
			}
			return st.workMemStore.PutSessionWork(ctx, w)
		}
		oldDone := make(chan struct{})
		go func() { defer close(oldDone); s.saveWork(older) }()
		<-started
		newDone := make(chan struct{})
		go func() { defer close(newDone); s.saveWork(newer) }()
		s.saveWork(db.SessionWork{MachineID: "box", SessionID: "two"})
		close(release)
		<-oldDone
		<-newDone
		if !slices.Equal(writes, []string{"older", "older", "newer"}) {
			t.Fatalf("same-session writes out of order: %v", writes)
		}
	})
}

func TestSessionWorkWaitingForWriteHonorsCallerCancel(t *testing.T) {
	st := &workWriteFaultStore{}
	s := New(Options{Hub: newFakeHub(), Store: func() Store { return st }})
	runCtx, stop := context.WithCancel(t.Context())
	defer stop()
	s.running.Store(&runCtx)
	started, release, writeDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	st.put = func(ctx context.Context, _ db.SessionWork) error {
		close(started)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-release:
			return nil
		}
	}
	go func() { defer close(writeDone); s.saveWork(db.SessionWork{MachineID: "box", SessionID: "one"}) }()
	<-started
	defer func() { close(release); <-writeDone }()
	ctx, cancel := context.WithCancel(runCtx)
	answer := make(chan error, 1)
	go func() {
		answer <- s.deferWorkCard(ctx, proto.Interaction{ID: "ask", MachineID: "box", SessionID: "one"}, "")
	}()
	cancel()
	select {
	case err := <-answer:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("canceled card write returned %v", err)
		}
	case <-time.After(time.Second):
		t.Error("canceled card write waited for another caller to release the lock")
	}
	stop()
	select {
	case <-writeDone:
	case <-time.After(time.Second):
		t.Error("active session write ignored service shutdown")
	}
}

var usageCheckpointModelSequence atomic.Uint64

func TestModelUsageWriteSurvivesCheckpoint(t *testing.T) {
	run := func(t *testing.T) {
		st := &usageStore{downStore: &downStore{memStore: &memStore{}}}
		st.wait = func(ctx context.Context) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(37 * time.Second):
				return nil
			}
		}
		s := New(Options{Hub: newFakeHub(), Devices: &viaDevs{run: true, usage: ai.Usage{InputTokens: 11}}, Store: func() Store { return st }})
		// The process-wide CLI gate keeps a wake channel owned by this bubble.
		// Give each invocation its own gate key, including repeated runs of the same test name.
		model := fmt.Sprintf("usage-checkpoint-%d", usageCheckpointModelSequence.Add(1))
		c := s.models().CountedClient("test", "", "test", ai.Config{ViaMachine: "server", RunLauncher: "codex", Model: model})
		start := time.Now()
		if _, err := c.Complete(t.Context(), "", "example", 16); err != nil {
			t.Fatal(err)
		}
		if time.Since(start) != 0 {
			t.Error("the model reply waited for its usage write")
		}
		s.waitWorkEvents()
		if len(st.calls) != 1 || st.calls[0].InputTokens != 11 {
			t.Fatalf("counted calls: %+v", st.calls)
		}
	}

	// A single test run should catch gate reuse across bubbles.
	synctest.Test(t, run)
	synctest.Test(t, run)
}

func TestWorkEventWriteSurvivesCheckpoint(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := &workWriteFaultStore{}
		st.add = func(ctx context.Context, e db.WorkEvent) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(37 * time.Second):
				return st.workMemStore.AddWorkEvent(ctx, e)
			}
		}
		s := New(Options{Store: func() Store { return st }})
		s.workEvent("box", "one", "answered", nil)
		s.waitWorkEvents()
		if len(st.events) != 1 || st.events[0].Kind != "answered" {
			t.Fatalf("recorded events: %+v", st.events)
		}
	})
}

// relayPut is a PutSetting of st whose relay queue writes go to put; its other writes pass through.
func relayPut(st *memOver, put func(context.Context, relayState) error) func(context.Context, string, any) error {
	return func(ctx context.Context, key string, value any) error {
		if key == relayKey {
			return put(ctx, value.(relayState))
		}
		return st.memStore.PutSetting(ctx, key, value)
	}
}

func TestConversationRelayRetryWritesLatestSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := &memOver{memStore: &memStore{}}
		s := New(Options{Store: func() Store { return st }})
		s.relays.loaded = true
		s.relays.roundsFrom = map[string]time.Time{}
		recovered := time.Now().Add(37 * time.Second)
		saved := make(chan relayState, 1)
		st.putSetting = relayPut(st, func(ctx context.Context, state relayState) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Until(recovered)):
				saved <- state
				return nil
			}
		})
		s.userSpoke("one")
		synctest.Wait()
		if !s.relays.mu.TryLock() {
			t.Fatal("relay retry held the lock during backoff")
		}
		s.relays.mu.Unlock()
		s.userSpoke("two")
		select {
		case got := <-saved:
			if len(got.Spoke) != 2 || got.Spoke["one"].IsZero() || got.Spoke["two"].IsZero() {
				t.Fatalf("saved stale relay state: %+v", got.Spoke)
			}
		case <-time.After(40 * time.Second):
			t.Fatal("relay state was never saved after checkpoint")
		}
	})
}

// A relay save made once the manager's run context has ended (the manager is stopping, or a test stopped its timers
// that way) is still written, under its own timeout (#18491): it had failed at once with context canceled, losing the
// queue change.
func TestConversationRelaySaveAfterRunEnds(t *testing.T) {
	st := &memOver{memStore: &memStore{}}
	s := New(Options{Store: func() Store { return st }})
	s.relays.loaded = true
	s.relays.roundsFrom = map[string]time.Time{}
	run, stop := context.WithCancel(t.Context())
	s.running.Store(&run)
	stop()
	var saved []relayState
	st.putSetting = relayPut(st, func(ctx context.Context, state relayState) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > relayWriteTimeout {
			t.Errorf("relay save without its %s timeout (deadline %v, %v)", relayWriteTimeout, deadline, ok)
		}
		saved = append(saved, state)
		return nil
	})
	s.userSpoke("one") // a best-effort save
	s.relays.mu.Lock()
	err := s.saveRelayLocked() // the one a supervision queue waits on
	s.relays.mu.Unlock()
	if err != nil || len(saved) != 2 || saved[0].Spoke["one"].IsZero() {
		t.Fatalf("relay saves after the run ended: %v, %d written", err, len(saved))
	}
}

func TestConversationRelayRetryStopsOnShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := &memOver{memStore: &memStore{}}
		s := New(Options{Store: func() Store { return st }})
		s.relays.loaded = true
		s.relays.roundsFrom = map[string]time.Time{}
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		s.running.Store(&ctx)
		retrying := make(chan struct{})
		canceled := make(chan error, 1)
		attempts := 0
		st.putSetting = relayPut(st, func(ctx context.Context, _ relayState) error {
			attempts++
			if attempts == 1 {
				return syscall.ECONNRESET
			}
			if attempts == 2 {
				close(retrying)
				<-ctx.Done()
				canceled <- ctx.Err()
			}
			return syscall.ECONNRESET
		})
		s.userSpoke("one")
		select {
		case <-retrying:
		case <-time.After(5 * time.Second):
			t.Fatal("relay retry did not start")
		}
		stop()
		synctest.Wait()
		select {
		case err := <-canceled:
			if !errors.Is(err, context.Canceled) || attempts != 2 {
				t.Fatalf("canceled relay write: %v after %d attempts", err, attempts)
			}
		default:
			t.Fatal("service shutdown did not cancel the in-flight relay write")
		}
	})
}

func TestSpawnedRelayReportIsRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := &memOver{memStore: &memStore{}}
		s := New(Options{Store: func() Store { return st }})
		s.relays.loaded = true
		s.relays.st.Spawned = map[string]spawnedConv{"child": {Parent: "parent", At: time.Now()}}
		stored := make(chan bool, 1)
		attempts := 0
		st.putSetting = relayPut(st, func(_ context.Context, state relayState) error {
			attempts++
			if attempts == 1 {
				return syscall.ECONNRESET
			}
			stored <- state.Spawned["child"].Reported
			return nil
		})
		s.spawnReported("child", "parent")
		select {
		case reported := <-stored:
			if !reported {
				t.Fatal("retry lost the spawned conversation's report")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("spawned conversation's report was not saved")
		}
	})
}
