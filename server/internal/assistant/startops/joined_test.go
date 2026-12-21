package startops

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/wireids"
)

// A same-op retry that joins an attempt still in flight (#26662) gets the conversation that started when that
// attempt ends in doubt: once it settles, the retry reconciles through start.status instead of handing on the cut-off
// failure, and the start never runs twice. A definite failure is handed on as it is, without a reconcile.
func TestJoinedRetryReconcilesAnAttemptThatEndedInDoubt(t *testing.T) {
	for _, c := range []struct {
		name       string
		ends       Outcome
		wantStatus int
		wantBody   string
		reconciles int32
	}{
		{"in doubt", dispatchError(t.Context(), rpc.ErrDropped),
			http.StatusOK, `{"session":{"session_id":"sess-started"}}`, 1},
		{"definite failure", Failed(http.StatusConflict, []byte(`{"code":"launcher_missing","delivered":"none"}`)),
			http.StatusConflict, `{"code":"launcher_missing","delivered":"none"}`, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			st, d := NewMemStore(nil, 64), New()
			const opID = "22222222-2222-4222-8222-222222222222"
			inRun, release := make(chan struct{}), make(chan struct{})
			var runs, reconciles atomic.Int32
			run := func(context.Context, i18n.Lang, proto.StartOpID) Outcome {
				if runs.Add(1) == 1 {
					if ok, err := st.BindAssistantStartTarget(t.Context(), opID, "m1"); err != nil || !ok {
						t.Errorf("bind target = %v, %v", ok, err)
					}
					close(inRun)
					<-release
				}
				return c.ends
			}
			reconcile := func(context.Context, i18n.Lang, proto.StartOpID, wireids.MachineID) (Outcome, bool) {
				reconciles.Add(1)
				return Done(http.StatusOK, []byte(`{"session":{"session_id":"sess-started"}}`)), true
			}
			serve := func() *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				d.ServeStart(t.Context(), st, w, startReq(opID, "extension", "lark", ""), samplePayload("hi"), 5*time.Second, run, reconcile)
				return w
			}
			first := make(chan *httptest.ResponseRecorder, 1)
			go func() { first <- serve() }()
			<-inRun
			retried := make(chan *httptest.ResponseRecorder, 1)
			go func() { retried <- serve() }()
			waitJoined(t, d, opID)
			close(release)
			if w := <-first; w.Code != c.ends.status {
				t.Errorf("the attempt itself = %d %s, want its own %d", w.Code, w.Body, c.ends.status)
			}
			if w := <-retried; w.Code != c.wantStatus || w.Body.String() != c.wantBody {
				t.Errorf("joined retry = %d %s, want %d %s", w.Code, w.Body, c.wantStatus, c.wantBody)
			}
			if runs.Load() != 1 || reconciles.Load() != c.reconciles {
				t.Errorf("runs = %d, reconciles = %d; want 1 and %d", runs.Load(), reconciles.Load(), c.reconciles)
			}
		})
	}
}

// waitJoined waits until a second request waits on opID's flight (the first holds it, blocked in its run).
func waitJoined(t *testing.T, d *Deduper, opID proto.StartOpID) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		d.mu.Lock()
		f := d.inflight[opID]
		d.mu.Unlock()
		if f != nil && f.waiters.Load() > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the retry never joined the attempt in flight")
		}
		time.Sleep(time.Millisecond) // sleep-ok: a poll on the deduper's own state, bounded by the deadline above
	}
}

// UntilConnected calls again only while the manager is not connected to the hub yet, and stops at the first other
// answer or when its context ends.
func TestUntilConnectedWaitsOnlyForTheHubConnection(t *testing.T) {
	var calls int
	if err := UntilConnected(t.Context(), func() error {
		if calls++; calls < 3 {
			return bus.ErrOffline
		}
		return nil
	}); err != nil || calls != 3 {
		t.Errorf("offline twice, then connected: err %v after %d calls, want nil after 3", err, calls)
	}
	other := errors.New("node said no")
	calls = 0
	if err := UntilConnected(t.Context(), func() error { calls++; return other }); !errors.Is(err, other) || calls != 1 {
		t.Errorf("another failure: err %v after %d calls, want it after 1", err, calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	calls = 0
	if err := UntilConnected(ctx, func() error { calls++; return bus.ErrOffline }); !errors.Is(err, bus.ErrOffline) || calls != 1 {
		t.Errorf("ended context: err %v after %d calls, want bus.ErrOffline after 1", err, calls)
	}
}
