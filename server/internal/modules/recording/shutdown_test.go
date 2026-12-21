package recording

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"

	"github.com/nwverse/persona/server/internal/extwire"
)

func TestLiveJobWriterJoinsModuleShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &Recordings{}
		r := &hubRun{s: s}
		ctx, cancel := context.WithCancel(context.Background())
		j := &liveJob{run: r, ctx: ctx, cancel: cancel, q: make(chan jobOut)}
		s.hubTr.wg.Add(1) // the counted runJob that starts the writer
		wait := startModuleWait(s)
		synctest.Wait()
		j.startWriter()
		s.hubTr.wg.Done() // runJob returns while its writer is still alive

		synctest.Wait()
		requireModulePending(t, wait)
		j.close()
		synctest.Wait()
		requireModuleDone(t, wait)
	})
}

func TestPhoneSocketWriterJoinsModuleShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &Recordings{}
		p := newPhoneSocket(context.Background(), nil, &s.hubTr.wg)

		wait := startModuleWait(s)
		synctest.Wait()
		requireModulePending(t, wait)
		close(p.out)
		synctest.Wait()
		requireModuleDone(t, wait)
		requireClosed(t, p.done, "the phone socket writer")
	})
}

func TestAudioStartTimeoutDrainsBeforeShutdown(t *testing.T) {
	h := newHubFixture(t)
	recTimings(h.s, map[string]time.Duration{"audioStartWait": 20 * time.Millisecond}, nil)
	h.hubUpload(meetingRec, 1, nil)
	p := dialPhone(t, h.sockets, meetingRec)
	if frame := p.wait("error", 1); frame["code"] != codeBadFrame || frame["fatal"] != true {
		t.Fatalf("audio-start error = %v, want fatal %s", frame, codeBadFrame)
	}
	if status := p.waitClosed(); status != websocket.StatusPolicyViolation {
		t.Fatalf("audio-start close status = %d, want 1008", status)
	}
	if got := len(p.of("error")); got != 1 {
		t.Fatalf("audio-start error frames = %d, want 1", got)
	}
	if got := len(p.of("ready")); got != 0 {
		t.Fatalf("audio-start ready frames = %d, want 0", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.s.Recordings.Wait(ctx); err != nil {
		t.Fatalf("Recordings.Wait after audio-start timeout: %v", err)
	}
}

func TestEndJobTimerJoinsModuleShutdown(t *testing.T) {
	t.Run("canceled with its job", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &Recordings{}
			r := &hubRun{s: s, wake: make(chan struct{})}
			ctx, cancel := context.WithCancel(context.Background())
			j := &liveJob{run: r, ctx: ctx, cancel: cancel, q: make(chan jobOut, 1)}
			r.job = j
			r.mu.Lock()
			r.endJobLocked(j)
			r.endJobLocked(j) // ending is idempotent: no second timer or queued end
			r.mu.Unlock()
			if len(j.q) != 1 {
				t.Fatalf("queued end frames = %d, want 1", len(j.q))
			}
			out := <-j.q
			if out.f == nil || out.f.Type != extwire.TFEnd {
				t.Fatalf("queued frame = %+v, want end", out.f)
			}

			wait := startModuleWait(s)
			synctest.Wait()
			requireModulePending(t, wait)
			j.close()
			synctest.Wait()
			requireModuleDone(t, wait)
			synctest.Sleep(defaults.audioEndWait + time.Nanosecond)
			if r.job != j {
				t.Fatal("the canceled end timer dropped its job")
			}
		})
	})

	t.Run("already closed job", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &Recordings{}
			r := &hubRun{s: s, wake: make(chan struct{})}
			ctx, cancel := context.WithCancel(context.Background())
			j := &liveJob{run: r, ctx: ctx, cancel: cancel, q: make(chan jobOut, 1)}
			r.job = j
			j.close()
			r.mu.Lock()
			r.endJobLocked(j)
			r.mu.Unlock()

			wait := startModuleWait(s)
			synctest.Wait()
			requireModuleDone(t, wait)
			synctest.Sleep(defaults.audioEndWait + time.Nanosecond)
			if r.job != j {
				t.Fatal("a timer installed after job closure dropped the closed job")
			}
		})
	})

	t.Run("callback in flight", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &Recordings{}
			r := &hubRun{s: s, wake: make(chan struct{})}
			ctx, cancel := context.WithCancel(context.Background())
			callbackStarted := make(chan struct{})
			releaseCallback := make(chan struct{})
			j := &liveJob{run: r, ctx: ctx, q: make(chan jobOut, 1)}
			j.cancel = func() {
				close(callbackStarted)
				<-releaseCallback
				cancel()
			}
			r.job = j
			r.mu.Lock()
			r.endJobLocked(j)
			r.mu.Unlock()

			wait := startModuleWait(s)
			synctest.Sleep(defaults.audioEndWait + time.Nanosecond)
			<-callbackStarted
			synctest.Wait()
			requireModulePending(t, wait)
			close(releaseCallback)
			synctest.Wait()
			requireModuleDone(t, wait)
		})
	})

	t.Run("expires normally", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &Recordings{}
			r := &hubRun{s: s, wake: make(chan struct{})}
			ctx, cancel := context.WithCancel(context.Background())
			j := &liveJob{run: r, ctx: ctx, cancel: cancel, q: make(chan jobOut, 1)}
			r.job = j
			r.mu.Lock()
			r.endJobLocked(j)
			r.mu.Unlock()

			wait := startModuleWait(s)
			synctest.Sleep(defaults.audioEndWait + time.Nanosecond)
			synctest.Wait()
			requireModuleDone(t, wait)
			if r.job != nil {
				t.Fatal("the expired end timer did not drop its job")
			}
		})
	})
}

