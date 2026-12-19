package extmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/cronrule"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// scheduleTestLocations are the two zones the planner table runs under: Asia/Shanghai has no DST,
// America/New_York exercises the spring-forward gap and the repeated fall-back hour.
var (
	scheduleShanghai = scheduleMustLocation("Asia/Shanghai")
	scheduleNewYork  = scheduleMustLocation("America/New_York")
)

func scheduleMustLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

// fakeScheduleRunID is the deterministic id generator the planner tests inject.
func fakeScheduleRunID(due time.Time) string {
	return "fake-" + due.UTC().Format(scheduleRunIDLayout)
}

func scheduleMustCron(t *testing.T, expr string) cronrule.Rule {
	t.Helper()
	// The extension schedule floor is 5 minutes (design 6.1, the same as the assistant's minEvery); the manifest
	// slice exposes it as extension.ScheduleMinMinutes once that point lands.
	r, err := cronrule.Parse(expr, 5)
	if err != nil {
		t.Fatalf("parse cron %q: %v", expr, err)
	}
	return r
}

func scheduleDecodeRecord(t *testing.T, raw json.RawMessage) extwire.ExtensionScheduleRun {
	t.Helper()
	var rec extwire.ExtensionScheduleRun
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatalf("decode stored record %s: %v", string(raw), err)
	}
	return rec
}

func scheduleRecordKeys(t *testing.T, raw json.RawMessage) map[string]json.RawMessage {
	t.Helper()
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		t.Fatalf("decode record keys: %v", err)
	}
	return keys
}

func scheduleAssertNoStatusText(t *testing.T, raw json.RawMessage) {
	t.Helper()
	if _, ok := scheduleRecordKeys(t, raw)["status_text"]; ok {
		t.Fatalf("stored record must not carry status_text: %s", string(raw))
	}
}

func TestScheduleTriggerCanonicalAndFirst(t *testing.T) {
	base := time.Date(2026, 12, 4, 1, 0, 0, 0, time.UTC)

	interval := scheduleTrigger{every: 30}
	if got, want := interval.canonical(), "every:30"; got != want {
		t.Fatalf("canonical interval = %q, want %q", got, want)
	}
	if got, want := interval.first(base, scheduleShanghai), base.Add(30*time.Minute); !got.Equal(want) {
		t.Fatalf("first interval = %v, want %v", got, want)
	}

	cron := scheduleTrigger{cron: scheduleMustCron(t, "0 7 * * 1-5"), isCron: true}
	if got, want := cron.canonical(), "cron:0 7 * * 1-5"; got != want {
		t.Fatalf("canonical cron = %q, want %q", got, want)
	}
	// durable is not part of the identity.
	durableCron := cron
	durableCron.durable = true
	if got := durableCron.canonical(); got != cron.canonical() {
		t.Fatalf("durable changed canonical: %q vs %q", got, cron.canonical())
	}

	// 09:00 daily in each zone, from an evening before.
	daily9 := scheduleTrigger{cron: scheduleMustCron(t, "0 9 * * *"), isCron: true}
	shAfter := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC) // 18:00 Shanghai
	if got, want := daily9.first(shAfter, scheduleShanghai), time.Date(2026, 12, 4, 1, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("first cron Shanghai = %v, want %v", got, want)
	}
	nyAfter := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC) // 07:00 New York (EST)
	if got, want := daily9.first(nyAfter, scheduleNewYork), time.Date(2026, 12, 4, 14, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("first cron New York = %v, want %v", got, want)
	}
}

func TestScheduleTriggerFollowingInterval(t *testing.T) {
	due := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	trig := scheduleTrigger{every: 30}
	step := 30 * time.Minute

	cases := []struct {
		name string
		now  time.Time
		want time.Time
	}{
		{"on_time_next", due.Add(time.Minute), due.Add(step)},
		{"five_periods_downtime", due.Add(5 * step), due.Add(6 * step)},
		{"five_periods_plus_a_second", due.Add(5*step + time.Second), due.Add(6 * step)},
		{"just_before_sixth", due.Add(6*step - time.Second), due.Add(6 * step)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := trig.following(due, tc.now, scheduleShanghai)
			if !got.Equal(tc.want) {
				t.Fatalf("following(%v, %v) = %v, want %v", due, tc.now, got, tc.want)
			}
			if got.Sub(due)%step != 0 {
				t.Fatalf("cadence grid broken: %v - %v is not a multiple of %v", got, due, step)
			}
		})
	}
}

func TestSchedulePlanClaimIntervalCollapsesDowntime(t *testing.T) {
	due := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	now := due.Add(5 * 30 * time.Minute) // five periods missed while the manager was away
	trig := scheduleTrigger{every: 30}
	decide := planClaim(trig, scheduleShanghai, fakeScheduleRunID)

	row := db.ExtensionScheduleRow{NextDue: due}
	claim, ok := decide(now, row)
	if !ok {
		t.Fatal("claim must be accepted for a due interval occurrence")
	}
	if !claim.Dispatch {
		t.Fatal("expected one dispatch collapsing the missed periods")
	}
	if claim.RunID != fakeScheduleRunID(due) {
		t.Fatalf("RunID = %q, want %q", claim.RunID, fakeScheduleRunID(due))
	}
	if !claim.RunDue.Equal(due) {
		t.Fatalf("RunDue = %v, want the original due %v (late runs keep their due)", claim.RunDue, due)
	}
	if claim.Attempt != 1 {
		t.Fatalf("Attempt = %d, want 1", claim.Attempt)
	}
	wantNext := due.Add(6 * 30 * time.Minute)
	if !claim.NextDue.Equal(wantNext) {
		t.Fatalf("NextDue = %v, want cadence-aligned %v", claim.NextDue, wantNext)
	}
	if len(claim.Closed) != 0 {
		t.Fatalf("no closed records expected for a fresh occurrence, got %d", len(claim.Closed))
	}
}

