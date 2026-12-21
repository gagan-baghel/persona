package compactbeforeinput_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/node/compactbeforeinput"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	testWindow = 200000
	testTokens = 190000 // 95% of the window: over proto.ContextNearlyFull's share.
)

type recordedRefusal struct {
	code string
	msg  string
	data map[string]any
}

func (r recordedRefusal) Error() string { return r.code + ": " + r.msg }

type fakeGate struct {
	mu sync.Mutex

	view       compactbeforeinput.View
	useTokens  int
	useWindow  int
	compacting bool
	exited     chan struct{}
	timeout    time.Duration
	idleWait   time.Duration

	startCount  int
	startOrigin string
	startAt     time.Time
	startErr    error
	started     chan struct{}

	compaction *proto.Compaction
	refusals   []recordedRefusal
	logs       []string

	recordedTokens []int
	claimCount     int
	claimOK        bool
}

func newFakeGate() *fakeGate {
	return &fakeGate{
		view:     fullView("claude"),
		exited:   make(chan struct{}),
		started:  make(chan struct{}, 8),
		timeout:  5 * time.Second,
		idleWait: compactbeforeinput.DeliveryWait,
		claimOK:  true,
	}
}

func fullView(agent string) compactbeforeinput.View {
	return compactbeforeinput.NewView(agent).
		WithContext(testTokens, testWindow).
		WithProcess(false, false, false, false, false)
}

func (f *fakeGate) View() compactbeforeinput.View { return f.view }

func (f *fakeGate) Compacting() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.compacting
}

func (f *fakeGate) Exited() <-chan struct{} { return f.exited }

func (f *fakeGate) Logf(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logs = append(f.logs, format)
}

func (f *fakeGate) ShortID(id string) string { return id }

func (f *fakeGate) ContextUse(string) (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.useTokens, f.useWindow
}

func (f *fakeGate) StartCompaction(_ context.Context, at time.Time, origin string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startCount++
	f.startOrigin = origin
	f.startAt = at
	select {
	case f.started <- struct{}{}:
	default:
	}
	if f.startErr != nil {
		return f.startErr
	}
	f.compacting = true
	return nil
}

func (f *fakeGate) CompactionOf(string) *proto.Compaction {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.compaction
}

func (f *fakeGate) Refusal(code, msg string, data map[string]any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refusals = append(f.refusals, recordedRefusal{code: code, msg: msg, data: data})
	return recordedRefusal{code: code, msg: msg, data: data}
}

func (f *fakeGate) CompactionTimeout() time.Duration { return f.timeout }
func (f *fakeGate) IdleWait() time.Duration          { return f.idleWait }

func (f *fakeGate) RecordIdleContext(_ string, tokens int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordedTokens = append(f.recordedTokens, tokens)
}

func (f *fakeGate) ClaimIdleAttempt(string, *assistantwire.IdleCompaction, time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.claimCount++
	return f.claimOK
}

func (f *fakeGate) waitStart(t *testing.T) {
	t.Helper()
	select {
	case <-f.started:
	case <-time.After(2 * time.Second):
		t.Fatal("StartCompaction was not called")
	}
}

// settleGeneration clears the process flag and publishes a terminal record for the generation the gate started.
func (f *fakeGate) settleGeneration(state string, errMsg string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	finished := time.Now().UTC()
	f.compacting = false
	f.compaction = &proto.Compaction{
		State: state, StartedAt: f.startAt, FinishedAt: &finished, Error: errMsg,
	}
}

func (f *fakeGate) clearCompacting() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.compacting = false
}

func (f *fakeGate) lastRefusal(t *testing.T) recordedRefusal {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.refusals) == 0 {
		t.Fatal("expected a refusal, got none")
	}
	return f.refusals[len(f.refusals)-1]
}

func explicitCtx() context.Context {
	return compactbeforeinput.WithExplicit(context.Background(), true)
}

func runExplicit(ctx context.Context, g compactbeforeinput.Gate, text string) (bool, error) {
	return compactbeforeinput.RunExplicit(ctx, g, compactbeforeinput.NewRequest("sess-1", text, nil))
}