func TestTrackedAfterFuncBarrier(t *testing.T) {
	t.Run("stopped before firing", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var wg sync.WaitGroup
			fired := &atomic.Bool{}
			stop := trackedAfterFunc(&wg, time.Minute, func() { fired.Store(true) })
			wait := waitGroupDone(&wg)
			synctest.Wait()
			requireOpen(t, wait, "the timer barrier before expiry")
			if !stop() {
				t.Fatal("stopping a pending timer returned false")
			}
			if stop() {
				t.Fatal("stopping a timer twice returned true twice")
			}
			synctest.Wait()
			requireClosed(t, wait, "the timer barrier after a successful stop")
			synctest.Sleep(2 * time.Minute)
			if fired.Load() {
				t.Fatal("a stopped timer ran its callback")
			}
		})
	})

	t.Run("callback owns the barrier after starting", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var wg sync.WaitGroup
			started := make(chan struct{})
			release := make(chan struct{})
			stop := trackedAfterFunc(&wg, time.Minute, func() {
				close(started)
				<-release
			})
			wait := waitGroupDone(&wg)
			synctest.Sleep(time.Minute)
			<-started
			if stop() {
				t.Fatal("stopping a running callback returned true")
			}
			if stop() {
				t.Fatal("a repeated stop released the running callback")
			}
			synctest.Wait()
			requireOpen(t, wait, "the timer barrier while its callback is running")
			close(release)
			synctest.Wait()
			requireClosed(t, wait, "the timer barrier after its callback returned")
		})
	})
}

func TestKeepAlivePingJoinsSocketShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		p := &phoneSocket{ctx: ctx, done: make(chan struct{})}
		started := make(chan struct{})
		releasePing := make(chan struct{})
		p.ping = func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			<-releasePing
			return ctx.Err()
		}
		heard := &atomic.Int64{}
		heard.Store(time.Now().UnixNano())
		var helpers sync.WaitGroup
		helpers.Add(1)
		go func() {
			defer helpers.Done()
			p.keepAlive(heard, time.Second, &helpers)
		}()
		synctest.Sleep(time.Second)
		<-started

		helpersDone := waitGroupDone(&helpers)
		synctest.Wait()
		requireOpen(t, helpersDone, "socket helpers while a ping is in flight")
		cancel()
		synctest.Wait()
		requireOpen(t, helpersDone, "socket helpers while the canceled ping is still finishing")
		close(releasePing)
		synctest.Wait()
		requireClosed(t, helpersDone, "socket helpers after the canceled ping returned")
	})
}

