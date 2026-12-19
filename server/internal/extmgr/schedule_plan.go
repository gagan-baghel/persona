// Pure occurrence planning for extension scheduled jobs (#13402, design sections 7.3, 7.5 and 7.6).
//
// The functions here decide what one locked extension_schedules row should do at one instant: the first and
// following occurrences of an interval or cron rule, the 30-minute catch-up for calendar rules, collapsing missed
// interval runs, recording an occurrence whose lease ran out (a crash), retrying a durable occurrence with the same
// run id up to three attempts, classifying a finished call, and building the stored run record. They own no store,
// process, goroutine or clock: `now` is always an argument (the claim passes the database clock), and the runner
// (schedules.go / schedules_run.go) does the I/O around these decisions.
package extmgr

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"time"

	"github.com/nwverse/persona/server/internal/cronrule"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Scheduler timing and budget constants (design sections 7.3-7.6 and 7.4). The lease covers start-up plus the
// bounded schedule.run call; a durable retry waits scheduleRetryAfter; a calendar rule is caught up for
// scheduleCatchUp and otherwise skipped; the loop ticks every scheduleTick and runs at most scheduleMostRunning
// jobs at once across all extensions.
const (
	scheduleLease       = 3 * time.Minute
	scheduleRetryAfter  = 30 * time.Second
	scheduleAttempts    = 3
	scheduleCatchUp     = 30 * time.Minute
	scheduleTick        = 30 * time.Second
	scheduleMostRunning = 4
)

// scheduleRunIDLayout is the due-time prefix of an occurrence id: UTC second precision plus a random suffix.
const scheduleRunIDLayout = "20060102T150405Z"

// scheduleTrigger is the parsed rule of one declared job. Exactly one of every and the cron rule is meaningful:
// isCron selects the calendar rule. durable is not part of canonical(): changing the retry policy does not re-arm
// the job (design 7.2).
type scheduleTrigger struct {
	every   int
	cron    cronrule.Rule
	isCron  bool
	durable bool
}

// canonical is the stored trigger identity used by reconcile to detect a timing change: `every:<n>` or
// `cron:<expr>`. The durable flag is deliberately absent.
func (t scheduleTrigger) canonical() string {
	if t.isCron {
		return "cron:" + t.cron.Expr()
	}
	return "every:" + strconv.Itoa(t.every)
}

// first is the job's first occurrence after arming at now: an interval starts now plus every minutes; a cron rule
// matches the next wall-clock occurrence in loc.
func (t scheduleTrigger) first(now time.Time, loc *time.Location) time.Time {
	if t.isCron {
		return t.cron.Next(now, loc)
	}
	return now.Add(time.Duration(t.every) * time.Minute)
}

// following is the occurrence after the one at due that is later than now. For an interval it is the smallest
// due + k*every with k >= 1 strictly after now, so missed periods collapse onto the kept cadence grid. For a cron
// rule it is the next match after the later of due and now, matched on the wall clock so DST gaps and repeated
// hours never produce two occurrences.
func (t scheduleTrigger) following(due, now time.Time, loc *time.Location) time.Time {
	if t.isCron {
		after := due
		if now.After(after) {
			after = now
		}
		return t.cron.Next(after, loc)
	}
	step := time.Duration(t.every) * time.Minute
	k := int64(1)
	if d := now.Sub(due); d >= 0 {
		// Smallest k >= 1 with k*step > d (strictly after now).
		k = int64(d/step) + 1
	}
	return due.Add(step * time.Duration(k))
}