func TestSchedulePlanClaimCronCatchUp(t *testing.T) {
	rule := scheduleMustCron(t, "0 9 * * *")
	trig := scheduleTrigger{cron: rule, isCron: true}

	zones := []struct {
		name string
		loc  *time.Location
		due  time.Time // 09:00 local on 2026-12-04
	}{
		{"Asia_Shanghai", scheduleShanghai, time.Date(2026, 12, 4, 9, 0, 0, 0, scheduleShanghai)},
		{"America_New_York", scheduleNewYork, time.Date(2026, 12, 4, 9, 0, 0, 0, scheduleNewYork)},
	}

	for _, z := range zones {
		t.Run(z.name+"_within_29_minutes_runs", func(t *testing.T) {
			now := z.due.Add(29 * time.Minute)
			decide := planClaim(trig, z.loc, fakeScheduleRunID)
			claim, ok := decide(now, db.ExtensionScheduleRow{NextDue: z.due})
			if !ok || !claim.Dispatch {
				t.Fatalf("expected dispatch within catch-up, ok=%v dispatch=%v", ok, claim.Dispatch)
			}
			if !claim.RunDue.Equal(z.due) || claim.Attempt != 1 {
				t.Fatalf("dispatch due=%v attempt=%d, want due=%v attempt 1", claim.RunDue, claim.Attempt, z.due)
			}
			if want := rule.Next(now, z.loc); !claim.NextDue.Equal(want) {
				t.Fatalf("NextDue = %v, want next match %v", claim.NextDue, want)
			}
		})

		t.Run(z.name+"_exactly_30_minutes_runs", func(t *testing.T) {
			now := z.due.Add(scheduleCatchUp)
			claim, ok := planClaim(trig, z.loc, fakeScheduleRunID)(now, db.ExtensionScheduleRow{NextDue: z.due})
			if !ok || !claim.Dispatch {
				t.Fatalf("the catch-up boundary is strict: exactly 30m must still dispatch, ok=%v dispatch=%v", ok, claim.Dispatch)
			}
		})

		t.Run(z.name+"_31_minutes_late_skipped_missed", func(t *testing.T) {
			now := z.due.Add(31 * time.Minute)
			claim, ok := planClaim(trig, z.loc, fakeScheduleRunID)(now, db.ExtensionScheduleRow{NextDue: z.due})
			if !ok {
				t.Fatal("a skip decision is still a written claim")
			}
			if claim.Dispatch || claim.RunID != "" {
				t.Fatalf("missed cron must not dispatch: dispatch=%v runID=%q", claim.Dispatch, claim.RunID)
			}
			if len(claim.Closed) != 1 {
				t.Fatalf("want one missed record, got %d", len(claim.Closed))
			}
			rec := scheduleDecodeRecord(t, claim.Closed[0])
			if rec.Status != extwire.ExtensionScheduleRunStatusSkipped ||
				rec.SkipReason != extwire.ExtensionScheduleSkipReasonMissed {
				t.Fatalf("record = status %q skip %q, want skipped/missed", rec.Status, rec.SkipReason)
			}
			if !rec.Due.Equal(z.due) || rec.Attempt != 1 {
				t.Fatalf("missed record due=%v attempt=%d, want %v attempt 1", rec.Due, rec.Attempt, z.due)
			}
			if rec.Run != extwire.ExtensionScheduleRunID(fakeScheduleRunID(z.due)) {
				t.Fatalf("missed record run = %q, want minted id %q", rec.Run, fakeScheduleRunID(z.due))
			}
			scheduleAssertNoStatusText(t, claim.Closed[0])
			if want := rule.Next(now, z.loc); !claim.NextDue.Equal(want) {
				t.Fatalf("NextDue = %v, want cron.Next(now) = %v", claim.NextDue, want)
			}
		})
	}
}