type shutdownRequestKey struct{}

type shutdownRunHost struct {
	Host
	ctx context.Context
}

func (h shutdownRunHost) RunCtx() context.Context { return h.ctx }

func TestDeleteRoomSweepLifecycle(t *testing.T) {
	t.Run("request cancel is detached and module cancel is honored", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			runCtx, stopRun := context.WithCancel(context.Background())
			requestCtx, cancelRequest := context.WithCancel(context.WithValue(context.Background(), shutdownRequestKey{}, "kept"))
			s := &Recordings{h: shutdownRunHost{ctx: runCtx}}
			started := make(chan struct{})
			canceled := make(chan struct{})
			releaseWorker := make(chan struct{})
			s.backgroundFromRequest(requestCtx, func(ctx context.Context) {
				if got := ctx.Value(shutdownRequestKey{}); got != "kept" {
					t.Errorf("request value = %v, want kept", got)
				}
				close(started)
				<-ctx.Done()
				close(canceled)
				<-releaseWorker
			})
			<-started
			wait := startModuleWait(s)
			cancelRequest()
			synctest.Wait()
			requireModulePending(t, wait)
			requireOpen(t, canceled, "the DELETE room sweep after request cancellation")

			stopRun()
			synctest.Wait()
			requireClosed(t, canceled, "the DELETE room sweep after module cancellation")
			requireModulePending(t, wait)
			close(releaseWorker)
			synctest.Wait()
			requireModuleDone(t, wait)
		})
	})

	t.Run("already canceled module", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			runCtx, stopRun := context.WithCancel(context.Background())
			stopRun()
			s := &Recordings{h: shutdownRunHost{ctx: runCtx}}
			entered := make(chan struct{})
			s.backgroundFromRequest(context.Background(), func(ctx context.Context) {
				close(entered)
				<-ctx.Done()
			})
			<-entered
			wait := startModuleWait(s)
			synctest.Wait()
			requireModuleDone(t, wait)
		})
	})

	t.Run("normal completion releases the shutdown hook", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			runCtx, stopRun := context.WithCancel(context.Background())
			s := &Recordings{h: shutdownRunHost{ctx: runCtx}}
			started := make(chan struct{})
			release := make(chan struct{})
			s.backgroundFromRequest(context.Background(), func(ctx context.Context) {
				close(started)
				select {
				case <-release:
				case <-ctx.Done():
					t.Error("the completed DELETE room sweep was canceled")
				}
			})
			<-started
			wait := startModuleWait(s)
			synctest.Wait()
			requireModulePending(t, wait)
			close(release)
			synctest.Wait()
			requireModuleDone(t, wait)
			stopRun()
			synctest.Wait()
		})
	})
}

type shutdownRouteHost struct {
	*Service
	ctx         context.Context
	mux         *http.ServeMux
	entered     chan struct{}
	probe       chan struct{}
	requestErr  chan error
	finished    chan error
	release     chan struct{}
	releaseOnce sync.Once
}

func (h *shutdownRouteHost) RunCtx() context.Context { return h.ctx }
func (h *shutdownRouteHost) Handle(pattern string, fn http.HandlerFunc) {
	h.mux.Handle(pattern, fn)
}
func (h *shutdownRouteHost) Call(ctx context.Context, device, method string, params, out any) error {
	if method != DeviceAssistantGuestDelete {
		return h.Service.Call(ctx, device, method, params, out)
	}
	close(h.entered)
	<-h.probe
	if err := ctx.Err(); err != nil {
		h.requestErr <- err
	} else if ctx.Value(shutdownRequestKey{}) != "kept" {
		h.requestErr <- errors.New("the DELETE room sweep lost its request values")
	} else {
		h.requestErr <- nil
	}
	select {
	case <-ctx.Done():
		h.finished <- ctx.Err()
		<-h.release
		return ctx.Err()
	case <-h.release:
		err := errors.New("the test released the room deletion")
		h.finished <- err
		return err
	}
}

