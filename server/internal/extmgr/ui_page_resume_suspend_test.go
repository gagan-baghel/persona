package extmgr

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

type lifecyclePageProcess struct {
	gen            atomic.Uint64
	guestSuspended atomic.Bool
	resumeCalls    atomic.Int32
	snapshotCalls  atomic.Int32
	suspendCalls   atomic.Int32
	disposeCalls   atomic.Int32

	mu         sync.Mutex
	events     []string
	nextNative pageNative

	resumeHook   func(ctx context.Context, callNum int32) (pageNative, error)
	snapshotHook func(ctx context.Context, callNum int32) (pageNative, error)
	suspendHook  func(ctx context.Context, callNum int32) error
}

func (p *lifecyclePageProcess) record(ev string) {
	p.mu.Lock()
	p.events = append(p.events, ev)
	p.mu.Unlock()
}

func (p *lifecyclePageProcess) recorded() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.events...)
}

func (p *lifecyclePageProcess) Call(ctx context.Context, method string, _ any, out any) error {
	switch method {
	case methodUIPageResume:
		n := p.resumeCalls.Add(1)
		var native pageNative
		var err error
		if p.resumeHook != nil {
			native, err = p.resumeHook(ctx, n)
		} else {
			p.mu.Lock()
			native = p.nextNative
			p.mu.Unlock()
		}
		if err != nil {
			return err
		}
		p.guestSuspended.Store(false)
		p.record("resume")
		if dst, ok := out.(*pageNative); ok && dst != nil {
			*dst = native
		}
		return nil
	case methodUIPageSnap:
		n := p.snapshotCalls.Add(1)
		var native pageNative
		var err error
		if p.snapshotHook != nil {
			native, err = p.snapshotHook(ctx, n)
		} else {
			p.mu.Lock()
			native = p.nextNative
			p.mu.Unlock()
		}
		if err != nil {
			return err
		}
		p.record("snapshot")
		if dst, ok := out.(*pageNative); ok && dst != nil {
			*dst = native
		}
		return nil
	case extwire.UIPageSuspendMethod.Name:
		n := p.suspendCalls.Add(1)
		if p.suspendHook != nil {
			if err := p.suspendHook(ctx, n); err != nil {
				return err
			}
		}
		p.guestSuspended.Store(true)
		p.record("suspend")
		return nil
	case extwire.UIPageDisposeMethod.Name:
		p.disposeCalls.Add(1)
		p.record("dispose")
		return nil
	}
	return nil
}

func (p *lifecyclePageProcess) Hold() func()       { return func() {} }
func (p *lifecyclePageProcess) Generation() uint64 { return p.gen.Load() }
func (p *lifecyclePageProcess) Result() (extension.InitializeResult, bool) {
	return extension.InitializeResult{}, false
}

func newMountedTestSession(t *testing.T, opts Options, who extwire.UIPrincipal, suspended bool) (*Manager, *lifecyclePageProcess, *pageSession, *signalPageHub) {
	t.Helper()
	hub := &signalPageHub{}
	if opts.Config == nil {
		opts.Config = &Config{}
	}
	if opts.Hub == nil {
		opts.Hub = hub
	}
	h := New(opts)
	t.Cleanup(func() { h.pageStopDelivery() })

	view := renderView(1, 1, "")
	initialNative := pageNative{Generation: "gen-1", Version: 1, RootKey: "page", View: view}
	proc := &lifecyclePageProcess{nextNative: initialNative}
	proc.gen.Store(1)
	proc.guestSuspended.Store(suspended)

	slot := extension.UISlots[0]
	params := extension.UIParams{UIVersion: extension.UIVersion}
	s, err := h.pageReserve(who, "example-page", "home", proc, slot, params)
	if err != nil {
		t.Fatal(err)
	}
	tree, _, err := h.pagePrepare(pageRenderState{
		id:     s.id,
		epoch:  s.epoch,
		native: initialNative,
		slot:   slot,
		params: extension.UIParams{UIVersion: extension.UIVersion, Locale: "en"},
	}, false, "")
	if err != nil {
		t.Fatal(err)
	}
	h.uiPages.mu.Lock()
	s.run = 1
	s.busy = false
	s.suspended = suspended
	if suspended {
		s.expires = time.Now().Add(5 * time.Minute)
	}
	s.native = initialNative
	s.tree = tree
	h.uiPages.mu.Unlock()
	return h, proc, s, hub
}

