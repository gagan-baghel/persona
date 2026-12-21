package supervisequeue

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// A stopped-state conflict (a turn error, a pending question) does not override a future native wakeup: the idle waits
// for the wake, and the conflict is only named.
func TestFutureNativeWakeSurvivesStoppedConflicts(t *testing.T) {
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	next := now.Add(time.Hour)
	for _, tc := range []struct {
		name, conflict string
		mutate         func(*proto.Session)
	}{
		{"turn error", "turn_error", func(c *proto.Session) { c.TurnError = "synthetic turn failure" }},
		{"needs you", "needs_you", func(c *proto.Session) { c.State, c.PendingInteractions = proto.StateNeedsYou, 1 }},
	} {
		c := proto.Session{SessionID: "agent", Status: proto.StatusDone, Loop: &proto.LoopInfo{Kind: "wakeup", NextAt: next}}
		tc.mutate(&c)
		if wake, conflict, ok := FutureNativeWake([]proto.Session{c}, now); !ok || !wake.Equal(next) || conflict != tc.conflict {
			t.Fatalf("%s overrode the future native wakeup: wake=%v conflict=%q ok=%v", tc.name, wake, conflict, ok)
		}
	}
}

// Each put-back without a sooner retry waits longer, from HoldMin doubling up to HoldMax; a sooner wake wins.
func TestHoldBacksOffAndHonoursASoonerRetry(t *testing.T) {
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	var h Hold
	if h.Pending(now) || !h.Due(now).Equal(now) {
		t.Fatal("the zero Hold holds")
	}
	want := []time.Duration{HoldMin, 2 * HoldMin, 4 * HoldMin, HoldMax, HoldMax}
	for i, w := range want {
		h = h.Defer(now, now, "")
		if got := h.Due(time.Time{}).Sub(now); got != w || !h.Pending(now) {
			t.Fatalf("put-back %d holds %s, want %s", i+1, got, w)
		}
	}
	wake := now.Add(5 * time.Second)
	if got := h.Defer(now, wake, "").Due(time.Time{}); !got.Equal(wake) {
		t.Fatalf("a sooner wake was not honoured: due %v, want %v", got, wake)
	}
	if later := now.Add(time.Hour); !h.Due(later).Equal(later) {
		t.Fatal("a later NotBefore did not win over the hold")
	}
}

// A hold for a busy recipient ends as soon as a list shows that recipient out of its turn, and only then.
func TestHoldReleasesWhenTheBusyRecipientIsFree(t *testing.T) {
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	busy := proto.Session{SessionID: "conv1", Status: proto.StatusWorking}
	to := InTurn(busy, true, "conv1")
	if to != "conv1" || InTurn(proto.Session{SessionID: "conv1", Status: proto.StatusIdle}, true, "conv1") != "" {
		t.Fatalf("InTurn = %q for a working recipient", to)
	}
	h := Hold{}.Defer(now, time.Time{}, to)
	if _, ok := h.Release([]proto.Session{busy}); ok {
		t.Fatal("a recipient still in its turn released the hold")
	}
	if _, ok := (Hold{}).Defer(now, time.Time{}, "").Release([]proto.Session{{SessionID: "conv1"}}); ok {
		t.Fatal("a hold for no recipient was released")
	}
	free, ok := h.Release([]proto.Session{{SessionID: "conv1", Status: proto.StatusIdle}})
	if !ok || free.Pending(now) {
		t.Fatal("the recipient's turn ended but the hold stayed")
	}
	if next := free.Defer(now, time.Time{}, ""); next.Due(time.Time{}).Sub(now) != 2*HoldMin {
		t.Fatal("releasing the hold reset its backoff")
	}
}

// The same stretch put back twice keeps the longer wait; only the first put-back and the one that first reaches
// HoldMax are worth a log line.
func TestHoldLaterAndNotable(t *testing.T) {
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	short, long := Hold{}.Defer(now, now.Add(time.Second), ""), Hold{}.Defer(now, time.Time{}, "")
	if !short.Later(long).Due(time.Time{}).Equal(long.Due(time.Time{})) || !long.Later(short).Due(time.Time{}).Equal(long.Due(time.Time{})) {
		t.Fatal("Later did not keep the longer wait")
	}
	var h Hold
	var notable []int
	for n := 1; n <= 12; n++ {
		if h = h.Defer(now, time.Time{}, ""); h.Notable() {
			notable = append(notable, n)
		}
	}
	if len(notable) != 2 || notable[0] != 1 || notable[1] != 4 { // 15 s, 30 s, 60 s, then 2 min from the fourth
		t.Fatalf("notable put-backs %v, want [1 4]", notable)
	}
}

// A time within the gathering second is due; an exact one (an outage recovery) is held until it has passed.
func TestHoldsGivesASecondUnlessExact(t *testing.T) {
	now := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	soon := now.Add(500 * time.Millisecond)
	if Holds(soon, now, false) || !Holds(soon, now, true) || !Holds(now.Add(2*time.Second), now, false) || Holds(now, now, true) {
		t.Fatal("Holds misjudged the gathering second")
	}
}
