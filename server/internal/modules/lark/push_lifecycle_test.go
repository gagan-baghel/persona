package lark

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
)

const (
	pushLifecycleGuard = 3 * time.Second
	pushLifecycleBlock = 25 * time.Millisecond
)

func pushLifecycleService(t *testing.T, h Hub) (*Service, context.CancelFunc) {
	t.Helper()
	s := newTestService(t, h)
	runCtx, cancel := context.WithCancel(s.ctx)
	s.ctx = runCtx
	t.Cleanup(cancel)
	return s, cancel
}

func waitPushLifecycle(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(pushLifecycleGuard):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// requirePushLayerWait proves both sides of the barrier: a pending callback must make Wait reach
// its deadline, and a canceled or released callback must let a fresh Wait finish.
func requirePushLayerWait(t *testing.T, layer *Layer, want error) {
	t.Helper()
	timeout := pushLifecycleGuard
	if want != nil {
		timeout = pushLifecycleBlock
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := layer.Wait(ctx); !errors.Is(err, want) {
		t.Fatalf("Layer.Wait() error = %v, want %v", err, want)
	}
}

func readyPushStatus() FeishuStatus {
	return FeishuStatus{Ready: true, Enabled: true, Owner: "ou_owner", PairedAt: time.Unix(100, 0),
		Features: FeishuFeatures{Main: true, Cards: true, Sync: true, Pushes: true}}
}

func TestTodoReminderRetryWaitFollowsShutdown(t *testing.T) {
	f := newFakeHub()
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) { return readyPushStatus(), nil })
	f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
		return nil, errors.New("temporary post failure")
	})
	s, cancel := pushLifecycleService(t, f)
	s.setLarkTiming("mirror_retry", time.Hour)

	attempts := make(chan context.Context, 2)
	current := make(chan struct{}, 1)
	delivered := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.layer.TodoReminder(assistantwire.SessionRef{MachineID: "server", SessionID: "s1"}, assistantwire.LarkReminder{
			Todo: "todo_shutdown", Schedule: assistantwire.LarkReminderAt(time.Now()),
			Copy: func(ctx context.Context) (string, string, bool) {
				attempts <- ctx
				return "Reminder", "Please review", true
			},
			Current:   func() bool { current <- struct{}{}; return true },
			Delivered: func() { delivered <- struct{}{} },
		})
	}()

	var attemptCtx context.Context
	select {
	case attemptCtx = <-attempts:
	case <-time.After(pushLifecycleGuard):
		t.Fatal("timed out waiting for the first reminder attempt")
	}
	// TodoReminder cancels the attempt context only after postPush has returned. Its completion is
	// therefore the explicit boundary between the failed send and the retry wait.
	select {
	case <-attemptCtx.Done():
	case <-time.After(pushLifecycleGuard):
		t.Fatal("timed out waiting for the first reminder attempt to finish")
	}
	requirePushLayerWait(t, s.layer, context.DeadlineExceeded)
	cancel()
	requirePushLayerWait(t, s.layer, nil)
	waitPushLifecycle(t, done, "the reminder goroutine to exit")

	select {
	case <-current:
		t.Fatal("reminder Current callback ran after shutdown")
	default:
	}
	select {
	case <-delivered:
		t.Fatal("reminder Delivered callback ran for a failed send")
	default:
	}
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 1 {
		t.Fatalf("reminder post attempts = %d, want 1", got)
	}
}