func waitPageCond(t *testing.T, desc string, cond func() bool) {
	t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		if cond() {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s", desc)
		case <-ticker.C:
		}
	}
}

func TestPageRecoveryFencedWhenSuspendedDuringAuthorize(t *testing.T) {
	t.Run("resume_disconnected_during_authorize", func(t *testing.T) {
		origWho := pageWho
		origWho.Connection = "conn-1"
		newWho := pageWho
		newWho.Connection = "conn-2"

		h, proc, s, _ := newMountedTestSession(t, Options{}, origWho, true)
		h.uiPages.authorize = func(context.Context, *pageSession) error {
			h.pageDisconnect(newWho)
			return nil
		}

		_, err := pageCall(t, h, newWho, wire.UIStreamRequest{
			Request: "resume", Protocol: 1, RequestID: "res-1",
			Session: s.id, Epoch: s.epoch, Version: s.tree.Version(),
		})
		if got := pageFailureCode(err); got != "inactive" {
			t.Fatalf("resume error code = %q (%v), want inactive", got, err)
		}
		if got := proc.resumeCalls.Load(); got != 0 {
			t.Fatalf("ui.page.resume calls = %d, want 0 after disconnect during authorize", got)
		}
		if !proc.guestSuspended.Load() {
			t.Fatal("guest process left active after disconnect during authorize")
		}
		h.uiPages.mu.Lock()
		defer h.uiPages.mu.Unlock()
		if !s.suspended || s.expires.IsZero() || s.busy || s.recovering || s.who.Connection != "" {
			t.Fatalf("unexpected session state: suspended=%v expiresZero=%v busy=%v recovering=%v conn=%q",
				s.suspended, s.expires.IsZero(), s.busy, s.recovering, s.who.Connection)
		}
	})

	t.Run("resume_suspended_during_authorize", func(t *testing.T) {
		h, proc, s, _ := newMountedTestSession(t, Options{}, pageWho, true)
		h.uiPages.authorize = func(context.Context, *pageSession) error {
			if _, err := pageCall(t, h, pageWho, wire.UIStreamRequest{
				Request: "suspend", Protocol: 1, RequestID: "susp-1",
				Session: s.id, Epoch: s.epoch,
			}); err != nil {
				t.Errorf("concurrent suspend failed: %v", err)
			}
			return nil
		}

		_, err := pageCall(t, h, pageWho, wire.UIStreamRequest{
			Request: "resume", Protocol: 1, RequestID: "res-1",
			Session: s.id, Epoch: s.epoch, Version: s.tree.Version(),
		})
		if got := pageFailureCode(err); got != "inactive" {
			t.Fatalf("resume error code = %q (%v), want inactive", got, err)
		}
		if got := proc.resumeCalls.Load(); got != 0 {
			t.Fatalf("ui.page.resume calls = %d, want 0 after suspend during authorize", got)
		}
		if !proc.guestSuspended.Load() {
			t.Fatal("guest process left active after suspend during authorize")
		}
	})

	t.Run("snapshot_suspended_during_authorize", func(t *testing.T) {
		h, proc, s, _ := newMountedTestSession(t, Options{}, pageWho, false)
		h.uiPages.authorize = func(context.Context, *pageSession) error {
			if _, err := pageCall(t, h, pageWho, wire.UIStreamRequest{
				Request: "suspend", Protocol: 1, RequestID: "susp-1",
				Session: s.id, Epoch: s.epoch,
			}); err != nil {
				t.Errorf("concurrent suspend failed: %v", err)
			}
			return nil
		}

		_, err := pageCall(t, h, pageWho, wire.UIStreamRequest{
			Request: "snapshot", Protocol: 1, RequestID: "snap-1",
			Session: s.id, Epoch: s.epoch, Version: s.tree.Version(),
		})
		if got := pageFailureCode(err); got != "inactive" {
			t.Fatalf("snapshot error code = %q (%v), want inactive", got, err)
		}
		if got := proc.snapshotCalls.Load(); got != 0 {
			t.Fatalf("ui.page.snapshot calls = %d, want 0 after suspend during authorize", got)
		}
	})
}

