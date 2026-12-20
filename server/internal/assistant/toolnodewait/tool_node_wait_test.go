package toolnodewait

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Only a model's tool call is bounded, only for the methods listed, and never past a deadline its own code chose (a
// send that resumes a closed agent waits minutes).
func TestToolNodeContextBounds(t *testing.T) {
	plain := context.Background()
	if _, cancel, bounded := Bound(plain, assistantwire.DeviceSessionItems, nil); bounded {
		cancel()
		t.Fatal("a call that is not a tool's was bounded")
	}
	tool := AsToolCall(plain)
	if _, cancel, bounded := Bound(tool, assistantwire.DeviceSessionStart, nil); bounded {
		cancel()
		t.Fatal("an agent's start was bounded")
	}
	ctx, cancel, bounded := Bound(tool, assistantwire.DeviceSessionItems, nil)
	defer cancel()
	if d, ok := ctx.Deadline(); !bounded || !ok || time.Until(d) > toolNodeWait[assistantwire.DeviceSessionItems] {
		t.Fatalf("session.items: bounded=%v deadline=%v", bounded, d)
	}
	long, lcancel := context.WithTimeout(tool, 5*time.Minute)
	defer lcancel()
	if got, c, bounded := Bound(long, assistantwire.DeviceSessionSend, nil); bounded || got != long {
		c()
		t.Fatal("a tool's own longer deadline was cut short")
	}
}

// Reading a large cold transcript can take materially longer than an ordinary session.items call; the bound must
// leave room for the bounded tail parse instead of failing first at the old 20 s limit.
func TestSessionItemsWaitAllowsLargeTranscriptRead(t *testing.T) {
	if got := toolNodeWait[assistantwire.DeviceSessionItems]; got != 45*time.Second {
		t.Fatalf("session.items wait = %s, want 45s", got)
	}
}

// A test's own waits replace the default ones whole: a method they do not list is not bounded, and the bound's cause
// is ErrNodeSilent.
func TestBoundTakesTheTestsWaits(t *testing.T) {
	tool := AsToolCall(context.Background())
	if _, cancel, bounded := Bound(tool, assistantwire.DeviceSessionItems, map[string]time.Duration{}); bounded {
		cancel()
		t.Fatal("a method the test's waits do not list was bounded")
	}
	ctx, cancel, bounded := Bound(tool, "session.close", map[string]time.Duration{"session.close": time.Millisecond})
	defer cancel()
	<-ctx.Done()
	if !bounded || !errors.Is(context.Cause(ctx), ErrNodeSilent) {
		t.Fatalf("bounded=%v cause=%v", bounded, context.Cause(ctx))
	}
}

// The error says the computer, the wait, the node's last report and what that leaves, and unwraps to the call's own
// error.
func TestSilentErrorSaysTheWaitTheLastReportAndWhatItLeaves(t *testing.T) {
	for _, tc := range []struct {
		method     string
		waits      map[string]time.Duration
		lastReport time.Duration
		want       string
	}{
		{assistantwire.DeviceSessionSend, map[string]time.Duration{assistantwire.DeviceSessionSend: 90 * time.Second}, -1,
			"the node on alpha-box did not answer within 90s (no report from it is known): it is not known whether it " +
				"was done. The computer may be asleep or its node stuck; go on without it or try again later"},
		{assistantwire.DeviceSessionItems, nil, 3 * time.Hour,
			"the node on alpha-box did not answer within 45s (its last report was 3 h ago): the transcript could not be " +
				"read. The computer may be asleep or its node stuck; go on without it or try again later"},
		{"session.close", map[string]time.Duration{}, 5 * time.Minute,
			"the node on alpha-box did not answer within 0s (its last report was 5 min ago): it is not known whether it " +
				"was done. The computer may be asleep or its node stuck; go on without it or try again later"},
	} {
		err := NewSilentError(context.DeadlineExceeded, "alpha-box", tc.method, tc.waits, tc.lastReport)
		if got := err.Error(); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.method, got, tc.want)
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: does not unwrap to the call's error", tc.method)
		}
	}
}

// An age reads in seconds under two minutes, in minutes under two hours, and in hours after that.
func TestRoundAge(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0:                             "0s",
		1499 * time.Millisecond:       "1s",
		2*time.Minute - time.Second:   "119s",
		2 * time.Minute:               "2 min",
		2*time.Hour - time.Minute:     "119 min",
		2 * time.Hour:                 "2 h",
		26*time.Hour + 31*time.Minute: "27 h",
	} {
		if got := roundAge(d); got != want {
			t.Errorf("roundAge(%s) = %q, want %q", d, got, want)
		}
	}
}