func TestTodoReminderSendContextFollowsShutdown(t *testing.T) {
	f := newFakeHub()
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) { return readyPushStatus(), nil })
	h := &pushCancelHub{Hub: f, method: FeishuPost, blockAt: 1, entered: make(chan struct{}), canceled: make(chan struct{})}
	s, cancel := pushLifecycleService(t, h)
	s.setLarkTiming("mirror_retry", time.Hour)
	var current, delivered atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.layer.TodoReminder(assistantwire.SessionRef{MachineID: "server", SessionID: "s1"}, assistantwire.LarkReminder{
			Todo: "todo_send_shutdown", Schedule: assistantwire.LarkReminderAt(time.Now()),
			Copy:      func(context.Context) (string, string, bool) { return "Reminder", "Please review", true },
			Current:   func() bool { current.Add(1); return true },
			Delivered: func() { delivered.Add(1) },
		})
	}()

	waitPushLifecycle(t, h.entered, "the in-flight reminder post")
	requirePushLayerWait(t, s.layer, context.DeadlineExceeded)
	cancel()
	waitPushLifecycle(t, h.canceled, "the reminder post context")
	requirePushLayerWait(t, s.layer, nil)
	waitPushLifecycle(t, done, "the reminder goroutine to exit")
	if h.calls.Load() != 1 || current.Load() != 0 || delivered.Load() != 0 {
		t.Fatalf("posts/current/delivered = %d/%d/%d, want 1/0/0", h.calls.Load(), current.Load(), delivered.Load())
	}
}

func TestRetryMirrorTimerFollowsShutdown(t *testing.T) {
	f := newFakeHub()
	var statusCalls atomic.Int32
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
		statusCalls.Add(1)
		return readyPushStatus(), nil
	})
	s, cancel := pushLifecycleService(t, f)
	s.setLarkTiming("mirror_retry", time.Hour)
	var stillDue atomic.Int32
	m := mirrorSend{to: assistantwire.LarkMirror{Main: true, StillDue: func(context.Context, bool) bool {
		stillDue.Add(1)
		return true
	}}}

	s.chat().retryMirror(m, 1)
	requirePushLayerWait(t, s.layer, context.DeadlineExceeded)
	cancel()
	requirePushLayerWait(t, s.layer, nil)
	if got := statusCalls.Load(); got != 0 {
		t.Fatalf("status calls after canceling the pending timer = %d, want 0", got)
	}
	if got := stillDue.Load(); got != 0 {
		t.Fatalf("StillDue calls after canceling the pending timer = %d, want 0", got)
	}

	// A retry submitted after shutdown must not start another timer or escape the Wait barrier.
	s.chat().retryMirror(m, 1)
	requirePushLayerWait(t, s.layer, nil)
	if got := statusCalls.Load(); got != 0 {
		t.Fatalf("status calls from a retry submitted after shutdown = %d, want 0", got)
	}
}

// pushCancelHub blocks the selected attempt until its request context is canceled.
// Earlier attempts use the wrapped fake, which lets the first failure recursively schedule the next.
type pushCancelHub struct {
	Hub
	method          string
	blockAt         int32
	succeedOnCancel bool
	calls           atomic.Int32
	entered         chan struct{}
	canceled        chan struct{}
}

func (h *pushCancelHub) AppCall(ctx context.Context, p AppCall) (json.RawMessage, error) {
	if p.AppID == AppFeishu && p.Method == h.method && h.calls.Add(1) == h.blockAt {
		close(h.entered)
		<-ctx.Done()
		close(h.canceled)
		if h.succeedOnCancel {
			return json.Marshal(readyPushStatus())
		}
		return nil, ctx.Err()
	}
	return h.Hub.AppCall(ctx, p)
}

func TestRetryMirrorContinuationFollowsShutdown(t *testing.T) {
	f := newFakeHub()
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
		return nil, errors.New("temporary status failure")
	})
	h := &pushCancelHub{Hub: f, method: FeishuStatusGet, blockAt: 2, entered: make(chan struct{}), canceled: make(chan struct{})}
	s, cancel := pushLifecycleService(t, h)
	s.setLarkTiming("mirror_retry", 0)
	var stillDue atomic.Int32
	m := mirrorSend{to: assistantwire.LarkMirror{Main: true, StillDue: func(context.Context, bool) bool {
		stillDue.Add(1)
		return true
	}}}

	s.chat().retryMirror(m, 1)
	waitPushLifecycle(t, h.entered, "the recursive mirror status attempt")
	requirePushLayerWait(t, s.layer, context.DeadlineExceeded)
	cancel()
	waitPushLifecycle(t, h.canceled, "the recursive mirror status context")
	requirePushLayerWait(t, s.layer, nil)
	if got := h.calls.Load(); got != 2 {
		t.Fatalf("mirror status attempts = %d, want 2; shutdown scheduled another continuation", got)
	}
	if got := stillDue.Load(); got != 0 {
		t.Fatalf("StillDue calls after shutdown = %d, want 0", got)
	}
}