func TestRetryEligible(t *testing.T) {
	finished := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	started := finished.Add(-time.Second)
	now := finished.Add(compactbeforeinput.RetryDelay)
	run := proto.Compaction{State: proto.CompactionFailed, StartedAt: started, FinishedAt: &finished}
	for _, failure := range []string{
		"Summarization produced empty response", "HTTP 502", "HTTP 503", "HTTP 504", "HTTP 529",
		"UPSTREAM request failed", "Request TIMEOUT", "DEADLINE EXCEEDED", "Service OVERLOADED",
		"CONNECTION RESET by peer", "unexpected EOF", "Bad Gateway",
	} {
		t.Run(failure, func(t *testing.T) {
			run.Error = failure
			if !compactbeforeinput.RetryEligible(false, started, &run, now) {
				t.Fatal("transient failure was not eligible at the retry deadline")
			}
		})
	}
	for _, failure := range []string{"", "not enough messages to compact", "authentication failed (401)", "context canceled"} {
		run.Error = failure
		if compactbeforeinput.RetryEligible(false, started, &run, now) {
			t.Errorf("permanent failure %q was eligible for retry", failure)
		}
	}
	run.Error = "502 Bad Gateway"
	if compactbeforeinput.RetryEligible(false, started, &run, now.Add(-time.Nanosecond)) {
		t.Error("retried before the delay elapsed")
	}
	for _, otherRun := range []*proto.Compaction{
		nil,
		{State: proto.CompactionRunning, StartedAt: started, FinishedAt: &finished, Error: run.Error},
		{State: proto.CompactionFailed, StartedAt: started.Add(-time.Second), FinishedAt: &finished, Error: run.Error},
		{State: proto.CompactionFailed, StartedAt: started, Error: run.Error},
	} {
		if compactbeforeinput.RetryEligible(false, started, otherRun, now) {
			t.Errorf("retried without the matching completed failure: %+v", otherRun)
		}
	}
	// A second attempt (Retried=true) must not earn a third retry.
	if compactbeforeinput.RetryEligible(true, started, &run, now) {
		t.Error("an already-retried generation was eligible for another attempt")
	}
}

func TestRunExplicitCompactsBeforeSend(t *testing.T) {
	f := newFakeGate()
	type result struct {
		compacted bool
		err       error
	}
	done := make(chan result, 1)
	go func() {
		c, err := runExplicit(explicitCtx(), f, "follow-up marker")
		done <- result{c, err}
	}()
	f.waitStart(t)
	f.settleGeneration(proto.CompactionDone, "")
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("RunExplicit: %v", r.err)
		}
		if !r.compacted {
			t.Fatal("compacted = false, want true after a settled generation")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("RunExplicit did not return after the generation settled")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startCount != 1 {
		t.Fatalf("StartCompaction count = %d, want 1", f.startCount)
	}
	if f.startOrigin != "" {
		t.Fatalf("explicit start origin = %q, want empty", f.startOrigin)
	}
}