func TestSchedulePlanClaimCronDST(t *testing.T) {
	// Spring forward in America/New_York on 2026-03-08: the wall time 02:30 does not exist (clocks jump
	// 02:00 EST -> 03:00 EDT). cronrule shifts the match to 03:30 EDT = 07:30 UTC, exactly once.
	spring := scheduleTrigger{cron: scheduleMustCron(t, "30 2 * * *"), isCron: true}
	springDue := time.Date(2026, 3, 8, 7, 30, 0, 0, time.UTC)
	springNow := springDue.Add(2 * time.Minute)
	claim, ok := planClaim(spring, scheduleNewYork, fakeScheduleRunID)(springNow, db.ExtensionScheduleRow{NextDue: springDue})
	if !ok || !claim.Dispatch {
		t.Fatalf("spring-forward occurrence must run once: ok=%v dispatch=%v", ok, claim.Dispatch)
	}
	if !claim.RunDue.Equal(springDue) {
		t.Fatalf("spring RunDue = %v, want shifted instant %v", claim.RunDue, springDue)
	}
	wantSpringNext := time.Date(2026, 3, 9, 6, 30, 0, 0, time.UTC) // 02:30 EDT next day
	if !claim.NextDue.Equal(wantSpringNext) {
		t.Fatalf("spring NextDue = %v, want %v", claim.NextDue, wantSpringNext)
	}
	if got := spring.following(springDue, springNow, scheduleNewYork); !got.Equal(wantSpringNext) {
		t.Fatalf("spring following = %v, want %v", got, wantSpringNext)
	}

	// Fall back on 2026-11-01: the wall hour 01:00-02:00 repeats. The 01:30 match is the first pass
	// (05:30 UTC, EDT); the repeated second pass (06:30 UTC) must not become a second occurrence.
	fall := scheduleTrigger{cron: scheduleMustCron(t, "30 1 * * *"), isCron: true}
	fallDue := time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC)
	fallNow := fallDue.Add(10 * time.Minute)
	claim, ok = planClaim(fall, scheduleNewYork, fakeScheduleRunID)(fallNow, db.ExtensionScheduleRow{NextDue: fallDue})
	if !ok || !claim.Dispatch {
		t.Fatalf("fall-back occurrence must run once: ok=%v dispatch=%v", ok, claim.Dispatch)
	}
	if !claim.RunDue.Equal(fallDue) {
		t.Fatalf("fall RunDue = %v, want first pass %v", claim.RunDue, fallDue)
	}
	wantFallNext := time.Date(2026, 11, 2, 6, 30, 0, 0, time.UTC) // 01:30 EST next day
	repeatedPass := time.Date(2026, 11, 1, 6, 30, 0, 0, time.UTC)
	if claim.NextDue.Equal(repeatedPass) {
		t.Fatalf("fall-back scheduled the repeated second pass %v as the next occurrence", claim.NextDue)
	}
	if !claim.NextDue.Equal(wantFallNext) {
		t.Fatalf("fall NextDue = %v, want next day %v", claim.NextDue, wantFallNext)
	}

	// Asia/Shanghai has no DST: the same spring date keeps the ordinary 02:30 CST match (18:30 UTC previous day).
	shSpringAfter := time.Date(2026, 3, 7, 12, 0, 0, 0, time.UTC)
	if got := spring.cron.Next(shSpringAfter, scheduleShanghai); !got.Equal(time.Date(2026, 3, 7, 18, 30, 0, 0, time.UTC)) {
		t.Fatalf("Shanghai spring-date match = %v, want 2026-03-07T18:30Z", got)
	}
}

func TestSchedulePlanClaimCrashedNonDurable(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	trig := scheduleTrigger{every: 30} // non-durable

	// The crash is discovered late (the manager was down past the next slot): the same claim records the
	// interrupted old occurrence AND dispatches the due next occurrence once, with a fresh run id.
	row := db.ExtensionScheduleRow{
		RunID:      "old-non-durable-run",
		RunDue:     t0,
		Attempt:    1,
		LeaseToken: "expired-lease",
		StartedAt:  t0.Add(2 * time.Second),
		NextDue:    t0.Add(30 * time.Minute),
	}
	now := t0.Add(35 * time.Minute)
	claim, ok := planClaim(trig, scheduleShanghai, fakeScheduleRunID)(now, row)
	if !ok {
		t.Fatal("crash claim must be accepted")
	}
	if !claim.Dispatch {
		t.Fatal("the due next occurrence must be dispatched in the same claim")
	}
	if claim.RunID != fakeScheduleRunID(t0.Add(30*time.Minute)) {
		t.Fatalf("new RunID = %q, want a fresh id for the next occurrence", claim.RunID)
	}
	if claim.RunID == row.RunID {
		t.Fatal("a non-durable crashed occurrence must not be redispatched with its old run id")
	}
	if !claim.RunDue.Equal(t0.Add(30*time.Minute)) || claim.Attempt != 1 {
		t.Fatalf("next dispatch due=%v attempt=%d, want %v attempt 1", claim.RunDue, claim.Attempt, t0.Add(30*time.Minute))
	}
	if !claim.NextDue.Equal(t0.Add(60 * time.Minute)) {
		t.Fatalf("NextDue = %v, want %v", claim.NextDue, t0.Add(60*time.Minute))
	}
	if len(claim.Closed) != 1 {
		t.Fatalf("want the interrupted record plus no other closed records, got %d", len(claim.Closed))
	}
	rec := scheduleDecodeRecord(t, claim.Closed[0])
	if rec.Run != "old-non-durable-run" || rec.Status != extwire.ExtensionScheduleRunStatusInterrupted || rec.Attempt != 1 {
		t.Fatalf("crash record = run %q status %q attempt %d", rec.Run, rec.Status, rec.Attempt)
	}
	if rec.StartDelayMs == nil || *rec.StartDelayMs != 2000 {
		t.Fatalf("start_delay_ms = %v, want 2000", rec.StartDelayMs)
	}
	// A crash record must not turn the outage length into an execution duration: the discovery
	// clock is not the run's finish time. The record keeps the stamped start and start delay but
	// omits finished/duration_ms, so a multi-week outage cannot emit the 2,160,000,000 ms value
	// that overflows the Android generated 32-bit `durationMs: Int?` field. The Swift `Int?` field
	// is 64-bit on every supported Apple target and its `try?` decoder would only null the field,
	// not fail the response; the demonstrated decode failure is Android's 32-bit width.
	if rec.DurationMs != nil {
		t.Fatalf("crash record duration_ms = %d, want omitted", *rec.DurationMs)
	}
	crashKeys := scheduleRecordKeys(t, claim.Closed[0])
	for _, absent := range []string{"duration_ms", "finished"} {
		if _, ok := crashKeys[absent]; ok {
			t.Fatalf("crash record must omit %s because the end is unknowable: %s", absent, string(claim.Closed[0]))
		}
	}
	scheduleAssertNoStatusText(t, claim.Closed[0])

	// The timely crash (next slot still in the future) is a write-only close: the interrupted record is written
	// and the cadence pointer is kept; the next occurrence is claimed on a later tick.
	timely := db.ExtensionScheduleRow{
		RunID: "old-timely-run", RunDue: t0, Attempt: 1, LeaseToken: "expired-lease-2",
		StartedAt: t0, NextDue: t0.Add(30 * time.Minute),
	}
	claim, ok = planClaim(trig, scheduleShanghai, fakeScheduleRunID)(t0.Add(4*time.Minute), timely)
	if !ok || claim.Dispatch || claim.RunID != "" {
		t.Fatalf("timely non-durable crash must close without dispatch: ok=%v dispatch=%v run=%q", ok, claim.Dispatch, claim.RunID)
	}
	if len(claim.Closed) != 1 {
		t.Fatalf("want one interrupted record, got %d", len(claim.Closed))
	}
	if rec := scheduleDecodeRecord(t, claim.Closed[0]); rec.Status != extwire.ExtensionScheduleRunStatusInterrupted {
		t.Fatalf("record status = %q, want interrupted", rec.Status)
	}
	if !claim.NextDue.Equal(t0.Add(30 * time.Minute)) {
		t.Fatalf("close NextDue = %v, want the cadence successor %v", claim.NextDue, t0.Add(30*time.Minute))
	}
}

