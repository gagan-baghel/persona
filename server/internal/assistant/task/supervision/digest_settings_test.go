package supervision

import (
	"testing"
	"time"
)

func minutes(v int) *int { return &v }

func switchOf(v bool) *bool { return &v }

// policy is what PolicyOf returns, as one value the tests compare.
type policy struct {
	on                             bool
	batchWait, todoWait, dedupWait time.Duration
}

func policyOf(legacyBatchMinutes int, enabled *bool, batch, todoInterval, dedupWindow *int) policy {
	var p policy
	p.on, p.batchWait, p.todoWait, p.dedupWait = PolicyOf(legacyBatchMinutes, enabled, batch, todoInterval, dedupWindow)
	return p
}

func TestPolicyOfKeepsTheLegacyIntervalUntilTheSwitchIsWritten(t *testing.T) {
	if got := policyOf(0, nil, nil, nil, nil); got != (policy{}) {
		t.Fatalf("fresh settings enabled the digest: %+v", got)
	}
	// An unset master keeps the manager's legacy batch interval and nothing else, whatever the new minutes say.
	if got := policyOf(45, nil, minutes(45), minutes(5), minutes(5)); got != (policy{batchWait: 45 * time.Minute}) {
		t.Fatalf("unset master = %+v, want only the legacy 45-minute batch", got)
	}
	// An explicit off switches the legacy interval off too.
	if got := policyOf(45, switchOf(false), minutes(45), minutes(5), minutes(5)); got != (policy{}) {
		t.Fatalf("explicit off = %+v, want no batching", got)
	}
}

func TestPolicyOfResolvesTheEnabledDigest(t *testing.T) {
	on := switchOf(true)
	for _, tc := range []struct {
		name                       string
		legacy                     int
		batch, todo, dedup         *int
		wantBatch, wantTodo, wantD time.Duration
	}{
		{name: "defaults", wantBatch: 10 * time.Minute, wantTodo: 10 * time.Minute, wantD: 30 * time.Minute},
		{name: "saved values", legacy: 20, batch: minutes(20), todo: minutes(15), dedup: minutes(60),
			wantBatch: 20 * time.Minute, wantTodo: 15 * time.Minute, wantD: 60 * time.Minute},
		{name: "explicit zeros stay zero", batch: minutes(0), todo: minutes(0), dedup: minutes(0)},
		{name: "invalid minutes fall back to the defaults", batch: minutes(0), todo: minutes(1441), dedup: minutes(-1),
			wantTodo: 10 * time.Minute, wantD: 30 * time.Minute},
		{name: "the batch reads the legacy setting's valid value", legacy: 0, batch: minutes(5000),
			wantTodo: 10 * time.Minute, wantD: 30 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := policyOf(tc.legacy, on, tc.batch, tc.todo, tc.dedup)
			want := policy{on: true, batchWait: tc.wantBatch, todoWait: tc.wantTodo, dedupWait: tc.wantD}
			if got != want {
				t.Fatalf("PolicyOf = %+v, want %+v", got, want)
			}
		})
	}
}

func TestSwitchOnIsOnlyAnExplicitTrue(t *testing.T) {
	if SwitchOn(nil) || SwitchOn(switchOf(false)) || !SwitchOn(switchOf(true)) {
		t.Fatal("only an explicit true turns the unified policy on")
	}
}

func TestBatchViewMinutes(t *testing.T) {
	view := func(p policy, legacy int) int { return BatchViewMinutes(p.on, p.batchWait, legacy) }
	if got := view(policyOf(0, switchOf(true), nil, nil, nil), 0); got != 10 {
		t.Fatalf("enabled with no saved batch shows %d, want its 10-minute default", got)
	}
	if got := view(policyOf(45, nil, minutes(45), nil, nil), 45); got != 45 {
		t.Fatalf("legacy batch shows %d, want the saved 45", got)
	}
	if got := view(policyOf(45, switchOf(false), minutes(45), nil, nil), 45); got != 45 {
		t.Fatalf("switched off shows %d, want the saved 45", got)
	}
	if got := view(policy{}, 0); got != 0 {
		t.Fatalf("off with a saved zero shows %d, want 0", got)
	}
}

func TestSavedMinutesFallBackToTheirDefaults(t *testing.T) {
	for _, tc := range []struct {
		name        string
		v           *int
		todo, dedup int
	}{
		{name: "unset", todo: 10, dedup: 30},
		{name: "zero", v: minutes(0), todo: 0, dedup: 0},
		{name: "the most", v: minutes(1440), todo: 1440, dedup: 1440},
		{name: "too many", v: minutes(1441), todo: 10, dedup: 30},
		{name: "negative", v: minutes(-5), todo: 10, dedup: 30},
	} {
		if got := TodoIntervalMinutes(tc.v); got != tc.todo {
			t.Errorf("%s: TodoIntervalMinutes = %d, want %d", tc.name, got, tc.todo)
		}
		if got := DedupWindowMinutes(tc.v); got != tc.dedup {
			t.Errorf("%s: DedupWindowMinutes = %d, want %d", tc.name, got, tc.dedup)
		}
	}
}

func TestValidMinutes(t *testing.T) {
	for _, v := range []*int{nil, minutes(0), minutes(1), minutes(1440)} {
		if !ValidMinutes(v) {
			t.Errorf("ValidMinutes(%v) = false, want true", v)
		}
	}
	for _, v := range []int{-1, 1441} {
		if ValidMinutes(minutes(v)) {
			t.Errorf("ValidMinutes(%d) = true, want false", v)
		}
	}
}

func TestDigestHighPriorityReadsOnlyTheSavedVocabulary(t *testing.T) {
	for _, p := range []string{"high", " High ", "URGENT", "p0", "P0"} {
		if !digestHighPriority(p) {
			t.Errorf("%q is not P0", p)
		}
	}
	for _, p := range []string{"", "normal", "low", "p1", "high priority"} {
		if digestHighPriority(p) {
			t.Errorf("%q became P0", p)
		}
	}
}