func TestPageRecoveryFencedWhenClosedDuringAuthorize(t *testing.T) {
	h, proc, s, _ := newMountedTestSession(t, Options{}, pageWho, true)
	h.uiPages.authorize = func(context.Context, *pageSession) error {
		h.pageDropExtension("example-page")
		return nil
	}

	_, err := pageCall(t, h, pageWho, wire.UIStreamRequest{
		Request: "resume", Protocol: 1, RequestID: "res-1",
		Session: s.id, Epoch: s.epoch, Version: s.tree.Version(),
	})
	if got := pageFailureCode(err); got != "expired" {
		t.Fatalf("resume error code = %q (%v), want expired", got, err)
	}
	if got := proc.resumeCalls.Load(); got != 0 {
		t.Fatalf("ui.page.resume calls = %d, want 0 after close during authorize", got)
	}
	h.uiPages.mu.Lock()
	defer h.uiPages.mu.Unlock()
	if s.busy || s.recovering {
		t.Fatalf("session left busy=%v recovering=%v after close during authorize", s.busy, s.recovering)
	}
}

func TestPageResumeCompensatesGuestWhenSuspendedWhileInFlight(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cancel func(t *testing.T, h *Manager, who extwire.UIPrincipal, s *pageSession)
	}{
		{
			name: "suspend_request",
			cancel: func(t *testing.T, h *Manager, who extwire.UIPrincipal, s *pageSession) {
				if _, err := pageCall(t, h, who, wire.UIStreamRequest{
					Request: "suspend", Protocol: 1, RequestID: "susp-1",
					Session: s.id, Epoch: s.epoch,
				}); err != nil {
					t.Fatalf("suspend failed: %v", err)
				}
			},
		},
		{
			name: "disconnect",
			cancel: func(_ *testing.T, h *Manager, who extwire.UIPrincipal, _ *pageSession) {
				h.pageDisconnect(who)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, proc, s, _ := newMountedTestSession(t, Options{}, pageWho, true)
			h.uiPages.authorize = func(context.Context, *pageSession) error { return nil }

			resumeEntered := make(chan struct{})
			releaseResume := make(chan struct{})
			proc.resumeHook = func(ctx context.Context, _ int32) (pageNative, error) {
				close(resumeEntered)
				select {
				case <-releaseResume:
				case <-ctx.Done():
					return pageNative{}, ctx.Err()
				}
				return proc.nextNative, nil
			}

			resumeErrCh := make(chan error, 1)
			go func() {
				_, err := pageCall(t, h, pageWho, wire.UIStreamRequest{
					Request: "resume", Protocol: 1, RequestID: "res-1",
					Session: s.id, Epoch: s.epoch, Version: s.tree.Version(),
				})
				resumeErrCh <- err
			}()

			select {
			case <-resumeEntered:
			case <-time.After(2 * time.Second):
				t.Fatal("ui.page.resume did not enter guest process")
			}

			// Suspend completes on the guest while ui.page.resume has not executed yet.
			tc.cancel(t, h, pageWho, s)
			if got := proc.suspendCalls.Load(); got != 1 {
				t.Fatalf("initial suspend calls = %d, want 1", got)
			}

			// Now the delayed ui.page.resume executes on the guest and flips guestSuspended=false.
			close(releaseResume)

			select {
			case err := <-resumeErrCh:
				if got := pageFailureCode(err); got != "inactive" {
					t.Fatalf("resume error code = %q (%v), want inactive", got, err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("uiStream(resume) did not return")
			}

			if !proc.guestSuspended.Load() {
				t.Fatal("guest process left active after stale resume returned; missing compensating ui.page.suspend")
			}
			if got := proc.suspendCalls.Load(); got != 2 {
				t.Fatalf("suspend calls = %d, want 2 (initial + compensating)", got)
			}
			h.uiPages.mu.Lock()
			defer h.uiPages.mu.Unlock()
			if !s.suspended || s.expires.IsZero() || s.busy || s.recovering || s.pauseDone != nil {
				t.Fatalf("unexpected session state: suspended=%v expiresZero=%v busy=%v recovering=%v pauseDone=%v",
					s.suspended, s.expires.IsZero(), s.busy, s.recovering, s.pauseDone != nil)
			}
		})
	}
}

func TestPageResumeCompensatingSuspendSerializesBehindInFlightPauseAndBlocksNewerResume(t *testing.T) {
	h, proc, s, _ := newMountedTestSession(t, Options{}, pageWho, true)
	h.uiPages.authorize = func(context.Context, *pageSession) error { return nil }

	resume1Entered := make(chan struct{})
	releaseResume1 := make(chan struct{})
	suspend1Entered := make(chan struct{})
	releaseSuspend1 := make(chan struct{})

	proc.resumeHook = func(ctx context.Context, n int32) (pageNative, error) {
		if n == 1 {
			close(resume1Entered)
			select {
			case <-releaseResume1:
			case <-ctx.Done():
				return pageNative{}, ctx.Err()
			}
		}
		return proc.nextNative, nil
	}
	proc.suspendHook = func(ctx context.Context, n int32) error {
		if n == 1 {
			close(suspend1Entered)
			select {
			case <-releaseSuspend1:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}

	resume1Err := make(chan error, 1)
	go func() {
		_, err := pageCall(t, h, pageWho, wire.UIStreamRequest{
			Request: "resume", Protocol: 1, RequestID: "res-1",
			Session: s.id, Epoch: s.epoch, Version: s.tree.Version(),
		})
		resume1Err <- err
	}()
	select {
	case <-resume1Entered:
	case <-time.After(2 * time.Second):
		t.Fatal("resume1 did not enter guest")
	}

	suspend1Err := make(chan error, 1)
	go func() {
		_, err := pageCall(t, h, pageWho, wire.UIStreamRequest{
			Request: "suspend", Protocol: 1, RequestID: "susp-1",
			Session: s.id, Epoch: s.epoch,
		})
		suspend1Err <- err
	}()
	select {
	case <-suspend1Entered:
	case <-time.After(2 * time.Second):
		t.Fatal("suspend1 did not enter guest")
	}

	h.uiPages.mu.Lock()
	initialPauseDone := s.pauseDone
	h.uiPages.mu.Unlock()
	if initialPauseDone == nil {
		t.Fatal("expected initial s.pauseDone while suspend1 is in flight")
	}

	// Release resume1 while suspend1 is still running; resume1 must install a chained
	// compensating pauseDone before waiting on suspend1.
	close(releaseResume1)
	waitPageCond(t, "compensating pauseDone installed", func() bool {
		h.uiPages.mu.Lock()
		defer h.uiPages.mu.Unlock()
		return s.pauseDone != nil && s.pauseDone != initialPauseDone
	})

	// A newer resume2 arrives before suspend1 finishes; it must wait behind both
	// suspend1 and the compensating suspend2, then succeed cleanly.
	resume2Err := make(chan error, 1)
	go func() {
		_, err := pageCall(t, h, pageWho, wire.UIStreamRequest{
			Request: "resume", Protocol: 1, RequestID: "res-2",
			Session: s.id, Epoch: s.epoch, Version: s.tree.Version(),
		})
		resume2Err <- err
	}()

	close(releaseSuspend1)

	select {
	case err := <-suspend1Err:
		if err != nil {
			t.Fatalf("suspend1 failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("suspend1 did not finish")
	}
	select {
	case err := <-resume1Err:
		if got := pageFailureCode(err); got != "inactive" {
			t.Fatalf("resume1 error code = %q (%v), want inactive", got, err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("resume1 did not finish")
	}
	select {
	case err := <-resume2Err:
		if err != nil {
			t.Fatalf("resume2 failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("resume2 did not finish")
	}

	gotEvents := proc.recorded()
	wantEvents := []string{"resume", "suspend", "suspend", "resume"}
	if len(gotEvents) != len(wantEvents) {
		t.Fatalf("guest call order = %v, want %v", gotEvents, wantEvents)
	}
	for i := range wantEvents {
		if gotEvents[i] != wantEvents[i] {
			t.Fatalf("guest call order = %v, want %v", gotEvents, wantEvents)
		}
	}
	if proc.guestSuspended.Load() {
		t.Fatal("guest process ended suspended after resume2 succeeded")
	}
	h.uiPages.mu.Lock()
	defer h.uiPages.mu.Unlock()
	if s.suspended || s.busy || s.recovering || s.pauseDone != nil {
		t.Fatalf("unexpected final session state: suspended=%v busy=%v recovering=%v pauseDone=%v",
			s.suspended, s.busy, s.recovering, s.pauseDone != nil)
	}
}

func TestPageBusResetFencesInFlightResume(t *testing.T) {
	h, proc, s, _ := newMountedTestSession(t, Options{}, pageWho, true)
	h.uiPages.authorize = func(context.Context, *pageSession) error { return nil }

	resumeEntered := make(chan struct{})
	releaseResume := make(chan struct{})
	proc.resumeHook = func(ctx context.Context, _ int32) (pageNative, error) {
		close(resumeEntered)
		select {
		case <-releaseResume:
		case <-ctx.Done():
			return pageNative{}, ctx.Err()
		}
		return proc.nextNative, nil
	}

	resumeErrCh := make(chan error, 1)
	go func() {
		_, err := pageCall(t, h, pageWho, wire.UIStreamRequest{
			Request: "resume", Protocol: 1, RequestID: "res-1",
			Session: s.id, Epoch: s.epoch, Version: s.tree.Version(),
		})
		resumeErrCh <- err
	}()

	select {
	case <-resumeEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("resume did not enter guest")
	}

	// Hub bus resets while resume is in flight on a currently-suspended session.
	h.pageBusReset()
	close(releaseResume)

	select {
	case err := <-resumeErrCh:
		if got := pageFailureCode(err); got != "inactive" {
			t.Fatalf("resume error code = %q (%v), want inactive after pageBusReset", got, err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("resume did not finish")
	}

	if !proc.guestSuspended.Load() {
		t.Fatal("guest process left active after pageBusReset during in-flight resume")
	}
	h.uiPages.mu.Lock()
	defer h.uiPages.mu.Unlock()
	if !s.suspended || s.who.Connection != "" || s.busy || s.recovering {
		t.Fatalf("unexpected session state after bus reset: suspended=%v conn=%q busy=%v recovering=%v",
			s.suspended, s.who.Connection, s.busy, s.recovering)
	}
}

func TestPageRenderAbortsWithoutMutationWhenSuspendedDuringPrepare(t *testing.T) {
	prepareEntered := make(chan struct{})
	releasePrepare := make(chan struct{})
	var hookOnce sync.Once
	var hookArmed atomic.Bool

	h, proc, s, hub := newMountedTestSession(t, Options{
		Lang: func() i18n.Lang {
			if hookArmed.Load() {
				hookOnce.Do(func() { close(prepareEntered) })
				<-releasePrepare
			}
			return i18n.Default
		},
	}, pageWho, false)

	hookArmed.Store(true)
	v2 := pageNative{
		Generation: "gen-1",
		Version:    2,
		RootKey:    "page",
		View:       renderView(1, 1, "s0-i0"),
	}
	noticeRaw, err := json.Marshal(map[string]any{
		"session":  s.id,
		"snapshot": v2,
	})
	if err != nil {
		t.Fatal(err)
	}
	h.pageSnapshot("example-page", proc, noticeRaw)

	select {
	case <-prepareEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("pageRender did not enter pagePrepare")
	}

	// Disconnect suspends the session while pagePrepare is running outside ps.mu.
	h.pageDisconnect(pageWho)
	close(releasePrepare)

	waitPageCond(t, "pageRender to exit", func() bool {
		h.uiPages.mu.Lock()
		defer h.uiPages.mu.Unlock()
		return !s.busy
	})

	h.uiPages.mu.Lock()
	closed := s.closed
	suspended := s.suspended
	nativeVer := s.native.Version
	treeVer := s.tree.Version()
	_, present := h.uiPages.sessions[s.id]
	h.uiPages.mu.Unlock()

	if closed || !present || !suspended {
		t.Fatalf("session state corrupted: closed=%v present=%v suspended=%v", closed, present, suspended)
	}
	if nativeVer != 1 || treeVer != 1 {
		t.Fatalf("suspended session mutated during pagePrepare: native.Version=%d tree.Version=%d, want 1/1", nativeVer, treeVer)
	}
	hub.mu.Lock()
	emitted := len(hub.frames)
	hub.mu.Unlock()
	if emitted != 0 {
		t.Fatalf("emitted %d frames for suspended session, want 0", emitted)
	}
}