func TestSchedulePlanClaimCrashedDurableRetry(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	trig := scheduleTrigger{every: 10, durable: true}
	now := t0.Add(3 * time.Minute)

	cases := []struct {
		name         string
		attempt      int
		wantDispatch bool
		wantAttempt  int
	}{
		{"attempt_1_retries_as_2", 1, true, 2},
		{"attempt_2_retries_as_3", 2, true, 3},
		{"attempt_3_is_the_last", 3, false, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			row := db.ExtensionScheduleRow{
				RunID: "durable-run", RunDue: t0, Attempt: tc.attempt,
				LeaseToken: "expired-lease", StartedAt: t0, NextDue: t0.Add(time.Hour),
			}
			claim, ok := planClaim(trig, scheduleShanghai, fakeScheduleRunID)(now, row)
			if !ok {
				t.Fatal("crash claim must be accepted")
			}
			if claim.Dispatch != tc.wantDispatch {
				t.Fatalf("Dispatch = %v, want %v", claim.Dispatch, tc.wantDispatch)
			}
			if len(claim.Closed) != 1 {
				t.Fatalf("want one interrupted record for the crashed attempt, got %d", len(claim.Closed))
			}
			rec := scheduleDecodeRecord(t, claim.Closed[0])
			if rec.Status != extwire.ExtensionScheduleRunStatusInterrupted || rec.Attempt != tc.attempt {
				t.Fatalf("closed record status=%q attempt=%d, want interrupted attempt %d", rec.Status, rec.Attempt, tc.attempt)
			}
			if tc.wantDispatch {
				if claim.RunID != "durable-run" {
					t.Fatalf("durable retry must keep the same run id, got %q", claim.RunID)
				}
				if claim.Attempt != tc.wantAttempt {
					t.Fatalf("retry Attempt = %d, want %d", claim.Attempt, tc.wantAttempt)
				}
				if !claim.RunDue.Equal(t0) {
					t.Fatalf("retry RunDue = %v, want the original %v", claim.RunDue, t0)
				}
				if !claim.NextDue.Equal(t0.Add(10 * time.Minute)) {
					t.Fatalf("retry NextDue = %v, want cadence successor %v", claim.NextDue, t0.Add(10*time.Minute))
				}
			} else {
				// The third attempt is never dispatched a fourth time; the occurrence closes.
				if claim.RunID != "" || claim.Attempt != 0 {
					t.Fatalf("exhausted occurrence must close with empty run: run=%q attempt=%d", claim.RunID, claim.Attempt)
				}
			}
		})
	}

	// A durable CRON crash in New York retries the same id with the cron cadence pointer.
	cronTrig := scheduleTrigger{cron: scheduleMustCron(t, "0 9 * * *"), isCron: true, durable: true}
	dueNY := time.Date(2026, 12, 4, 14, 0, 0, 0, time.UTC) // 09:00 EST
	row := db.ExtensionScheduleRow{
		RunID: "durable-cron-run", RunDue: dueNY, Attempt: 1,
		LeaseToken: "lease", StartedAt: dueNY, NextDue: dueNY.Add(24 * time.Hour),
	}
	claim, ok := planClaim(cronTrig, scheduleNewYork, fakeScheduleRunID)(dueNY.Add(5*time.Minute), row)
	if !ok || !claim.Dispatch || claim.RunID != "durable-cron-run" || claim.Attempt != 2 {
		t.Fatalf("durable cron retry wrong: ok=%v claim=%+v", ok, claim)
	}
	wantNext := cronTrig.cron.Next(dueNY.Add(5*time.Minute), scheduleNewYork)
	if !claim.NextDue.Equal(wantNext) {
		t.Fatalf("cron retry NextDue = %v, want %v", claim.NextDue, wantNext)
	}
}

func TestSchedulePlanClaimScheduledRetry(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	trig := scheduleTrigger{every: 30, durable: true}

	// A finish-scheduled retry keeps the occurrence open with no lease and next_due in the future: not due yet.
	waiting := db.ExtensionScheduleRow{
		RunID: "retry-run", RunDue: now.Add(-2 * time.Minute), Attempt: 1,
		LeaseToken: "", NextDue: now.Add(30 * time.Second),
	}
	claim, ok := planClaim(trig, scheduleShanghai, fakeScheduleRunID)(now, waiting)
	if ok || claim.Dispatch || claim.RunID != "" {
		t.Fatalf("retry before next_due must return false/no claim: ok=%v claim=%+v", ok, claim)
	}

	// Once next_due arrives, the same occurrence is dispatched with the same run id and attempt 2.
	due := waiting
	due.NextDue = now.Add(-time.Second)
	claim, ok = planClaim(trig, scheduleShanghai, fakeScheduleRunID)(now, due)
	if !ok || !claim.Dispatch {
		t.Fatalf("due retry must dispatch: ok=%v dispatch=%v", ok, claim.Dispatch)
	}
	if claim.RunID != "retry-run" || claim.Attempt != 2 {
		t.Fatalf("retry dispatch run=%q attempt=%d, want retry-run attempt 2", claim.RunID, claim.Attempt)
	}
	if len(claim.Closed) != 0 {
		t.Fatalf("a scheduled retry has no new closed record, got %d", len(claim.Closed))
	}
}

