package scheduledrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func codedBusy(code, delivered, reason string, retryable *bool) error {
	data := map[string]any{"reason": reason}
	if delivered != "" {
		data["delivered"] = delivered
	}
	if retryable != nil {
		data["retryable"] = *retryable
	}
	raw, _ := json.Marshal(data)
	return &rpc.Error{Code: code, Message: "busy", Data: raw}
}

// TestIsBusyRefusalClassifiesTheBusyContract covers the structured busy contract, the legacy node bare
// sentinel, the adapter/runtime busy codes, and the negative cases that must keep the conservative path.
func TestIsBusyRefusalClassifiesTheBusyContract(t *testing.T) {
	retry := true
	noRetry := false
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"structured conversation busy none", codedBusy(assistantwire.CodeConversationBusy, "none", "runner_still_running", &retry), true},
		{"structured busy retire timeout", codedBusy(assistantwire.CodeConversationBusy, "none", "runner_retire_timeout", &retry), true},
		{"legacy node bare text", errors.New("runner conversation still running"), true},
		{"legacy text wrapped", func() error {
			return errors.New("assistant.send: runner conversation still running")
		}(), true},
		{"adapter busy none", codedBusy("adapter_busy", "none", "adapter", &retry), true},
		{"compacting none", codedBusy(assistantwire.CodeConversationCompacting, "none", "compaction", nil), true},
		{"runtime away none", codedBusy("runtime_away", "none", "away", nil), true},
		{"handover none", codedBusy("handover", "none", "handover", nil), true},
		{"node restarting none", codedBusy("node_restarting", "none", "restart", nil), true},
		{"agy pool full none", codedBusy(proto.CodeAgyPoolFull, "none", "pool", &retry), true},
		{"agy upgrading none", codedBusy(proto.CodeAgyUpgrading, "none", "upgrade", nil), true},
		{"agy cold start timeout none", codedBusy(proto.CodeAgyColdStartTimeout, "none", "cold", nil), true},
		{"agy mcp unavailable none", codedBusy(proto.CodeAgyMCPUnavailable, "none", "receipt_unavailable", &retry), true},
		{"runtimebusy generic retryable none", codedBusy("some_runtime_busy", "none", "x", &retry), true},
		{"codex writer busy none", codedBusy(assistantwire.CodeCodexWriterBusy, "none", "writer", nil), true},
		{"codex writer busy without delivery data", &rpc.Error{Code: assistantwire.CodeCodexWriterBusy, Message: "busy"}, true},
		{"legacy node codex active writer text", &rpc.Error{Code: "internal",
			Message: "codex (codex app-server) did not start: codex: thread example already has an active writer (-32600)"}, true},
		{"legacy node codex active writer wrapped", fmt.Errorf("assistant.send: %w",
			errors.New("codex: thread example already has an active writer (-32600)")), true},

		{"nil", nil, false},
		{"plain lost rpc error", errors.New("rpc: connection closed"), false},
		{"context deadline", context.DeadlineExceeded, false},
		{"busy but delivery unknown", codedBusy(assistantwire.CodeConversationBusy, "unknown", "runner_still_running", &retry), false},
		{"busy but delivery yes", codedBusy(assistantwire.CodeConversationBusy, "yes", "runner_still_running", &retry), false},
		{"generic runtime refusal not retryable", codedBusy("some_runtime_busy", "none", "x", &noRetry), false},
		{"conversation gone", errors.New("conversation chat-1 is gone"), false},
		{"model invalid confirmed none", codedBusy("err_model_invalid", "none", "model", nil), false},
		{"setup code confirmed none", codedBusy("launcher_missing", "none", "setup", nil), false},
		{"cancelled runtime", codedBusy("cancelled", "none", "cancel", nil), false},
		{"codex writer busy but delivered", codedBusy(assistantwire.CodeCodexWriterBusy, "yes", "writer", nil), false},
		{"codex writer busy delivery unknown", codedBusy(assistantwire.CodeCodexWriterBusy, "unknown", "writer", nil), false},
		{"other codex invalid request", errors.New("codex: invalid request (-32600)"), false},
		{"active writer text without the codex code", errors.New("thread example already has an active writer"), false},
		{"active writer text after a lost reply", fmt.Errorf("codex: thread example already has an active writer (-32600): %w", context.DeadlineExceeded), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsBusyRefusal(tc.err); got != tc.want {
				t.Fatalf("IsBusyRefusal(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestTargetConversationBusy(t *testing.T) {
	retry := true
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"conversation busy", codedBusy(assistantwire.CodeConversationBusy, "none", "runner_still_running", &retry), true},
		{"conversation compacting", codedBusy(assistantwire.CodeConversationCompacting, "none", "compaction", nil), true},
		{"codex writer busy", codedBusy(assistantwire.CodeCodexWriterBusy, "none", "writer", nil), true},
		{"legacy codex writer busy", errors.New("codex: thread example already has an active writer (-32600)"), true},
		{"legacy runner busy", errors.New("runner conversation still running"), true},
		{"agy pool full", codedBusy(proto.CodeAgyPoolFull, "none", "pool", &retry), false},
		{"runtime away", codedBusy("runtime_away", "none", "away", nil), false},
		{"generic retryable refusal", codedBusy("some_runtime_busy", "none", "x", &retry), false},
		{"partial delivery", codedBusy(assistantwire.CodeConversationBusy, "partial", "runner_still_running", &retry), false},
		{"missing delivery evidence", codedBusy(assistantwire.CodeConversationBusy, "", "runner_still_running", &retry), false},
		{"nil", nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := TargetConversationBusy(tc.err); got != tc.want {
				t.Fatalf("TargetConversationBusy(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// TestClassifyDispatchErrorKinds checks the closed kind mapping used by the scheduler.
func TestClassifyDispatchErrorKinds(t *testing.T) {
	retry := true
	if got := ClassifyDispatchError(codedBusy(assistantwire.CodeConversationBusy, "none", "x", &retry)); got != DispatchErrBusyDefer {
		t.Fatalf("busy kind = %v", got)
	}
	if got := ClassifyDispatchError(errors.New("runner conversation still running")); got != DispatchErrBusyDefer {
		t.Fatalf("legacy kind = %v", got)
	}
	if got := ClassifyDispatchError(codedBusy("err_model_invalid", "none", "x", nil)); got != DispatchErrConfirmedFailed {
		t.Fatalf("confirmed failed kind = %v", got)
	}
	if got := ClassifyDispatchError(context.DeadlineExceeded); got != DispatchErrUnknown {
		t.Fatalf("unknown kind = %v", got)
	}
	if got := ClassifyDispatchError(nil); got != DispatchErrUnknown {
		t.Fatalf("nil kind = %v", got)
	}
}

// TestBusyRetryDelayLadder verifies the bounded 10s->15s->30s->30s backoff.
func TestBusyRetryDelayLadder(t *testing.T) {
	want := []time.Duration{10 * time.Second, 15 * time.Second, 30 * time.Second, 30 * time.Second, 30 * time.Second}
	for attempt, wantDelay := range want {
		if got := BusyRetryDelay(attempt); got != wantDelay {
			t.Fatalf("BusyRetryDelay(%d) = %v, want %v", attempt, got, wantDelay)
		}
	}
	if got := BusyRetryDelay(-1); got != 10*time.Second {
		t.Fatalf("BusyRetryDelay(-1) = %v, want 10s", got)
	}
}

// TestBusyWaitBudgetTable verifies the per-repeat budgets from the design.
func TestBusyWaitBudgetTable(t *testing.T) {
	tests := []struct {
		repeat       string
		everyMinutes int
		want         time.Duration
	}{
		{"once", 0, 30 * time.Minute},
		{"daily", 0, 30 * time.Minute},
		{"cron", 0, 30 * time.Minute},
		{"", 0, 30 * time.Minute},
		{"interval", 10, 10 * time.Minute},
		{"interval", 1, 5 * time.Minute},
		{"interval", 0, 5 * time.Minute},
		{"interval", 60, 30 * time.Minute},
		{"interval", 120, 30 * time.Minute},
		{"interval", 30, 30 * time.Minute},
		{"interval", 5, 5 * time.Minute},
	}
	for _, tc := range tests {
		got := BusyWaitBudget(tc.repeat, tc.everyMinutes)
		if got != tc.want {
			t.Fatalf("BusyWaitBudget(%q, %d) = %v, want %v", tc.repeat, tc.everyMinutes, got, tc.want)
		}
	}
}

// TestDispatchOnceIDDeterministic verifies the deterministic sched- prefixed key and its stability across retries.
func TestDispatchOnceIDDeterministic(t *testing.T) {
	due := time.Date(2026, 12, 6, 1, 2, 3, 0, time.UTC)
	started := due.Add(2 * time.Second)
	first := DispatchOnceID("task-1", due, started)
	second := DispatchOnceID("task-1", due, started)
	if first != second {
		t.Fatalf("DispatchOnceID not deterministic: %q vs %q", first, second)
	}
	if len(first) <= len("sched-") || first[:len("sched-")] != "sched-" {
		t.Fatalf("DispatchOnceID = %q, want sched- prefix", first)
	}
	if DispatchOnceID("task-1", due, started) == DispatchOnceID("task-2", due, started) {
		t.Fatal("different task ids must produce different once ids")
	}
	if DispatchOnceID("task-1", due, started) == DispatchOnceID("task-1", due.Add(time.Second), started) {
		t.Fatal("different due times must produce different once ids")
	}
	// It is built on the existing DispatchWaitID identity, so the occurrence id stays the same core.
	want := "sched-" + DispatchWaitID("task-1", due, started)
	if first != want {
		t.Fatalf("DispatchOnceID = %q, want %q", first, want)
	}
}
