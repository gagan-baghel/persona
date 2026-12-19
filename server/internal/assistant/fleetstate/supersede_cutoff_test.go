package fleetstate

// Committed cutoff-rule coverage for the stale-needs-you supersession follow-up
// (PR #33597 follow-up, Refs #33591). The tables here were the independent
// acceptance counterexamples: every predicate mutation below must be caught by
// these tests. The real-Service wiring lives in the assistant root package.

import (
	"math/rand"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// The boundary contract: a wait at or before the cutoff is stale, one after it
// is fresh. A zero cutoff is the historical "every wait is stale" input.
func TestStaleWaitBoundaryTable(t *testing.T) {
	at := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	var zero time.Time
	for _, c := range []struct {
		name         string
		cutoff, wait time.Time
		stale, fresh bool
	}{
		{"1ns before", at, at.Add(-time.Nanosecond), true, false},
		{"exactly at", at, at, true, false},
		{"same instant, another zone", at, at.In(time.FixedZone("x", 8*3600)), true, false},
		{"1ns after", at, at.Add(time.Nanosecond), false, true},
		{"zero cutoff, wait now", zero, at, true, false},
		{"zero cutoff, zero wait", zero, zero, true, false},
		{"zero wait", at, zero, true, false},
	} {
		if got := StaleWait(c.cutoff, c.wait); got != c.stale {
			t.Errorf("StaleWait %s = %v, want %v", c.name, got, c.stale)
		}
		if got := FreshActivity(c.cutoff, c.wait); got != c.fresh {
			t.Errorf("FreshActivity %s = %v, want %v", c.name, got, c.fresh)
		}
	}
}

// Each supersession cause (closed, cancelled, reassigned, dismissed) stamps the
// cutoff with its event time: close/cancel uses DoneAt; hand-off uses the
// link's ReleasedAt or DismissedAt. The cutoff is inclusive, so a wait exactly
// at it is stale and one nanosecond later is fresh. A released link without an
// event time keeps the zero cutoff (everything stale), matching the legacy
// bit-only constructors.
func TestCutoffByCauseAndBoundary(t *testing.T) {
	cutoff := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	linked := cutoff.Add(-time.Hour)
	causes := []struct {
		name  string
		tasks []OwnedTask
	}{
		{"closed", []OwnedTask{NewOwnedTaskAt(true, &cutoff, []OwnedAgent{
			NewOwnedAgentAt("mac", "s", &linked, nil)})}},
		{"cancelled", []OwnedTask{NewOwnedTaskAt(true, &cutoff, []OwnedAgent{
			NewOwnedAgentAt("mac", "s", &linked, nil)})}},
		{"reassigned", []OwnedTask{NewOwnedTaskAt(false, nil, []OwnedAgent{
			NewOwnedAgentAt("mac", "s", &cutoff, nil),
			NewOwnedAgent("mac", "new", true),
		})}},
		{"dismissed", []OwnedTask{NewOwnedTaskAt(false, nil, []OwnedAgent{
			NewOwnedAgentAt("mac", "s", nil, &cutoff), // root adapter passes DismissedAt
			NewOwnedAgent("mac", "new", true),
		})}},
	}
	for _, c := range causes {
		t.Run(c.name, func(t *testing.T) {
			got := SupersededCutoffs(c.tasks)
			cut, ok := got[[2]string{"mac", "s"}]
			if !ok {
				t.Fatalf("%s: no cutoff for the superseded session", c.name)
			}
			if !cut.Equal(cutoff) {
				t.Errorf("%s: cutoff = %s, want %s", c.name, cut, cutoff)
			}
			for _, d := range []struct {
				name  string
				at    time.Time
				stale bool
			}{
				{"1ns before", cutoff.Add(-time.Nanosecond), true},
				{"exactly at", cutoff, true},
				{"1ns after", cutoff.Add(time.Nanosecond), false},
			} {
				if stale := StaleWait(cut, d.at); stale != d.stale {
					t.Errorf("%s/%s: StaleWait = %v, want %v", c.name, d.name, stale, d.stale)
				}
				if fresh := FreshActivity(cut, d.at); fresh == d.stale {
					t.Errorf("%s/%s: FreshActivity = %v, want %v", c.name, d.name, fresh, !d.stale)
				}
			}
		})
	}
}

// Two closed to-dos for one session take the latest close time regardless of
// insertion order, so a wait between the two closes is stale against the later
// cutoff.
func TestCutoffLatestAcrossTasks(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	first, second := now.Add(-3*time.Hour), now.Add(-time.Hour)
	build := func(order []time.Time) []OwnedTask {
		tasks := make([]OwnedTask, 0, len(order))
		for _, at := range order {
			tasks = append(tasks, NewOwnedTaskAt(true, &at, []OwnedAgent{NewOwnedAgent("mac", "s", true)}))
		}
		return tasks
	}
	for _, order := range [][]time.Time{{first, second}, {second, first}} {
		got := SupersededCutoffs(build(order))
		c, ok := got[[2]string{"mac", "s"}]
		if !ok || !c.Equal(second) {
			t.Errorf("order %v: cutoff = %v present=%v, want %s", order, c, ok, second)
		}
		if !StaleWait(c, now.Add(-2*time.Hour)) {
			t.Error("a wait between the two closes must be stale against the latest cutoff")
		}
		if StaleWait(c, now.Add(-time.Minute)) {
			t.Error("a wait after the latest close must stay fresh")
		}
	}
}

type cutoffBookLink struct {
	m, s     string
	active   bool
	released time.Time
}
type cutoffBookTask struct {
	closed   bool
	closedAt time.Time
	links    []cutoffBookLink
}

// Reference written from the issue text, not from the implementation.
func cutoffReference(book []cutoffBookTask) map[[2]string]time.Time {
	current := map[[2]string]bool{}
	for _, t := range book {
		for _, l := range t.links {
			if !t.closed && l.active && l.s != "" {
				current[[2]string{l.m, l.s}] = true
			}
		}
	}
	out := map[[2]string]time.Time{}
	for _, t := range book {
		for _, l := range t.links {
			k := [2]string{l.m, l.s}
			if l.s == "" || current[k] {
				continue
			}
			var events []time.Time
			if t.closed {
				events = append(events, t.closedAt)
			}
			if !l.active {
				successor := false
				for _, o := range t.links {
					if o.active && o.s != "" && (o.m != l.m || o.s != l.s) {
						successor = true
					}
				}
				if successor || t.closed {
					events = append(events, l.released)
				}
			}
			if len(events) == 0 {
				continue
			}
			latest := events[0]
			for _, e := range events {
				if e.After(latest) {
					latest = e
				}
			}
			if cur, ok := out[k]; !ok || latest.After(cur) {
				out[k] = latest
			}
		}
	}
	return out
}

func cutoffBuild(book []cutoffBookTask) []OwnedTask {
	tasks := make([]OwnedTask, 0, len(book))
	for _, t := range book {
		agents := make([]OwnedAgent, 0, len(t.links))
		for _, l := range t.links {
			if l.active {
				agents = append(agents, NewOwnedAgent(l.m, l.s, true))
			} else {
				agents = append(agents, NewOwnedAgentAt(l.m, l.s, &l.released, nil))
			}
		}
		tasks = append(tasks, NewOwnedTaskAt(t.closed, &t.closedAt, agents))
	}
	return tasks
}

// Random books against the independent reference: the aggregate cutoff is the
// latest relevant event time, independent of task order.
func TestSupersededCutoffsAgainstReference(t *testing.T) {
	rng := rand.New(rand.NewSource(33597))
	base := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	sessions := []string{"a", "b", "c", "d", ""}
	machines := []string{"m1", "m2"}
	mismatched := 0
	for i := 0; i < 20000; i++ {
		book := make([]cutoffBookTask, 1+rng.Intn(4))
		for j := range book {
			tk := cutoffBookTask{closed: rng.Intn(3) == 0}
			if tk.closed {
				tk.closedAt = base.Add(time.Duration(rng.Intn(100)) * time.Minute)
			}
			for k, n := 0, rng.Intn(4); k < n; k++ {
				l := cutoffBookLink{m: machines[rng.Intn(2)], s: sessions[rng.Intn(len(sessions))], active: rng.Intn(2) == 0}
				if !l.active {
					l.released = base.Add(time.Duration(rng.Intn(100)) * time.Minute)
				}
				tk.links = append(tk.links, l)
			}
			book[j] = tk
		}
		want := cutoffReference(book)
		got := SupersededCutoffs(cutoffBuild(book))
		keys := SupersededKeys(cutoffBuild(book))
		ok := len(got) == len(want) && len(keys) == len(want)
		for k, w := range want {
			g, has := got[k]
			if _, inKeys := keys[k]; !has || !inKeys || !g.Equal(w) {
				ok = false
			}
			if has && (StaleWait(g, g.Add(time.Nanosecond)) || !StaleWait(g, g)) {
				ok = false
			}
		}
		rev := make([]cutoffBookTask, len(book))
		for j := range book {
			rev[len(book)-1-j] = book[j]
		}
		for k, g := range SupersededCutoffs(cutoffBuild(rev)) {
			if w, has := want[k]; !has || !g.Equal(w) {
				ok = false
			}
		}
		for _, tk := range book {
			for _, l := range tk.links {
				if _, has := got[[2]string{l.m, l.s}]; has && !tk.closed && l.active && l.s != "" {
					ok = false
				}
			}
		}
		if !ok {
			mismatched++
			if mismatched <= 3 {
				t.Errorf("book %d: got %v, reference %v\nbook: %+v", i, got, want, book)
			}
		}
	}
	if mismatched > 0 {
		t.Errorf("%d books disagree with the reference", mismatched)
	}
}

// Timeless bit-only inputs still give the historical zero cutoff: every wait
// of a superseded key is stale.
func TestCutoffTimelessInputs(t *testing.T) {
	cut := SupersededCutoffs([]OwnedTask{NewOwnedTask(true, []OwnedAgent{NewOwnedAgent("m", "s", true)})})
	c, ok := cut[[2]string{"m", "s"}]
	if !ok || !c.IsZero() || !StaleWait(c, time.Now()) || FreshActivity(c, time.Now()) {
		t.Errorf("timeless closed to-do: cutoff=%v present=%v", c, ok)
	}
}

// S9 clock domain: only an obviously skewed node clock is corrected to the hub
// receive time; normal skew and missing receive stamps pass the node time through.
func TestEffectiveWaitAtClockSkew(t *testing.T) {
	received := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name     string
		nodeAt   time.Time
		received time.Time
		want     time.Time
	}{
		{"synced", received.Add(-20 * time.Millisecond), received, received.Add(-20 * time.Millisecond)},
		{"within guard", received.Add(-time.Minute), received, received.Add(-time.Minute)},
		{"slow clock corrected", received.Add(-5 * time.Minute), received, received},
		{"fast clock corrected", received.Add(5 * time.Minute), received, received},
		{"exactly at guard kept", received.Add(-ClockSkewGuard), received, received.Add(-ClockSkewGuard)},
		{"zero receive keeps node time", received.Add(-5 * time.Minute), time.Time{}, received.Add(-5 * time.Minute)},
		{"both zero", time.Time{}, time.Time{}, time.Time{}},
	} {
		if got := EffectiveWaitAt(c.nodeAt, c.received); !got.Equal(c.want) {
			t.Errorf("%s: EffectiveWaitAt = %s, want %s", c.name, got, c.want)
		}
	}
}