// TestSchedulePlanClaimDurableTurnedOffDuringPendingRetry covers the post-merge verifier finding
// for occurrence correctness across upgrades. A durable occurrence's attempt finished
// interrupted and FinishExtensionScheduleRun scheduled its 30 s retry: the row stays open with
// no lease and next_due set to the retry stamp. An extension upgrade then declares durable=false;
// durable is deliberately absent from canonical() and upgrades preserve installed_at, so the
// same row reaches the retry due time under the new trigger. The planner must close the old
// occurrence with a write-only claim and derive the next pointer from the ORIGINAL RunDue on the
// cadence grid. Falling through to the fresh-occurrence branch instead treats the 30 s retry
// timestamp as a schedule slot: it mints a new run id at a non-schedule time and re-anchors the
// interval cadence.
func TestSchedulePlanClaimDurableTurnedOffDuringPendingRetry(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	// The retry stamp is planFinish's finish clock plus 30 s; it is deliberately off the
	// every-30-minute cadence grid.
	retryAt := t0.Add(2*time.Minute + 30*time.Second)
	now := retryAt // the retry's next_due has arrived

	row := db.ExtensionScheduleRow{
		RunID:      "pending-retry-run",
		RunDue:     t0,
		Attempt:    1,
		LeaseToken: "", // FinishExtensionScheduleRun released the lease while keeping the occurrence open
		NextDue:    retryAt,
	}

	claim, ok := planClaim(scheduleTrigger{every: 30}, scheduleShanghai, fakeScheduleRunID)(now, row)
	if !ok {
		t.Fatal("the due durable->false transition must produce a written claim")
	}
	if claim.Dispatch {
		t.Fatalf("durable=false must not dispatch a fresh occurrence at the retry stamp: %+v", claim)
	}
	if claim.RunID != "" || claim.Attempt != 0 || !claim.RunDue.IsZero() {
		t.Fatalf("the old occurrence must be closed and cleared: run=%q due=%v attempt=%d",
			claim.RunID, claim.RunDue, claim.Attempt)
	}
	// The last attempt's record was already prepended by FinishExtensionScheduleRun when the
	// retry was scheduled; the close claim writes no duplicate record.
	if len(claim.Closed) != 0 {
		t.Fatalf("the pending retry close needs no new closed record, got %d", len(claim.Closed))
	}
	wantNext := t0.Add(30 * time.Minute) // following(RunDue, now) keeps the original grid
	if !claim.NextDue.Equal(wantNext) {
		t.Fatalf("NextDue = %v, want the cadence successor of RunDue %v", claim.NextDue, wantNext)
	}
	if claim.NextDue.Equal(retryAt) {
		t.Fatalf("NextDue must not be the 30 s retry timestamp %v", retryAt)
	}
	// The buggy fall-through would have minted a fresh id and due from the retry timestamp.
	if claim.RunID == fakeScheduleRunID(retryAt) {
		t.Fatalf("a fresh run id minted from the retry stamp %q must not be used", fakeScheduleRunID(retryAt))
	}

	// While the retry stamp is still in the future the row is left untouched even after the
	// durable flag changed.
	waiting := row
	waiting.NextDue = now.Add(10 * time.Second)
	if claim, ok := planClaim(scheduleTrigger{every: 30}, scheduleShanghai, fakeScheduleRunID)(now, waiting); ok {
		t.Fatalf("a retry not yet due must return false, got claim %+v", claim)
	}

	// The same transition for a cron job advances to the next cron match after the original due,
	// not to the retry stamp and not to a fresh run at that stamp.
	cronDue := time.Date(2026, 12, 4, 9, 0, 0, 0, scheduleShanghai) // 09:00 Shanghai = 01:00 UTC
	cronRetry := cronDue.Add(45 * time.Second)
	cronRow := db.ExtensionScheduleRow{
		RunID: "cron-pending-retry", RunDue: cronDue, Attempt: 1,
		LeaseToken: "", NextDue: cronRetry,
	}
	cronTrig := scheduleTrigger{cron: scheduleMustCron(t, "0 9 * * *"), isCron: true}
	cronClaim, ok := planClaim(cronTrig, scheduleShanghai, fakeScheduleRunID)(cronRetry, cronRow)
	if !ok || cronClaim.Dispatch || cronClaim.RunID != "" {
		t.Fatalf("cron durable->false transition must close write-only: ok=%v claim=%+v", ok, cronClaim)
	}
	wantCronNext := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC) // next 09:00 Shanghai
	if !cronClaim.NextDue.Equal(wantCronNext) {
		t.Fatalf("cron NextDue = %v, want %v", cronClaim.NextDue, wantCronNext)
	}
}