func TestAgentDoneContextFollowsShutdown(t *testing.T) {
	f := newFakeHub()
	var statusCalls atomic.Int32
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
		statusCalls.Add(1)
		return readyPushStatus(), nil
	})
	s, cancel := pushLifecycleService(t, f)
	entered := make(chan struct{})
	canceled := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.layer.AgentDone(assistantwire.SessionRef{MachineID: "server", SessionID: "s1"}, func(ctx context.Context) (assistantwire.LarkAgentDone, bool) {
			close(entered)
			<-ctx.Done()
			close(canceled)
			return assistantwire.LarkAgentDone{}, false
		})
	}()

	waitPushLifecycle(t, entered, "the AgentDone view callback")
	requirePushLayerWait(t, s.layer, context.DeadlineExceeded)
	cancel()
	waitPushLifecycle(t, canceled, "the AgentDone view context")
	requirePushLayerWait(t, s.layer, nil)
	waitPushLifecycle(t, done, "the AgentDone goroutine to exit")

	var viewsAfterShutdown atomic.Int32
	s.layer.AgentDone(assistantwire.SessionRef{MachineID: "server", SessionID: "s1"}, func(context.Context) (assistantwire.LarkAgentDone, bool) {
		viewsAfterShutdown.Add(1)
		return assistantwire.LarkAgentDone{}, false
	})
	requirePushLayerWait(t, s.layer, nil)
	if got := viewsAfterShutdown.Load(); got != 0 {
		t.Fatalf("AgentDone views after shutdown = %d, want 0", got)
	}
	if got := statusCalls.Load(); got != 1 {
		t.Fatalf("AgentDone status calls = %d, want 1", got)
	}
}

func TestAgentDoneStatusFollowsShutdown(t *testing.T) {
	h := &pushCancelHub{Hub: newFakeHub(), method: FeishuStatusGet, blockAt: 1, succeedOnCancel: true,
		entered: make(chan struct{}), canceled: make(chan struct{})}
	s, cancel := pushLifecycleService(t, h)
	var views atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.layer.AgentDone(assistantwire.SessionRef{MachineID: "server", SessionID: "s1"}, func(context.Context) (assistantwire.LarkAgentDone, bool) {
			views.Add(1)
			return assistantwire.LarkAgentDone{}, false
		})
	}()

	waitPushLifecycle(t, h.entered, "the AgentDone status request")
	requirePushLayerWait(t, s.layer, context.DeadlineExceeded)
	cancel()
	waitPushLifecycle(t, h.canceled, "the AgentDone status context")
	requirePushLayerWait(t, s.layer, nil)
	waitPushLifecycle(t, done, "AgentDone after its status request")
	if got := views.Load(); got != 0 {
		t.Fatalf("AgentDone views after shutdown = %d, want 0", got)
	}
}

func TestAgentDoneViewResultFollowsShutdown(t *testing.T) {
	f := newFakeHub()
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) { return readyPushStatus(), nil })
	s, cancel := pushLifecycleService(t, f)
	entered := make(chan struct{})
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.layer.AgentDone(assistantwire.SessionRef{MachineID: "server", SessionID: "s1"}, func(context.Context) (assistantwire.LarkAgentDone, bool) {
			close(entered)
			<-release
			return assistantwire.LarkAgentDone{Failed: true}, true
		})
	}()

	waitPushLifecycle(t, entered, "the blocked AgentDone view")
	requirePushLayerWait(t, s.layer, context.DeadlineExceeded)
	cancel()
	close(release)
	waitPushLifecycle(t, done, "AgentDone after its view returned")
	requirePushLayerWait(t, s.layer, nil)
	if got := len(f.appParams(AppFeishu, FeishuPost)); got != 0 {
		t.Fatalf("AgentDone posts after its view outlived shutdown = %d, want 0", got)
	}
}

