package stallpolicy

import (
	"strings"
	"testing"
	"time"
)

func fixedNow() time.Time { return time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC) }

func TestAutoDueSpanBounds(t *testing.T) {
	for _, tc := range []struct {
		expect int
		want   time.Duration
	}{
		{0, AutoDueMin}, {30, AutoDueMin}, {180, 6 * time.Hour},
		{24 * 60, AutoDueMax}, {48 * 60, AutoDueMax}, {DefaultEstimateMinutes, 2 * time.Hour},
	} {
		if got := AutoDueSpan(tc.expect); got != tc.want {
			t.Fatalf("AutoDueSpan(%d)=%s want %s", tc.expect, got, tc.want)
		}
	}
}

func TestParseDeclaration(t *testing.T) {
	now := fixedNow()
	if got, ok := ParseDeclaration(now.Add(40*time.Minute).Format(time.RFC3339), now); !ok || !got.Equal(now.Add(40*time.Minute)) {
		t.Fatalf("valid declaration: %v %v", got, ok)
	}
	for _, bad := range []string{"", "  ", "nope", now.Add(-time.Minute).Format(time.RFC3339)} {
		if _, ok := ParseDeclaration(bad, now); ok {
			t.Fatalf("ParseDeclaration(%q) accepted", bad)
		}
	}
}

func TestRenewCumulativeCap(t *testing.T) {
	t0 := fixedNow()
	cur := Quiet{}
	at := t0
	for i := 0; i < 5; i++ {
		cur = Renew(cur, at.Add(10*time.Hour), at)
		at = at.Add(110 * time.Minute)
	}
	if total := cur.Until().Sub(t0); total > CumulativeMax+time.Minute {
		t.Fatalf("renewals silent for %s, cap %s", total, CumulativeMax)
	}
	if !cur.Since().Equal(t0) {
		t.Fatalf("Since = %s want first declaration %s", cur.Since(), t0)
	}
}

func TestRenewSingleCap(t *testing.T) {
	now := fixedNow()
	q := Renew(Quiet{}, now.Add(72*time.Hour), now)
	if q.Until().Sub(now) > SingleMax+time.Minute {
		t.Fatalf("single declaration %s exceeds %s", q.Until().Sub(now), SingleMax)
	}
}

func TestActive(t *testing.T) {
	now := fixedNow()
	future := now.Add(time.Hour)
	if !Active(&future, now) {
		t.Fatal("future window should be active")
	}
	past := now.Add(-time.Minute)
	if Active(&past, now) || Active(nil, now) {
		t.Fatal("expired/nil window must not be active")
	}
}

// TestQuietWindowInsideAndAfter pins the suppression boundary: inside the
// declared window the working-Agent stall gate is held; once it ends the gate
// releases and the signal is reported again.
func TestQuietWindowInsideAndAfter(t *testing.T) {
	now := fixedNow()
	q := Renew(Quiet{}, now.Add(2*time.Hour), now)
	until := q.Until()
	inside := now.Add(time.Hour)
	if !Active(&until, inside) {
		t.Fatal("quiet window must hold the stall signal inside the declaration")
	}
	after := until.Add(time.Second)
	if Active(&until, after) {
		t.Fatal("quiet window must release the stall signal after it ends")
	}
}

func TestNewestRecordWins(t *testing.T) {
	now := fixedNow()
	due := now.Add(-2 * time.Hour)
	ds := due.Format(time.RFC3339)
	plans := []PlanRecord{
		NewPlanRecord("t", SourceAuto, ds, now.Add(-6*time.Hour)),
		NewPlanRecord("t", SourceExplicit, ds, now.Add(-2*time.Minute)),
	}
	if IsHubDerived(ds, plans, "t") {
		t.Fatal("newest explicit record must make the deadline committed, not derived")
	}
	if !IsHubDerived(ds, plans[:1], "t") {
		t.Fatal("auto record should be derived")
	}
}