// The slow-clock scenario from the acceptance observation: a card really made
// after the close but stamped five minutes slow must compare fresh against the
// hub cutoff once corrected.
func TestSlowClockCardAfterCutoffStaysFresh(t *testing.T) {
	closeAt := time.Now().Add(-2 * time.Minute).UTC()
	received := time.Now().UTC() // hub received it now, really created now
	slowNodeAt := received.Add(-5 * time.Minute)
	if !StaleWait(closeAt, slowNodeAt) {
		t.Fatal("expected the raw slow node time to look stale (the bug)")
	}
	effective := EffectiveWaitAt(slowNodeAt, received)
	if StaleWait(closeAt, effective) || !FreshActivity(closeAt, effective) {
		t.Fatalf("corrected time %s still judged stale against cutoff %s", effective, closeAt)
	}
}

func TestSameSettledTurnIdentity(t *testing.T) {
	settled := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name string
		cur  time.Time
		want bool
	}{
		{"exact", settled, true},
		{"within 2s", settled.Add(time.Second), true},
		{"1.9s before", settled.Add(-1900 * time.Millisecond), true},
		{"outside window", settled.Add(3 * time.Second), false},
		{"zero current", time.Time{}, false},
		{"zero settled", settled, false}, // handled below explicitly
	} {
		if c.name == "zero settled" {
			if SameSettledTurn(c.cur, time.Time{}) {
				t.Fatal("zero settled must not match")
			}
			continue
		}
		if got := SameSettledTurn(c.cur, settled); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestApplySuppressionBySettledTurnIdentity(t *testing.T) {
	settled := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	cutoff := settled.Add(time.Minute)
	// Same turn (even if its node clock is wildly skewed) is suppressed.
	s := &proto.Session{UpdatedAt: settled.Add(-59 * time.Minute), Asks: "?", AwaitsReply: true}
	ApplyStaleTurnSuppression(cutoff, s, settled.Add(-59*time.Minute))
	if s.AwaitsReply {
		t.Fatal("settled-turn Asks must be suppressed")
	}
	// A different/new turn is kept regardless of node skew.
	s = &proto.Session{UpdatedAt: settled.Add(-59 * time.Minute), Asks: "new", AwaitsReply: true}
	ApplyStaleTurnSuppression(cutoff, s, settled)
	if !s.AwaitsReply {
		t.Fatal("non-settled new turn must be kept")
	}
	// Matching identity clears user Work.
	w := &proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitUser, TurnAt: settled}
	s = &proto.Session{UpdatedAt: settled, Work: w, AwaitsReply: true}
	ApplyStaleTurnSuppression(cutoff, s, settled)
	if s.Work != nil || s.AwaitsReply {
		t.Fatalf("settled user Work must be cleared: %+v", s.Work)
	}
	// No identity and no hub At: fail open (keep).
	s = &proto.Session{UpdatedAt: settled, Asks: "?", AwaitsReply: true}
	ApplyStaleTurnSuppression(cutoff, s, time.Time{})
	if !s.AwaitsReply {
		t.Fatal("missing identity/hub evidence must fail open")
	}
	// Work.At hub supplement: before cutoff suppresses even without identity.
	atOld := cutoff.Add(-time.Second)
	s = &proto.Session{UpdatedAt: settled, Work: &proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitUser, At: atOld}, AwaitsReply: true}
	ApplyStaleTurnSuppression(cutoff, s, time.Time{})
	if s.AwaitsReply || s.Work != nil {
		t.Fatal("hub At before cutoff must suppress")
	}
	// Work.At after cutoff keeps.
	s = &proto.Session{UpdatedAt: settled, Work: &proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitUser, At: cutoff.Add(time.Minute)}, AwaitsReply: true}
	ApplyStaleTurnSuppression(cutoff, s, time.Time{})
	if !s.AwaitsReply || s.Work == nil {
		t.Fatal("hub At after cutoff must keep the wait")
	}
	// External Work is not cleared by identity.
	we := &proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitExternal, At: atOld}
	s = &proto.Session{UpdatedAt: settled, Work: we}
	ApplyStaleTurnSuppression(cutoff, s, settled)
	if s.Work == nil {
		t.Fatal("external Work must not be cleared")
	}
}