// scheduleRecord builds the JSON stored in the row's runs history for one closed occurrence. The record is the
// wire ExtensionScheduleRun without localized status_text (the owner view fills the words in the request
// language). Start delay (started - due) and run time (finished - started) are stored apart; the pointer fields
// keep an explicit zero. Error code and skip reason are omitted unless set, and error messages are never stored.
func scheduleRecord(run string, due, started, finished time.Time, status extwire.ExtensionScheduleRunStatus,
	attempt int, errorCode string, skip extwire.ExtensionScheduleSkipReason) json.RawMessage {
	rec := extwire.ExtensionScheduleRun{
		Run:     extwire.ExtensionScheduleRunID(run),
		Due:     due,
		Status:  status,
		Attempt: attempt,
	}
	if !started.IsZero() {
		rec.Started = started
		delay := started.Sub(due).Milliseconds()
		rec.StartDelayMs = &delay
	}
	if !finished.IsZero() {
		rec.Finished = finished
		if !started.IsZero() {
			ran := int(finished.Sub(started).Milliseconds())
			rec.DurationMs = &ran
		}
	}
	if errorCode != "" {
		rec.ErrorCode = extwire.ExtensionScheduleErrorCode(errorCode)
	}
	if skip != "" {
		rec.SkipReason = skip
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		// Every field is a JSON-safe scalar or time; marshalling cannot fail for this shape.
		return json.RawMessage(`{}`)
	}
	return raw
}

// newScheduleRunID mints an opaque occurrence id: the due time in UTC at second precision followed by six hex
// characters from crypto/rand. The id is stable across a durable occurrence's attempts.
func newScheduleRunID(due time.Time) string {
	return scheduleRunID(due, rand.Reader)
}

// scheduleRunID builds the same id from an explicit byte source. Injecting the reader keeps the three-byte to
// six-hex encoding and the random-source failure shape deterministic in tests; production passes crypto/rand.
func scheduleRunID(due time.Time, random io.Reader) string {
	var suffix [3]byte
	if _, err := io.ReadFull(random, suffix[:]); err != nil {
		// A failing or short random source is a broken platform; keep the id shape rather than panic inside the loop.
		return due.UTC().Format(scheduleRunIDLayout) + "-000000"
	}
	return due.UTC().Format(scheduleRunIDLayout) + "-" + hex.EncodeToString(suffix[:])
}