func TestRunExplicitPrefersTranscriptContext(t *testing.T) {
	f := newFakeGate()
	f.mu.Lock()
	f.useTokens, f.useWindow = testTokens, testWindow
	f.view = compactbeforeinput.NewView("claude") // process fallback unknown; transcript wins
	f.mu.Unlock()
	done := make(chan bool, 1)
	go func() {
		c, err := runExplicit(explicitCtx(), f, "hi")
		if err != nil {
			t.Errorf("RunExplicit: %v", err)
		}
		done <- c
	}()
	f.waitStart(t)
	f.settleGeneration(proto.CompactionDone, "")
	select {
	case compacted := <-done:
		if !compacted {
			t.Fatal("transcript-authoritative full window should compact")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("RunExplicit did not return")
	}
}

func TestRunExplicitSkipsWithHeadroom(t *testing.T) {
	f := newFakeGate()
	f.view = compactbeforeinput.NewView("claude").
		WithContext(100000, testWindow).
		WithProcess(false, false, false, false, false)
	c, err := runExplicit(explicitCtx(), f, "headroom")
	if err != nil || c {
		t.Fatalf("headroom must not compact: compacted=%v err=%v", c, err)
	}
	if f.startCount != 0 {
		t.Fatalf("StartCompaction called %d times with headroom", f.startCount)
	}
}

func TestRunExplicitDisabledWithoutContextKey(t *testing.T) {
	f := newFakeGate()
	c, err := runExplicit(context.Background(), f, "full but flag absent")
	if err != nil || c {
		t.Fatalf("without the key the gate must be inert: compacted=%v err=%v", c, err)
	}
	if f.startCount != 0 {
		t.Fatal("StartCompaction called without CompactIfFull")
	}
}

func TestRunExplicitEmptyMessageSkips(t *testing.T) {
	f := newFakeGate()
	c, err := runExplicit(explicitCtx(), f, "   ")
	if err != nil || c {
		t.Fatalf("blank message must pass through: compacted=%v err=%v", c, err)
	}
	if f.startCount != 0 {
		t.Fatal("StartCompaction called for a blank message")
	}
}

func TestRunExplicitOtherAgentSendsVerbatim(t *testing.T) {
	f := newFakeGate()
	f.view = fullView("agy")
	c, err := runExplicit(explicitCtx(), f, "hello")
	if err != nil || c {
		t.Fatalf("unsupported runtime must send verbatim: compacted=%v err=%v", c, err)
	}
	if f.startCount != 0 {
		t.Fatal("StartCompaction called for a non-claude/codex runtime")
	}
}

func TestRunExplicitRefusesWhileCompacting(t *testing.T) {
	f := newFakeGate()
	f.view = fullView("claude").WithProcess(false, true, false, false, false)
	_, err := runExplicit(explicitCtx(), f, "x")
	r := f.lastRefusal(t)
	if r.code != assistantwire.CodeConversationCompacting {
		t.Fatalf("code = %q, want %q (err=%v)", r.code, assistantwire.CodeConversationCompacting, err)
	}
	if f.startCount != 0 {
		t.Fatal("a concurrent compaction must not be joined or duplicated")
	}
}

func TestRunExplicitBusyFallsBackToDelivery(t *testing.T) {
	for _, view := range []compactbeforeinput.View{
		fullView("claude").WithProcess(true, false, false, false, false),
		fullView("claude").WithProcess(false, false, false, false, true),
		fullView("claude").WithTurn("turn-1", 0),
		fullView("claude").WithTurn("", 2),
	} {
		f := newFakeGate()
		f.view = view
		compacted, err := runExplicit(explicitCtx(), f, "x")
		if err != nil {
			t.Fatalf("a busy turn must fall back to the ordinary send/queue path, got %v", err)
		}
		if compacted {
			t.Fatal("a busy turn must not report a compaction")
		}
		if f.startCount != 0 {
			t.Fatal("a busy turn must not start compaction")
		}
	}
}

func TestRunExplicitFailureWithholds(t *testing.T) {
	f := newFakeGate()
	done := make(chan error, 1)
	go func() {
		_, err := runExplicit(explicitCtx(), f, "failed compact")
		done <- err
	}()
	f.waitStart(t)
	f.settleGeneration(proto.CompactionFailed, "summarization produced empty response")
	select {
	case err := <-done:
		r := f.lastRefusal(t)
		if r.code != proto.CodeCompactFailed {
			t.Fatalf("code = %q, want %q (err=%v)", r.code, proto.CodeCompactFailed, err)
		}
		if detail, _ := r.data["detail"].(string); detail == "" {
			t.Fatalf("failure refusal must carry the detail: %v", r.data)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("RunExplicit did not return after a failed generation")
	}
}

func TestRunExplicitStartFailure(t *testing.T) {
	f := newFakeGate()
	f.startErr = errors.New("runtime refused /compact")
	_, err := runExplicit(explicitCtx(), f, "x")
	r := f.lastRefusal(t)
	if r.code != proto.CodeCompactFailed || err == nil {
		t.Fatalf("start failure must be a compact-failed refusal: code=%q err=%v", r.code, err)
	}
}

func TestRunExplicitCancelDefers(t *testing.T) {
	ctx, cancel := context.WithCancel(explicitCtx())
	defer cancel()
	f := newFakeGate()
	done := make(chan error, 1)
	go func() {
		_, err := runExplicit(ctx, f, "cancel me")
		done <- err
	}()
	f.waitStart(t)
	cancel()
	select {
	case err := <-done:
		r := f.lastRefusal(t)
		if r.code != assistantwire.CodeConversationCompacting {
			t.Fatalf("cancel code = %q, want %q (err=%v)", r.code, assistantwire.CodeConversationCompacting, err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled wait did not return")
	}
}

func TestRunExplicitProcessExitFails(t *testing.T) {
	f := newFakeGate()
	done := make(chan error, 1)
	go func() {
		_, err := runExplicit(explicitCtx(), f, "exit me")
		done <- err
	}()
	f.waitStart(t)
	close(f.exited)
	select {
	case err := <-done:
		r := f.lastRefusal(t)
		if r.code != proto.CodeCompactFailed {
			t.Fatalf("exit code = %q, want %q (err=%v)", r.code, proto.CodeCompactFailed, err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("process exit did not fail the wait")
	}
}

func idleInput() compactbeforeinput.IdleInput {
	policy := &assistantwire.IdleCompaction{Enabled: true, IdleMinutes: 30, ContextTokens: 300000}
	return compactbeforeinput.NewIdleInput(policy, &proto.MessageSource{})
}

func TestRunIdleStartsAutoAndReleasesWhenFlagClears(t *testing.T) {
	f := newFakeGate()
	done := make(chan error, 1)
	go func() { done <- compactbeforeinput.RunIdle(context.Background(), f, "sess-1", idleInput()) }()
	f.waitStart(t)
	f.clearCompacting()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunIdle: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("idle delivery did not release after compaction cleared")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startOrigin != "auto" || f.claimCount != 1 {
		t.Fatalf("origin=%q claims=%d, want auto + 1 claim", f.startOrigin, f.claimCount)
	}
	if len(f.recordedTokens) != 1 || f.recordedTokens[0] != testTokens {
		t.Fatalf("recorded tokens = %v, want [%d]", f.recordedTokens, testTokens)
	}
}

func TestRunIdleBusyWithoutCompactingSkips(t *testing.T) {
	f := newFakeGate()
	f.view = fullView("claude").WithProcess(true, false, false, false, false)
	if err := compactbeforeinput.RunIdle(context.Background(), f, "sess-1", idleInput()); err != nil {
		t.Fatal(err)
	}
	if f.claimCount != 0 || f.startCount != 0 {
		t.Fatal("a busy foreground turn must skip idle compaction")
	}
}

func TestRunIdleValidation(t *testing.T) {
	source := &proto.MessageSource{}
	cases := []struct {
		name   string
		agent  string
		policy *assistantwire.IdleCompaction
		src    *proto.MessageSource
	}{
		{"nil policy", "claude", nil, source},
		{"disabled", "claude", &assistantwire.IdleCompaction{Enabled: false}, source},
		{"idle minutes low", "claude", &assistantwire.IdleCompaction{Enabled: true, IdleMinutes: 0, ContextTokens: 300000}, source},
		{"idle minutes high", "claude", &assistantwire.IdleCompaction{Enabled: true, IdleMinutes: 1441, ContextTokens: 300000}, source},
		{"tokens low", "claude", &assistantwire.IdleCompaction{Enabled: true, IdleMinutes: 30, ContextTokens: 9999}, source},
		{"tokens high", "claude", &assistantwire.IdleCompaction{Enabled: true, IdleMinutes: 30, ContextTokens: 10000001}, source},
		{"nil source", "claude", &assistantwire.IdleCompaction{Enabled: true, IdleMinutes: 30, ContextTokens: 300000}, nil},
		{"codex only excluded", "codex", &assistantwire.IdleCompaction{Enabled: true, IdleMinutes: 30, ContextTokens: 300000}, source},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeGate()
			f.view = fullView(tc.agent)
			in := compactbeforeinput.NewIdleInput(tc.policy, tc.src)
			if err := compactbeforeinput.RunIdle(context.Background(), f, "sess-1", in); err != nil {
				t.Fatalf("invalid input must be inert: %v", err)
			}
			if f.claimCount != 0 || f.startCount != 0 {
				t.Fatal("invalid idle input must not claim or start")
			}
		})
	}
}

func TestRunIdleAlreadyCompactingRefuses(t *testing.T) {
	f := newFakeGate()
	f.view = fullView("claude").WithProcess(false, true, false, false, false)
	err := compactbeforeinput.RunIdle(context.Background(), f, "sess-1", idleInput())
	if err == nil {
		t.Fatal("expected a compacting refusal")
	}
	r := f.lastRefusal(t)
	if r.code != assistantwire.CodeConversationCompacting {
		t.Fatalf("code = %q, want %q", r.code, assistantwire.CodeConversationCompacting)
	}
	if f.startCount != 0 {
		t.Fatal("must not start a second compaction while one runs")
	}
}

func TestRunIdleClaimDeniedSkips(t *testing.T) {
	f := newFakeGate()
	f.claimOK = false
	if err := compactbeforeinput.RunIdle(context.Background(), f, "sess-1", idleInput()); err != nil {
		t.Fatal(err)
	}
	if f.startCount != 0 {
		t.Fatal("a denied attempt latch must not start compaction")
	}
}

func TestRunIdleTimeoutRefuses(t *testing.T) {
	f := newFakeGate()
	f.idleWait = 15 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := compactbeforeinput.RunIdle(ctx, f, "sess-1", idleInput())
	if err == nil {
		t.Fatal("expected a timeout refusal")
	}
	r := f.lastRefusal(t)
	if r.code != assistantwire.CodeConversationCompacting {
		t.Fatalf("timeout code = %q, want %q", r.code, assistantwire.CodeConversationCompacting)
	}
}

func TestRunIdleCancelReturnsContextError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	f := newFakeGate()
	done := make(chan error, 1)
	go func() { done <- compactbeforeinput.RunIdle(ctx, f, "sess-1", idleInput()) }()
	f.waitStart(t)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel must surface ctx error, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled idle wait did not return")
	}
}

func TestRunIdleProcessExitReturnsError(t *testing.T) {
	f := newFakeGate()
	done := make(chan error, 1)
	go func() { done <- compactbeforeinput.RunIdle(context.Background(), f, "sess-1", idleInput()) }()
	f.waitStart(t)
	close(f.exited)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("process exit must error the idle wait")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("process exit did not end the idle wait")
	}
}