// TestSchedulePlanClaimCrashLongOutageRecordIsWireSafe is the regression for the post-merge
// verifier finding on compatibility and data safety. A crashed run discovered 25 days after its
// start used to pass the discovery clock as `finished`, so duration_ms was
// 25*86400*1000 = 2,160,000,000 ms, above the Int32 maximum 2,147,483,647. The generated Android
// ExtensionScheduleRun.durationMs is `Int?` (Kotlin 32-bit Int), so a response carrying that
// number fails when that field is decoded; the int32-shaped struct below reproduces that exact
// overflow. The generated Swift durationMs is `Int?`, which is 64-bit on every supported Apple
// target, and the generated decoder uses `try?`, so the value decodes there and even an overflow
// would only null that one optional field rather than fail the response; the demonstrated decode
// failure is Android's 32-bit width. Crash records now omit the unknowable finish and duration.
func TestSchedulePlanClaimCrashLongOutageRecordIsWireSafe(t *testing.T) {
	started := time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC)
	now := started.Add(25 * 24 * time.Hour)
	outageMS := now.Sub(started).Milliseconds()
	if outageMS <= 1<<31-1 {
		t.Fatalf("test setup: outage %d ms must exceed the Int32 maximum", outageMS)
	}
	row := db.ExtensionScheduleRow{
		RunID:      "long-outage-run",
		RunDue:     started.Add(-2 * time.Second),
		Attempt:    1,
		LeaseToken: "expired-lease",
		StartedAt:  started,
		NextDue:    started.Add(30 * time.Minute),
	}
	claim, ok := planClaim(scheduleTrigger{every: 30}, scheduleShanghai, fakeScheduleRunID)(now, row)
	if !ok || len(claim.Closed) != 1 {
		t.Fatalf("a long-outage crash must write one closed record: ok=%v claim=%+v", ok, claim)
	}
	raw := claim.Closed[0]

	// Model the Android generated contract: duration_ms decodes into a nullable 32-bit Kotlin Int.
	var androidShape struct {
		DurationMs   *int32 `json:"duration_ms"`
		StartDelayMs *int64 `json:"start_delay_ms"`
	}
	if err := json.Unmarshal(raw, &androidShape); err != nil {
		t.Fatalf("crash record must decode with the Android Int? duration shape: %v\nrecord: %s", err, string(raw))
	}
	if androidShape.DurationMs != nil {
		t.Fatalf("duration_ms must be omitted for a crash record, decoded %d", *androidShape.DurationMs)
	}
	if androidShape.StartDelayMs == nil || *androidShape.StartDelayMs != 2000 {
		t.Fatalf("start_delay_ms = %v, want 2000", androidShape.StartDelayMs)
	}

	// Model the Swift generated contract on a supported 64-bit Apple target: durationMs is `Int?`.
	var swiftShape struct {
		DurationMs *int64 `json:"duration_ms"`
	}
	if err := json.Unmarshal(raw, &swiftShape); err != nil {
		t.Fatalf("crash record must decode with the Swift Int? duration shape: %v", err)
	}
	if swiftShape.DurationMs != nil {
		t.Fatalf("duration_ms must be omitted for a crash record under the Swift shape, decoded %d", *swiftShape.DurationMs)
	}

	// The pre-fix producer wrote the discovery-clock outage length as duration_ms. Pin the exact
	// cross-client width result: 2,160,000,000 overflows the Android 32-bit Int decode (the
	// demonstrated failure), while a 64-bit Int/Int64 reads it unchanged, as Swift does on every
	// supported Apple target and as the Go int64 start_delay_ms field does.
	legacy, err := json.Marshal(map[string]int64{"duration_ms": outageMS})
	if err != nil {
		t.Fatal(err)
	}
	var androidLegacy struct {
		DurationMs *int32 `json:"duration_ms"`
	}
	if err := json.Unmarshal(legacy, &androidLegacy); err == nil {
		t.Fatalf("legacy outage duration %d must fail the Android 32-bit Int decode, decoded %+v",
			outageMS, androidLegacy.DurationMs)
	}
	var swiftLegacy struct {
		DurationMs *int64 `json:"duration_ms"`
	}
	if err := json.Unmarshal(legacy, &swiftLegacy); err != nil {
		t.Fatalf("legacy outage duration %d must decode under a 64-bit Int: %v", outageMS, err)
	}
	if swiftLegacy.DurationMs == nil || *swiftLegacy.DurationMs != outageMS {
		t.Fatalf("64-bit duration = %v, want %d", swiftLegacy.DurationMs, outageMS)
	}

	// The canonical Go wire type decodes the same record with no duration and no finish stamp.
	rec := scheduleDecodeRecord(t, raw)
	if rec.DurationMs != nil {
		t.Fatalf("wire record duration_ms = %d, want omitted", *rec.DurationMs)
	}
	if !rec.Finished.IsZero() {
		t.Fatalf("crash record finished = %v, want omitted (zero)", rec.Finished)
	}
	scheduleAssertNoStatusText(t, raw)
}

func TestSchedulePlanClaimNotDue(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	trig := scheduleTrigger{every: 30}
	decide := planClaim(trig, scheduleShanghai, fakeScheduleRunID)

	// A paused-like row has next_due cleared (zero): nothing to plan.
	if claim, ok := decide(now, db.ExtensionScheduleRow{}); ok || claim.Dispatch {
		t.Fatalf("zero NextDue must return false, got ok=%v claim=%+v", ok, claim)
	}
	// A future next_due with no closed records is not due.
	future := db.ExtensionScheduleRow{NextDue: now.Add(time.Hour)}
	if claim, ok := decide(now, future); ok || claim.Dispatch {
		t.Fatalf("future NextDue must return false, got ok=%v claim=%+v", ok, claim)
	}
}