func TestEffectiveCurrentDue(t *testing.T) {
	now := fixedNow()
	oldDue := now.Add(-2 * time.Hour).Truncate(time.Minute)
	ds := oldDue.Format(time.RFC3339)
	newLink := now.Add(-time.Minute).Truncate(time.Minute)
	ri := NewRoundInput().AddAgent(NewAgentLink(newLink, true))

	got := EffectiveCurrentDue(oldDue, ds, NewCurrentTask("t", SourceExplicit, ds), ri, 30)
	if !got.Equal(oldDue) {
		t.Fatalf("explicit deadline moved to %s", got)
	}
	got = EffectiveCurrentDue(oldDue, ds, NewCurrentTask("t", SourceAuto, ds), ri, 30)
	if !got.After(now) {
		t.Fatalf("auto deadline not reset to future: %s", got)
	}
	other := now.Add(-30 * time.Minute)
	got = EffectiveCurrentDue(other, other.Format(time.RFC3339), NewCurrentTask("t", SourceAuto, ds), ri, 30)
	if !got.Equal(other) {
		t.Fatalf("moved deadline altered to %s", got)
	}
}

func TestResumeRoundResetsDue(t *testing.T) {
	now := fixedNow()
	oldDue := now.Add(-2 * time.Hour).Truncate(time.Minute)
	ds := oldDue.Format(time.RFC3339)
	// A resume stamps a new round anchor well after the first-round deadline.
	resumed := now.Add(-time.Minute).Truncate(time.Minute)
	ri := NewRoundInput().WithResumed(&resumed)

	reset, ok := ResetDue(ri, 120) // 2 * 120m = 4h span
	if !ok || !reset.Equal(resumed.Add(4*time.Hour)) {
		t.Fatalf("resume reset = %v ok=%v, want %s", reset, ok, resumed.Add(4*time.Hour))
	}
	got := EffectiveCurrentDue(oldDue, ds, NewCurrentTask("t", SourceAuto, ds), ri, 120)
	if !got.After(now) {
		t.Fatalf("resumed auto deadline not moved to a future point: %s", got)
	}
	// An explicit current commitment survives the resume reset.
	if got := EffectiveCurrentDue(oldDue, ds, NewCurrentTask("t", SourceExplicit, ds), ri, 120); !got.Equal(oldDue) {
		t.Fatalf("explicit deadline moved on resume to %s", got)
	}
}

func TestClearThenRedeclareKeepsCumulativeAnchor(t *testing.T) {
	t0 := fixedNow()
	first := Renew(Quiet{}, t0.Add(2*time.Hour), t0)
	if !first.Since().Equal(t0) {
		t.Fatalf("first since = %s want %s", first.Since(), t0)
	}
	// An explicit empty declaration ends Until early; the root keeps Since (R2-2).
	cleared := NewQuiet(time.Time{}, first.Since())
	// Redeclaring 110 minutes later must still be capped from the original anchor.
	at := t0.Add(110 * time.Minute)
	again := Renew(cleared, at.Add(10*time.Hour), at)
	if total := again.Until().Sub(t0); total > CumulativeMax+time.Minute {
		t.Fatalf("clear-then-redeclare bought silence until +%s, cap %s (since restarted at %s)", total, CumulativeMax, again.Since())
	}
	if !again.Since().Equal(t0) {
		t.Fatalf("since was reset to %s, want first declaration %s", again.Since(), t0)
	}
}

func TestApplyReportStaleIgnored(t *testing.T) {
	now := fixedNow()
	r := ApplyReport(NewReportInput(true, now.Add(-time.Minute).Format(time.RFC3339), now, Quiet{}))
	if r.Apply() {
		t.Fatal("expired declaration must be ignored")
	}
	r = ApplyReport(NewReportInput(true, "  ", now, Quiet{}))
	if !r.Apply() || !r.Clear() {
		t.Fatal("empty declaration must clear")
	}
	r = ApplyReport(NewReportInput(false, "", now, Quiet{}))
	if r.Apply() {
		t.Fatal("absent field must not apply")
	}
}