// pushAdmissionContext pauses the first cancellation check while the test starts Wait. It models
// the otherwise tiny window between a goroutine starting and its push registration completing.
type pushAdmissionContext struct {
	context.Context
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (c *pushAdmissionContext) Err() error {
	c.once.Do(func() {
		close(c.entered)
		<-c.release
	})
	return c.Context.Err()
}

func TestPushAdmissionFollowsShutdown(t *testing.T) {
	f := newFakeHub()
	var statusCalls atomic.Int32
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
		statusCalls.Add(1)
		return readyPushStatus(), nil
	})
	s := newTestService(t, f)
	runCtx, cancel := context.WithCancel(s.ctx)
	release := make(chan struct{})
	s.ctx = &pushAdmissionContext{Context: runCtx, entered: make(chan struct{}), release: release}
	t.Cleanup(func() {
		cancel()
		select {
		case <-release:
		default:
			close(release)
		}
	})
	var views atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.layer.AgentDone(assistantwire.SessionRef{MachineID: "server", SessionID: "s1"}, func(context.Context) (assistantwire.LarkAgentDone, bool) {
			views.Add(1)
			return assistantwire.LarkAgentDone{}, false
		})
	}()

	waitPushLifecycle(t, s.ctx.(*pushAdmissionContext).entered, "push admission")
	// The push is registered before its cancellation check, so Wait tracks it while that check is blocked.
	requirePushLayerWait(t, s.layer, context.DeadlineExceeded)
	cancel()
	close(release)
	waitPushLifecycle(t, done, "the rejected push to exit")
	requirePushLayerWait(t, s.layer, nil)
	if statusCalls.Load() != 0 || views.Load() != 0 {
		t.Fatalf("status/views after canceled admission = %d/%d, want 0/0", statusCalls.Load(), views.Load())
	}
}

// pushCopyContext pauses the cancellation check immediately before TodoReminder's Copy callback.
type pushCopyContext struct {
	context.Context
	entered chan struct{}
	release chan struct{}
	checks  atomic.Int32
}

func (c *pushCopyContext) Err() error {
	if c.checks.Add(1) == 2 {
		close(c.entered)
		<-c.release
	}
	return c.Context.Err()
}

func TestTodoReminderCopyFollowsShutdown(t *testing.T) {
	f := newFakeHub()
	s, cancel := pushLifecycleService(t, f)
	ctx := &pushCopyContext{Context: s.ctx, entered: make(chan struct{}), release: make(chan struct{})}
	s.ctx = ctx
	t.Cleanup(func() {
		select {
		case <-ctx.release:
		default:
			close(ctx.release)
		}
	})
	var copies atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.layer.TodoReminder(assistantwire.SessionRef{MachineID: "server", SessionID: "s1"}, assistantwire.LarkReminder{
			Todo: "todo_copy_shutdown",
			Copy: func(context.Context) (string, string, bool) {
				copies.Add(1)
				return "Reminder", "Please review", true
			},
		})
	}()

	waitPushLifecycle(t, ctx.entered, "the reminder cancellation check before Copy")
	requirePushLayerWait(t, s.layer, context.DeadlineExceeded)
	cancel()
	close(ctx.release)
	waitPushLifecycle(t, done, "the rejected reminder to exit")
	requirePushLayerWait(t, s.layer, nil)
	if got := copies.Load(); got != 0 {
		t.Fatalf("reminder Copy callbacks after shutdown = %d, want 0", got)
	}
}