// planClaim returns the decide callback for db.ClaimExtensionSchedule: it plans the locked row against the
// database clock now and returns the claim to write. The returned bool is false when the row must be left unchanged
// (the transaction rolls back). The newRun function mints ids for fresh occurrences (newScheduleRunID in the
// runner; a deterministic fake in tests).
//
// The rules are design 7.3:
//   - An open run with a non-empty lease token whose lease has expired is a crash: its attempt is recorded
//     interrupted with only its stamped start (the end and duration are unknowable, so no finished/duration_ms
//     is fabricated). A durable occurrence with attempts left is redispatched now with the same run id and
//     attempt+1; otherwise the occurrence falls through to the next cadence slot.
//   - An open run without a lease is a finish-scheduled retry: it is dispatched with the same run id once its
//     next_due is due while the trigger is still durable and attempts remain. If the trigger no longer retries
//     it (durability switched off by an upgrade, or the attempt budget exhausted), the occurrence is closed with
//     a write-only claim and the pointer moves to following(row.RunDue, now); the retry timestamp itself is
//     never treated as a schedule slot.
//   - With no open occurrence (or after a crashed occurrence closes), the row's next_due is the candidate: a future
//     or zero candidate only persists the closed records as a write-only claim; a cron candidate more than
//     scheduleCatchUp late is recorded skipped/missed and the pointer moves to the next match; otherwise a fresh
//     occurrence is dispatched at its due with attempt 1.
//
// A claim may carry Closed records together with Dispatch: the crashed occurrence's record and the next due
// occurrence's lease commit in one transaction, so a manager restart that missed a slot both accounts for the
// crash and runs the collapsed next occurrence once. A non-durable crashed occurrence is never itself redispatched.
func planClaim(t scheduleTrigger, loc *time.Location, newRun func(time.Time) string) func(now time.Time, row db.ExtensionScheduleRow) (db.ExtensionScheduleClaim, bool) {
	return func(now time.Time, row db.ExtensionScheduleRow) (db.ExtensionScheduleClaim, bool) {
		var closed []json.RawMessage

		// (1) An occurrence is still open on the row.
		if row.RunID != "" {
			crashed := row.LeaseToken != ""
			if crashed {
				// The lease ran out without a finish: the attempt died with the process or manager. The
				// record keeps the attempt that was running and its stamped start. The real end instant and
				// execution duration are unknowable: `now` is the discovery clock of the next claim, not the
				// run's finish. Passing it as finished would measure the whole outage: a 25-day outage is
				// 2,160,000,000 ms, above the Android generated `durationMs: Int?` (Kotlin 32-bit Int) range,
				// so that client cannot decode the field (the wire-safe regression reproduces the overflow
				// with an int32 shape). The Swift generated field is `Int?`, 64-bit on every supported Apple
				// target, and its decoder uses `try?`, so the same number decodes there; the demonstrated
				// decode failure is the Android 32-bit width. Omit finished and duration_ms, exactly as for
				// a record whose run never started.
				closed = append(closed, scheduleRecord(
					row.RunID, row.RunDue, row.StartedAt, time.Time{},
					extwire.ExtensionScheduleRunStatusInterrupted, row.Attempt, "", ""))
			}

			// Durable retry of the SAME occurrence: immediately after a crash, or when a finish-scheduled
			// retry's next_due has arrived. Attempts are 1..scheduleAttempts; the third attempt is the last.
			if t.durable && row.Attempt < scheduleAttempts && (crashed || !row.NextDue.After(now)) {
				return db.ExtensionScheduleClaim{
					Dispatch: true,
					RunID:    row.RunID,
					RunDue:   row.RunDue,
					Attempt:  row.Attempt + 1,
					NextDue:  t.following(row.RunDue, now, loc),
					Closed:   closed,
				}, true
			}

			// A retry was scheduled by a finish for later and is not due yet: leave the row untouched.
			if !crashed && row.NextDue.After(now) {
				return db.ExtensionScheduleClaim{}, false
			}

			// An open occurrence without a lease whose retry is due can no longer be retried under the
			// current trigger: durability was switched off by an extension upgrade (durable is deliberately
			// absent from canonical(), and upgrades preserve installed_at, so the row survives the manifest
			// change), or the attempt budget is exhausted. The last attempt's record was already prepended
			// by FinishExtensionScheduleRun when the retry was scheduled, so close the occurrence with a
			// write-only claim and advance the pointer from the ORIGINAL RunDue on the cadence grid.
			// Falling through to the candidate branch with row.NextDue would treat the 30-second retry
			// timestamp as a fresh schedule slot: it would mint a new run id at a non-schedule time and
			// re-anchor the interval cadence.
			if !crashed {
				return db.ExtensionScheduleClaim{
					Dispatch: false,
					RunID:    "",
					RunDue:   time.Time{},
					Attempt:  0,
					NextDue:  t.following(row.RunDue, now, loc),
				}, true
			}
			// A crashed occurrence falls through to plan the next occurrence from the row's schedule
			// pointer; the interrupted record in Closed is written by the same claim.
		}

		// (2) The candidate for the next occurrence is the row's next_due.
		next := row.NextDue

		// (3) Nothing due: persist any closed records as a write-only claim (no dispatch, the open run cleared).
		if next.IsZero() || next.After(now) {
			if len(closed) > 0 {
				// Closing a crashed occurrence: the pointer is the cadence successor after now (the same grid
				// the row's stored next_due points at in the timely case).
				return db.ExtensionScheduleClaim{
					Dispatch: false,
					RunID:    "",
					NextDue:  t.following(row.RunDue, now, loc),
					Closed:   closed,
				}, true
			}
			return db.ExtensionScheduleClaim{}, false
		}

		// (4) A calendar rule more than the catch-up window late is stale: record it skipped/missed without running
		// and move the pointer to the next match after now. Missed cron slots collapse into this skip record.
		if t.isCron && now.Sub(next) > scheduleCatchUp {
			missed := scheduleRecord(
				newRun(next), next, time.Time{}, time.Time{},
				extwire.ExtensionScheduleRunStatusSkipped, 1, "",
				extwire.ExtensionScheduleSkipReasonMissed)
			closed = append(closed, missed)
			return db.ExtensionScheduleClaim{
				Dispatch: false,
				RunID:    "",
				NextDue:  t.cron.Next(now, loc),
				Closed:   closed,
			}, true
		}

		// (5) Dispatch the candidate occurrence: a fresh run id and attempt 1, with the next cadence slot as the
		// new pointer. Late interval occurrences keep their original due; missed periods collapse into this run.
		return db.ExtensionScheduleClaim{
			Dispatch: true,
			RunID:    newRun(next),
			RunDue:   next,
			Attempt:  1,
			NextDue:  t.following(next, now, loc),
			Closed:   closed,
		}, true
	}
}