func (h *shutdownRouteHost) releaseCall() { h.releaseOnce.Do(func() { close(h.release) }) }

func TestDeleteRouteSweepUsesModuleLifecycle(t *testing.T) {
	r := newRoomFixture(t)
	sid := r.roomUp(meetingRec, "listener")
	runCtx, stopRun := context.WithCancel(context.Background())
	h := &shutdownRouteHost{Service: r.s, ctx: runCtx, mux: http.NewServeMux(), entered: make(chan struct{}), probe: make(chan struct{}),
		requestErr: make(chan error, 1), finished: make(chan error, 1), release: make(chan struct{})}
	s := New(h, h.knobs)
	s.Routes(r.s.engineFor)
	defer func() {
		h.releaseCall()
		stopRun()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.Wait(ctx); err != nil {
			t.Errorf("final recording shutdown: %v", err)
		}
	}()

	requestCtx, cancelRequest := context.WithCancel(context.WithValue(context.Background(), shutdownRequestKey{}, "kept"))
	defer cancelRequest()
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/recordings/"+meetingRec, nil).WithContext(requestCtx)
	response := httptest.NewRecorder()
	h.mux.ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("DELETE status = %d, body %s", response.Code, response.Body.String())
	}

	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-h.entered:
	case <-timer.C:
		t.Fatal("DELETE did not start its room sweep")
	}
	cancelRequest()
	close(h.probe)
	if err := <-h.requestErr; err != nil {
		t.Fatalf("request cancellation reached the room sweep: %v", err)
	}

	waitCtx, cancelWait := context.WithTimeout(context.Background(), 50*time.Millisecond)
	waitDone := make(chan error, 1)
	go func() { waitDone <- s.Wait(waitCtx) }()
	select {
	case err := <-waitDone:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Recordings.Wait returned %v while the room sweep was held; want its caller's deadline", err)
		}
	case <-timer.C:
		t.Fatal("Recordings.Wait did not observe its caller's deadline")
	}
	cancelWait()
	stopRun()
	select {
	case err := <-h.finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("room deletion ended with %v, want module cancellation", err)
		}
	case <-timer.C:
		t.Fatal("module cancellation did not reach the DELETE room sweep")
	}
	drainCtx, cancelDrain := context.WithTimeout(context.Background(), 50*time.Millisecond)
	drained := make(chan error, 1)
	go func() { drained <- s.Wait(drainCtx) }()
	select {
	case err := <-drained:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Recordings.Wait returned %v while the canceled worker was finishing; want its caller's deadline", err)
		}
	case <-timer.C:
		t.Fatal("Recordings.Wait did not observe the second caller deadline")
	}
	cancelDrain()
	h.releaseCall()
	completed := make(chan error, 1)
	go func() { completed <- s.Wait(context.Background()) }()
	select {
	case err := <-completed:
		if err != nil {
			t.Fatalf("Recordings.Wait after the canceled worker returned: %v", err)
		}
	case <-timer.C:
		t.Fatal("Recordings.Wait did not drain the DELETE room sweep")
	}
	if !r.s.isRoom(sid) {
		t.Fatal("a canceled room deletion dropped its retry state")
	}
}

func startModuleWait(s *Recordings) <-chan error {
	done := make(chan error, 1)
	go func() { done <- s.Wait(context.Background()) }()
	return done
}

func requireModulePending(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		t.Fatalf("Recordings.Wait returned before its background work ended: %v", err)
	default:
	}
}

func requireModuleDone(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Recordings.Wait: %v", err)
		}
	default:
		t.Fatal("Recordings.Wait did not return after its background work ended")
	}
}

func waitGroupDone(wg *sync.WaitGroup) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	return done
}

func requireOpen(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
		t.Fatalf("%s ended too early", what)
	default:
	}
}

func requireClosed(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	default:
		t.Fatalf("%s did not end", what)
	}
}