func TestLayerWaitTracksPushCallback(t *testing.T) {
	f := newFakeHub()
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) { return readyPushStatus(), nil })
	s, _ := pushLifecycleService(t, f)
	entered := make(chan struct{})
	release := make(chan struct{})
	exited := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.layer.AgentDone(assistantwire.SessionRef{MachineID: "server", SessionID: "s1"}, func(context.Context) (assistantwire.LarkAgentDone, bool) {
			close(entered)
			<-release
			close(exited)
			return assistantwire.LarkAgentDone{}, false
		})
	}()

	waitPushLifecycle(t, entered, "the tracked view callback")
	requirePushLayerWait(t, s.layer, context.DeadlineExceeded)
	close(release)
	waitPushLifecycle(t, exited, "the tracked view callback to exit")
	requirePushLayerWait(t, s.layer, nil)
	waitPushLifecycle(t, done, "the tracked AgentDone goroutine to exit")
}

func TestLayerWaitTimeoutAllowsNewPush(t *testing.T) {
	f := newFakeHub()
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) { return readyPushStatus(), nil })
	s, _ := pushLifecycleService(t, f)
	firstEntered := make(chan struct{})
	releaseFirst := make(chan struct{})
	firstExited := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-releaseFirst:
		default:
			close(releaseFirst)
		}
	})
	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		s.layer.AgentDone(assistantwire.SessionRef{MachineID: "server", SessionID: "s1"}, func(context.Context) (assistantwire.LarkAgentDone, bool) {
			close(firstEntered)
			<-releaseFirst
			close(firstExited)
			return assistantwire.LarkAgentDone{}, false
		})
	}()

	waitPushLifecycle(t, firstEntered, "the original tracked worker")
	requirePushLayerWait(t, s.layer, context.DeadlineExceeded)

	// A timed-out wait must not retain any registration lock. The second push runs to completion
	// while the original worker remains registered and blocked.
	secondEntered := make(chan struct{})
	secondDone := make(chan struct{})
	go func() {
		defer close(secondDone)
		s.layer.AgentDone(assistantwire.SessionRef{MachineID: "server", SessionID: "s2"}, func(context.Context) (assistantwire.LarkAgentDone, bool) {
			close(secondEntered)
			return assistantwire.LarkAgentDone{}, false
		})
	}()
	waitPushLifecycle(t, secondEntered, "a new push after the first wait timed out")
	waitPushLifecycle(t, secondDone, "the new push to finish")
	requirePushLayerWait(t, s.layer, context.DeadlineExceeded)

	close(releaseFirst)
	waitPushLifecycle(t, firstExited, "the original worker to exit")
	waitPushLifecycle(t, firstDone, "the original AgentDone goroutine to exit")
	requirePushLayerWait(t, s.layer, nil)
}