// planFinish decides whether a finished occurrence is tried again (design 7.6). A durable job retries when the
// run was interrupted (lease lost, timeout, drop, cancellation or replacement) or skipped because the program was
// unavailable, while attempts remain and the job is still runnable; the retry is scheduled scheduleRetryAfter
// after the finish. Every other outcome (ok, a reported failure, a missed skip, the last attempt, a job that is no
// longer runnable) closes the occurrence and returns the zero time.
func planFinish(t scheduleTrigger, status extwire.ExtensionScheduleRunStatus, skip extwire.ExtensionScheduleSkipReason,
	attempt int, runnable bool, now time.Time) time.Time {
	if t.durable && runnable && attempt < scheduleAttempts &&
		(status == extwire.ExtensionScheduleRunStatusInterrupted ||
			(status == extwire.ExtensionScheduleRunStatusSkipped && skip == extwire.ExtensionScheduleSkipReasonUnavailable)) {
		return now.Add(scheduleRetryAfter)
	}
	return time.Time{}
}

// scheduleCodePattern is the only error-code shape kept on a run record; anything else (including a missing or
// over-long code) is stored as the generic "error" code.
func scheduleErrorCode(code string) string {
	if len(code) < 1 || len(code) > 64 {
		return "error"
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		switch {
		case c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9':
		case c == '_' || c == '.' || c == '-':
		default:
			return "error"
		}
	}
	return code
}

// scheduleOutcome classifies a schedule.run call result into the stored status, optional skip reason and kept
// error code (design 7.5). Error message text is never kept. replaced reports that the extension's process was
// replaced while the call ran; that is an interruption even if the call returned.
func scheduleOutcome(err error, replaced bool) (extwire.ExtensionScheduleRunStatus, extwire.ExtensionScheduleSkipReason, string) {
	if replaced {
		return extwire.ExtensionScheduleRunStatusInterrupted, "", ""
	}
	if err == nil {
		return extwire.ExtensionScheduleRunStatusOk, "", ""
	}
	// The extension program is not running and calls do not start it: the occurrence is skipped unavailable, and
	// a durable job may retry it.
	if errors.Is(err, host.ErrNotRunning) {
		return extwire.ExtensionScheduleRunStatusSkipped, extwire.ExtensionScheduleSkipReasonUnavailable, ""
	}
	// The transport dropped after the request went out, or the caller's context was canceled (planned stop): the
	// attempt's outcome is unknown, so it is interrupted.
	if errors.Is(err, rpc.ErrDropped) || errors.Is(err, context.Canceled) {
		return extwire.ExtensionScheduleRunStatusInterrupted, "", ""
	}
	var rpcErr *rpc.Error
	if errors.As(err, &rpcErr) {
		if rpcErr.Code == extension.CodeTimeout {
			return extwire.ExtensionScheduleRunStatusInterrupted, "", ""
		}
		// Design 7.5 marks only an RPC error that carries a code as a decided failure. An ordinary handler
		// error is serialized as *rpc.Error with an empty Code (the reply path wraps a non-coded error as
		// &rpc.Error{Message: ...}, and the Go SDK does the same on the client), so its outcome is unknown:
		// classify it interrupted so a durable occurrence is retried instead of being suppressed as failed.
		if rpcErr.Code == "" {
			return extwire.ExtensionScheduleRunStatusInterrupted, "", ""
		}
		// A reported RPC error with a code is a decided failure and is never retried; keep only a safe code.
		return extwire.ExtensionScheduleRunStatusFailed, "", scheduleErrorCode(rpcErr.Code)
	}
	// Anything else is an unknown failure of the attempt: interrupted.
	return extwire.ExtensionScheduleRunStatusInterrupted, "", ""
}