func TestSchedulePlanFinish(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	retryAt := now.Add(scheduleRetryAfter)

	cases := []struct {
		name     string
		trig     scheduleTrigger
		status   extwire.ExtensionScheduleRunStatus
		skip     extwire.ExtensionScheduleSkipReason
		attempt  int
		runnable bool
		want     time.Time
	}{
		{"ok_closes", scheduleTrigger{durable: true}, extwire.ExtensionScheduleRunStatusOk, "", 1, true, time.Time{}},
		{"failed_closes", scheduleTrigger{durable: true}, extwire.ExtensionScheduleRunStatusFailed, "", 1, true, time.Time{}},
		{"running_closes", scheduleTrigger{durable: true}, extwire.ExtensionScheduleRunStatusRunning, "", 1, true, time.Time{}},
		{"interrupted_attempt_1_retries", scheduleTrigger{durable: true}, extwire.ExtensionScheduleRunStatusInterrupted, "", 1, true, retryAt},
		{"interrupted_attempt_2_retries", scheduleTrigger{durable: true}, extwire.ExtensionScheduleRunStatusInterrupted, "", 2, true, retryAt},
		{"interrupted_attempt_3_closes", scheduleTrigger{durable: true}, extwire.ExtensionScheduleRunStatusInterrupted, "", 3, true, time.Time{}},
		{"skipped_missed_closes", scheduleTrigger{durable: true}, extwire.ExtensionScheduleRunStatusSkipped, extwire.ExtensionScheduleSkipReasonMissed, 1, true, time.Time{}},
		{"skipped_unavailable_retries", scheduleTrigger{durable: true}, extwire.ExtensionScheduleRunStatusSkipped, extwire.ExtensionScheduleSkipReasonUnavailable, 1, true, retryAt},
		{"skipped_unavailable_attempt_3_closes", scheduleTrigger{durable: true}, extwire.ExtensionScheduleRunStatusSkipped, extwire.ExtensionScheduleSkipReasonUnavailable, 3, true, time.Time{}},
		{"non_durable_interrupted_closes", scheduleTrigger{}, extwire.ExtensionScheduleRunStatusInterrupted, "", 1, true, time.Time{}},
		{"not_runnable_interrupted_closes", scheduleTrigger{durable: true}, extwire.ExtensionScheduleRunStatusInterrupted, "", 1, false, time.Time{}},
		{"not_runnable_unavailable_closes", scheduleTrigger{durable: true}, extwire.ExtensionScheduleRunStatusSkipped, extwire.ExtensionScheduleSkipReasonUnavailable, 1, false, time.Time{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := planFinish(tc.trig, tc.status, tc.skip, tc.attempt, tc.runnable, now)
			if !got.Equal(tc.want) {
				t.Fatalf("planFinish = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestScheduleOutcome(t *testing.T) {
	validCode := "a_b.c-1"
	cases := []struct {
		name       string
		err        error
		replaced   bool
		wantStatus extwire.ExtensionScheduleRunStatus
		wantSkip   extwire.ExtensionScheduleSkipReason
		wantCode   string
	}{
		{"nil_ok", nil, false, extwire.ExtensionScheduleRunStatusOk, "", ""},
		{"replaced_is_interrupted_even_without_error", nil, true, extwire.ExtensionScheduleRunStatusInterrupted, "", ""},
		{"not_running_unavailable", host.ErrNotRunning, false, extwire.ExtensionScheduleRunStatusSkipped, extwire.ExtensionScheduleSkipReasonUnavailable, ""},
		{"wrapped_not_running_unavailable", fmt.Errorf("call schedule.run: %w", host.ErrNotRunning), false, extwire.ExtensionScheduleRunStatusSkipped, extwire.ExtensionScheduleSkipReasonUnavailable, ""},
		{"timeout_code_interrupted", &rpc.Error{Code: extension.CodeTimeout, Message: "timed out"}, false, extwire.ExtensionScheduleRunStatusInterrupted, "", ""},
		{"rpc_dropped_interrupted", rpc.ErrDropped, false, extwire.ExtensionScheduleRunStatusInterrupted, "", ""},
		{"context_canceled_interrupted", context.Canceled, false, extwire.ExtensionScheduleRunStatusInterrupted, "", ""},
		{"coded_rpc_error_failed_keeps_code", &rpc.Error{Code: "quota_exceeded", Message: "private detail"}, false, extwire.ExtensionScheduleRunStatusFailed, "", "quota_exceeded"},
		{"wrapped_coded_rpc_error", fmt.Errorf("pipe: %w", &rpc.Error{Code: validCode}), false, extwire.ExtensionScheduleRunStatusFailed, "", validCode},
		{"bad_code_characters_sanitized", &rpc.Error{Code: "Bad Code!"}, false, extwire.ExtensionScheduleRunStatusFailed, "", "error"},
		{"overlong_code_sanitized", &rpc.Error{Code: strings.Repeat("a", 65)}, false, extwire.ExtensionScheduleRunStatusFailed, "", "error"},
		// An ordinary handler error is serialized as *rpc.Error with an empty Code (rpc reply path and the Go SDK
		// wireError both build &rpc.Error{Message: ...} without a code). Design 7.5 treats it as unknown, not a
		// decided failure: it must be interrupted so a durable occurrence retries.
		{"empty_code_is_interrupted", &rpc.Error{Code: "", Message: "ordinary handler error"}, false, extwire.ExtensionScheduleRunStatusInterrupted, "", ""},
		{"wrapped_empty_code_interrupted", fmt.Errorf("schedule.run: %w", &rpc.Error{Message: "ordinary handler error"}), false, extwire.ExtensionScheduleRunStatusInterrupted, "", ""},
		{"plain_error_interrupted", errors.New("something unknown"), false, extwire.ExtensionScheduleRunStatusInterrupted, "", ""},
		{"replaced_with_coded_error_still_interrupted", &rpc.Error{Code: "quota_exceeded"}, true, extwire.ExtensionScheduleRunStatusInterrupted, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, skip, code := scheduleOutcome(tc.err, tc.replaced)
			if status != tc.wantStatus || skip != tc.wantSkip || code != tc.wantCode {
				t.Fatalf("scheduleOutcome = (%q, %q, %q), want (%q, %q, %q)",
					status, skip, code, tc.wantStatus, tc.wantSkip, tc.wantCode)
			}
		})
	}
}

func TestScheduleRecordShape(t *testing.T) {
	due := time.Date(2026, 12, 4, 7, 0, 0, 0, time.UTC)
	started := due.Add(2 * time.Second)
	finished := due.Add(11 * time.Second)

	raw := scheduleRecord("20261204T070000Z-a1b2c3", due, started, finished,
		extwire.ExtensionScheduleRunStatusOk, 1, "", "")
	rec := scheduleDecodeRecord(t, raw)
	if rec.Run != "20261204T070000Z-a1b2c3" || rec.Status != extwire.ExtensionScheduleRunStatusOk || rec.Attempt != 1 {
		t.Fatalf("basic record wrong: %+v", rec)
	}
	if rec.StartDelayMs == nil || *rec.StartDelayMs != 2000 {
		t.Fatalf("start_delay_ms = %v, want 2000", rec.StartDelayMs)
	}
	if rec.DurationMs == nil || *rec.DurationMs != 9000 {
		t.Fatalf("duration_ms = %v, want 9000", rec.DurationMs)
	}
	keys := scheduleRecordKeys(t, raw)
	for _, absent := range []string{"status_text", "error_code", "skip_reason"} {
		if _, ok := keys[absent]; ok {
			t.Fatalf("%s must be omitted for an ok record: %s", absent, string(raw))
		}
	}

	// An explicit zero delay and duration stay on the wire (pointer fields).
	zero := scheduleRecord("zero", due, due, due, extwire.ExtensionScheduleRunStatusOk, 1, "", "")
	zrec := scheduleDecodeRecord(t, zero)
	if zrec.StartDelayMs == nil || *zrec.StartDelayMs != 0 || zrec.DurationMs == nil || *zrec.DurationMs != 0 {
		t.Fatalf("zero timing must be kept as 0: %+v", zrec)
	}

	// A missed record has no timing fields and carries only the skip reason.
	missed := scheduleRecord("20261130T090000Z-9d4e2f", due, time.Time{}, time.Time{},
		extwire.ExtensionScheduleRunStatusSkipped, 1, "", extwire.ExtensionScheduleSkipReasonMissed)
	mkeys := scheduleRecordKeys(t, missed)
	for _, absent := range []string{"started", "finished", "start_delay_ms", "duration_ms", "status_text", "error_code"} {
		if _, ok := mkeys[absent]; ok {
			t.Fatalf("%s must be absent from a missed record: %s", absent, string(missed))
		}
	}
	if mkeys["skip_reason"] == nil {
		t.Fatal("skip_reason must be present")
	}

	// A failed record keeps only the sanitized code.
	failed := scheduleRecord("fail", due, started, finished, extwire.ExtensionScheduleRunStatusFailed, 1, "quota_exceeded", "")
	frec := scheduleDecodeRecord(t, failed)
	if frec.ErrorCode != "quota_exceeded" {
		t.Fatalf("error_code = %q", frec.ErrorCode)
	}
}

func TestNewScheduleRunID(t *testing.T) {
	due := time.Date(2026, 12, 4, 7, 0, 0, 0, time.UTC)
	pattern := regexp.MustCompile(`^20261204T070000Z-[0-9a-f]{6}$`)
	// Only the shape is asserted here. The suffix is 24 random bits, so requiring a fixed batch of 200 ids to be
	// pairwise unique has a ~0.12% collision chance per invocation and is inherently flaky; the exact byte-to-hex
	// encoding is covered deterministically by TestScheduleRunIDEncoding.
	for range 16 {
		id := newScheduleRunID(due)
		if !pattern.MatchString(id) {
			t.Fatalf("run id %q does not match the expected shape", id)
		}
	}

	// A non-UTC due is formatted in UTC.
	shDue := time.Date(2026, 12, 4, 15, 0, 0, 0, scheduleShanghai) // 15:00 CST = 07:00 UTC
	if id := newScheduleRunID(shDue); !strings.HasPrefix(id, "20261204T070000Z-") {
		t.Fatalf("run id %q must use the due time in UTC", id)
	}
}

func TestScheduleRunIDEncoding(t *testing.T) {
	due := time.Date(2026, 12, 4, 7, 0, 0, 0, time.UTC)
	cases := []struct {
		name   string
		reader *bytes.Reader
		want   string
	}{
		{"zero_bytes", bytes.NewReader([]byte{0x00, 0x00, 0x00}), "20261204T070000Z-000000"},
		{"max_bytes", bytes.NewReader([]byte{0xff, 0xff, 0xff}), "20261204T070000Z-ffffff"},
		{"mixed_bytes", bytes.NewReader([]byte{0x12, 0x34, 0x56}), "20261204T070000Z-123456"},
		// A short read (fewer than three bytes) takes the same fixed-shape fallback as a failing random source.
		{"short_reader_falls_back", bytes.NewReader([]byte{0x01}), "20261204T070000Z-000000"},
		{"empty_reader_falls_back", bytes.NewReader(nil), "20261204T070000Z-000000"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scheduleRunID(due, tc.reader); got != tc.want {
				t.Fatalf("scheduleRunID = %q, want %q", got, tc.want)
			}
		})
	}
}