func TestPushRetriesDeliverNormally(t *testing.T) {
	t.Run("todo reminder", func(t *testing.T) {
		f := newFakeHub()
		f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) { return readyPushStatus(), nil })
		var posts atomic.Int32
		f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
			if posts.Add(1) == 1 {
				return nil, errors.New("temporary post failure")
			}
			return map[string]any{"message_id": "om_reminder"}, nil
		})
		s, _ := pushLifecycleService(t, f)
		s.setLarkTiming("mirror_retry", 0)
		var copies, current, delivered atomic.Int32
		s.layer.TodoReminder(assistantwire.SessionRef{MachineID: "server", SessionID: "s1"}, assistantwire.LarkReminder{
			Todo: "todo_retry", Schedule: assistantwire.LarkReminderAt(time.Now()),
			Copy: func(context.Context) (string, string, bool) {
				copies.Add(1)
				return "Reminder", "Please review", true
			},
			Current:   func() bool { current.Add(1); return true },
			Delivered: func() { delivered.Add(1) },
		})
		requirePushLayerWait(t, s.layer, nil)
		if copies.Load() != 2 || posts.Load() != 2 || current.Load() != 1 || delivered.Load() != 1 {
			t.Fatalf("copies/posts/current/delivered = %d/%d/%d/%d, want 2/2/1/1",
				copies.Load(), posts.Load(), current.Load(), delivered.Load())
		}
		params := f.appParams(AppFeishu, FeishuPost)
		if len(params) != 2 {
			t.Fatalf("captured reminder posts = %d, want 2", len(params))
		}
		first, _ := params[0]["uuid"].(string)
		second, _ := params[1]["uuid"].(string)
		if first == "" || first != second {
			t.Fatalf("reminder retry keys = %q/%q, want one non-empty stable key", first, second)
		}
	})

	t.Run("mirror status continuation", func(t *testing.T) {
		f := newFakeHub()
		var statuses atomic.Int32
		f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
			if statuses.Add(1) == 1 {
				return nil, errors.New("temporary status failure")
			}
			return readyPushStatus(), nil
		})
		f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
			return map[string]any{"message_id": "om_mirror"}, nil
		})
		s, _ := pushLifecycleService(t, f)
		s.setLarkTiming("mirror_retry", 0)
		var stillDue, sent atomic.Int32
		m := mirrorSend{
			to: assistantwire.LarkMirror{SessionRef: assistantwire.SessionRef{MachineID: "server", SessionID: "s1"}, Main: true,
				StillDue: func(ctx context.Context, pushes bool) bool {
					stillDue.Add(1)
					return ctx.Err() == nil && pushes
				}},
			cards: []botAnswerCard{{card: botcard.NewCard("", "", "Finished"), fallback: "Finished"}},
			key:   "stable-key", sent: func() { sent.Add(1) },
		}
		s.chat().retryMirror(m, 1)
		requirePushLayerWait(t, s.layer, nil)
		if statuses.Load() != 2 || stillDue.Load() != 1 || sent.Load() != 1 {
			t.Fatalf("statuses/StillDue/sent = %d/%d/%d, want 2/1/1", statuses.Load(), stillDue.Load(), sent.Load())
		}
		posts := f.appParams(AppFeishu, FeishuPost)
		if len(posts) != 1 || posts[0]["uuid"] != "stable-key0" {
			t.Fatalf("mirror posts = %+v, want one post with the stable retry key", posts)
		}
	})

	t.Run("mirror post retry", func(t *testing.T) {
		f := newFakeHub()
		var statuses atomic.Int32
		f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
			statuses.Add(1)
			return readyPushStatus(), nil
		})
		var posts atomic.Int32
		f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
			if posts.Add(1) == 1 {
				return nil, errors.New("temporary post failure")
			}
			return map[string]any{"message_id": "om_mirror"}, nil
		})
		s, _ := pushLifecycleService(t, f)
		s.setLarkTiming("mirror_retry", 0)
		var stillDue, sent atomic.Int32
		to := assistantwire.LarkMirror{SessionRef: assistantwire.SessionRef{MachineID: "server", SessionID: "s1"}, Main: true,
			StillDue: func(ctx context.Context, pushes bool) bool {
				stillDue.Add(1)
				return ctx.Err() == nil && pushes
			}}
		s.layer.MirrorPost(context.Background(), to, "", []*botcard.Card{botcard.NewCard("", "", "Finished")},
			[]string{"Finished"}, "stable-post-key", func() { sent.Add(1) })
		requirePushLayerWait(t, s.layer, nil)
		if statuses.Load() != 1 || posts.Load() != 2 || stillDue.Load() != 1 || sent.Load() != 1 {
			t.Fatalf("statuses/posts/StillDue/sent = %d/%d/%d/%d, want 1/2/1/1",
				statuses.Load(), posts.Load(), stillDue.Load(), sent.Load())
		}
		params := f.appParams(AppFeishu, FeishuPost)
		if len(params) != 2 {
			t.Fatalf("captured mirror posts = %d, want 2", len(params))
		}
		first, _ := params[0]["uuid"].(string)
		second, _ := params[1]["uuid"].(string)
		if first != "stable-post-key0" || second != first {
			t.Fatalf("mirror retry keys = %q/%q, want stable-post-key0 twice", first, second)
		}
	})
}