func TestOverdueStuck(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	due := now.Add(-10 * time.Minute)
	cases := []struct {
		name string
		in   OverdueInput
		want bool
	}{
		{"open past deadline", NewOverdueInput(due, now, "", false, false, false, false, time.Time{}, time.Hour, 24*time.Hour), true},
		{"rework", NewOverdueInput(due, now, "rework", false, false, false, false, time.Time{}, time.Hour, 24*time.Hour), true},
		{"future", NewOverdueInput(now.Add(time.Minute), now, "", false, false, false, false, time.Time{}, time.Hour, 24*time.Hour), false},
		{"parked", NewOverdueInput(due, now, "parked", false, false, false, false, time.Time{}, time.Hour, 24*time.Hour), false},
		{"needs user", NewOverdueInput(due, now, "needs_user", false, false, false, false, time.Time{}, time.Hour, 24*time.Hour), false},
		{"waits", NewOverdueInput(due, now, "", false, false, true, false, time.Time{}, time.Hour, 24*time.Hour), false},
		{"starting", NewOverdueInput(due, now, "", false, false, false, true, time.Time{}, time.Hour, 24*time.Hour), false},
		{"done", NewOverdueInput(due, now, "", false, true, false, false, time.Time{}, time.Hour, 24*time.Hour), false},
		{"cancelled", NewOverdueInput(due, now, "", true, false, false, false, time.Time{}, time.Hour, 24*time.Hour), false},
		{"handled recently", NewOverdueInput(due, now, "", false, false, false, false, now.Add(-5*time.Minute), time.Hour, 24*time.Hour), false},
		{"handled long ago", NewOverdueInput(now.Add(-3*time.Hour), now, "", false, false, false, false, now.Add(-61*time.Minute), time.Hour, 24*time.Hour), true},
		{"days past untouched", NewOverdueInput(now.Add(-25*time.Hour), now, "", false, false, false, false, time.Time{}, time.Hour, 24*time.Hour), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, ok := OverdueStuck(tc.in)
			if ok != tc.want || ok && c.Cause() != CauseOverdue || ok && !strings.HasPrefix(c.Key(), CauseOverdue+"@") {
				t.Fatalf("overdue=%v %+v want %v", ok, c, tc.want)
			}
		})
	}
}

func TestOwnerDueCommitTable(t *testing.T) {
	for _, tc := range []struct {
		name             string
		set, auto        bool
		stored           string
		wantSrc, wantDue string
		wantCommit       bool
	}{
		{"moment", true, false, "2026-12-17T10:00:00Z", SourceExplicit, "2026-12-17T10:00:00Z", true},
		{"day", true, false, "2026-12-24", SourceExplicit, "2026-12-24", true},
		{"clear", true, false, "", SourceExplicit, "", true},
		{"hub auto", true, true, "2026-12-17T10:00:00Z", "", "", false},
		{"non-due edit", false, false, "2026-12-17T10:00:00Z", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src, due, commit := OwnerDueCommit(tc.set, tc.auto, tc.stored)
			if commit != tc.wantCommit || src != tc.wantSrc || due != tc.wantDue {
				t.Fatalf("OwnerDueCommit()=(%q,%q,%v) want (%q,%q,%v)", src, due, commit, tc.wantSrc, tc.wantDue, tc.wantCommit)
			}
		})
	}
}

func TestNormalizeDuePureTable(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	parse := func(v string, _ time.Time, _ *time.Location) (time.Time, bool, error) {
		if v == "2026-06-03" {
			return time.Date(2026, 6, 3, 0, 0, 0, 0, time.UTC), true, nil
		}
		at, err := time.Parse(time.RFC3339, v)
		return at, false, err
	}
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"2026-06-03", "2026-06-03"},
		{"2026-06-01T18:30:00Z", "2026-06-01T18:30:00Z"},
		{"2026-06-02T09:00:00+02:00", "2026-06-02T07:00:00Z"},
	} {
		got, err := NormalizeDue(tc.in, now, time.UTC, parse, "2006-01-02")
		if err != nil || got != tc.want {
			t.Fatalf("NormalizeDue(%q)=%q,%v want %q", tc.in, got, err, tc.want)
		}
	}
	if _, err := NormalizeDue("2026-05-31T09:00:00Z", now, time.UTC, parse, "2006-01-02"); err == nil {
		t.Fatal("past due accepted")
	}
}
