package schedule

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// startSequenceHost starts a task's new conversation with errs[i] on attempt i, and conversation "new-1" once they
// run out.
type startSequenceHost struct {
	*fallbackHost
	errs []error
}

func (h *startSequenceHost) StartTaskConversation(_ context.Context, _ Task, _ string, ex TaskExecution, _ string) (proto.Session, error) {
	h.fmu.Lock()
	defer h.fmu.Unlock()
	attempt := len(h.started)
	h.started = append(h.started, ex.Launcher)
	if attempt < len(h.errs) {
		return proto.Session{}, h.errs[attempt]
	}
	return proto.Session{MachineID: ex.MachineID, SessionID: "new-1", Launcher: ex.Launcher}, nil
}

// nodeRefusal is a node's refusal as it reaches the scheduler: code, message and data as on the wire.
func nodeRefusal(code, message string, data map[string]any) error {
	raw, _ := json.Marshal(data)
	return &rpc.Error{Code: code, Message: message, Data: raw}
}

// preparationTimeoutRefusal is what the node answers a start whose preparation (a launcher probe, the profile's login
// shell) ran out of time before it started a process or wrote anything (nodekit.PreparationTimeout).
func preparationTimeoutRefusal() error {
	return nodeRefusal(devicewire.CodeDeadline, "Launch preparation did not finish within 15s.",
		map[string]any{"delivered": "none", "retryable": true, "stage": "preparation_timeout"})
}

// newStartSequenceHarness is the fallback harness (launcher fallback off) whose new conversations start as h.errs say,
// with the default pre-delivery retry policy. The assistant's own sendUnknown reads a refusal that says
// delivered:"none" as not sent (tools.go), which is all these tests send.
func newStartSequenceHarness(t *testing.T, runCtx context.Context, errs ...error) (*Component, *startSequenceHost) {
	t.Helper()
	_, fh := newFallbackHarness(t, false, runCtx)
	h := &startSequenceHost{fallbackHost: fh, errs: errs}
	h.sendUnknown = func(error) bool { return false }
	c := NewWithFeatures(h, nil, nil, h.PushRoutine)
	c.sched.Loaded = true
	c.setTransientRandForTest(func(int64) int64 { return 0 })
	c.SetTransientRetryPolicy(3, 0, 5*time.Second, 60*time.Second, time.Minute, 5*time.Minute)
	return c, h
}

// A task whose run starts a conversation of its own: the node ran out of time preparing the start (a slow login shell
// resolving the Claude profile) before anything was spawned or written. The occurrence is retried with the pre-delivery
// backoff and runs, instead of failing with a bare deadline that reads as a lost answer (#34479).
func TestNewConversationPreparationTimeoutIsRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		runCtx, cancel := context.WithCancel(context.Background())
		defer cancel()
		c, h := newStartSequenceHarness(t, runCtx, preparationTimeoutRefusal())
		now := time.Now().UTC()
		task := fallbackTask(now)
		task.RunSessionID, task.RunLauncher = "", ""
		c.sched.Tasks = []Task{task}

		sess, err := c.RunTask(task, now, now, false, false)
		if err != nil {
			t.Fatalf("the run failed on a start the node refused before sending anything: %v", err)
		}
		if sess.SessionID != "new-1" {
			t.Fatalf("session = %+v, want the retried start's new-1", sess)
		}
		if started, _, _, _ := h.snapshot(); len(started) != 2 {
			t.Fatalf("starts = %v, want the refused one and one retry", started)
		}
		runs := busyTaskRuns(c, "job")
		if len(runs) != 1 || runs[0].Status != RunOK || runs[0].DeliveryUnknown {
			t.Fatalf("runs = %+v, want one run that went through", runs)
		}
		cancel()
		synctest.Wait()
	})
}

// isTransientPreDeliveryError retries the node's preparation timeout, coded and proven unsent, wherever it was wrapped;
// nothing that leaves delivery open, says it cannot go again, or came after a briefing made its native thread.
func TestNodePreparationTimeoutIsTransientOnlyWithProof(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"preparation timeout", preparationTimeoutRefusal(), true},
		{"wrapped with the computer's name", fmt.Errorf("on mac: %w", preparationTimeoutRefusal()), true},
		{"bare deadline", &rpc.Error{Message: context.DeadlineExceeded.Error()}, false},
		{"coded deadline without data", &rpc.Error{Code: devicewire.CodeDeadline, Message: "timed out"}, false},
		{"delivery unknown", nodeRefusal(devicewire.CodeDeadline, "timed out", map[string]any{"delivered": "unknown", "retryable": true}), false},
		{"not retryable", nodeRefusal(devicewire.CodeDeadline, "context canceled", map[string]any{"delivered": "none", "retryable": false}), false},
		{"another code", nodeRefusal("launcher_missing", "no such launcher", map[string]any{"delivered": "none", "retryable": true}), false},
		{"after a briefing's native thread", nativeThreadStartedError{preparationTimeoutRefusal()}, false},
	} {
		if got := isTransientPreDeliveryError(tc.err); got != tc.want {
			t.Errorf("%s: isTransientPreDeliveryError = %v, want %v", tc.name, got, tc.want)
		}
	}
}
