package db

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The ExtensionSchedule tests exercise the manager storage behind #13402's scheduled
// extension jobs. They need a Postgres URL like the other RealPostgres tests in this
// package; without PERSONA_TEST_DATABASE_URL the package's TestMain leaves the env empty
// and open(t) skips.

func extensionScheduleTestKey(name string) ExtensionScheduleKey {
	return ExtensionScheduleKey{Extension: "ext-" + name, Contribution: "job"}
}

func armExtensionSchedule(t *testing.T, d *DB, key ExtensionScheduleKey, installedAt time.Time, trigger string, nextDue time.Time) {
	t.Helper()
	err := d.ArmExtensionSchedule(context.Background(), ExtensionScheduleRow{
		ExtensionScheduleKey: key,
		InstalledAt:          installedAt,
		Trigger:              trigger,
		NextDue:              nextDue,
	})
	if err != nil {
		t.Fatalf("ArmExtensionSchedule(%+v): %v", key, err)
	}
}

func extensionScheduleRow(t *testing.T, d *DB, key ExtensionScheduleKey) ExtensionScheduleRow {
	t.Helper()
	rows, err := d.ExtensionSchedules(context.Background(), key.Extension)
	if err != nil {
		t.Fatalf("ExtensionSchedules(%q): %v", key.Extension, err)
	}
	for _, r := range rows {
		if r.Contribution == key.Contribution {
			return r
		}
	}
	t.Fatalf("extension_schedules row %+v not found in %d rows", key, len(rows))
	return ExtensionScheduleRow{}
}

func seedExtensionScheduleRuns(t *testing.T, d *DB, key ExtensionScheduleKey, runs string) {
	t.Helper()
	_, err := d.pool.Exec(context.Background(),
		`UPDATE extension_schedules SET runs = $3::jsonb WHERE extension = $1 AND contribution = $2`,
		key.Extension, key.Contribution, runs)
	if err != nil {
		t.Fatalf("seed runs %s: %v", runs, err)
	}
}

func extensionScheduleRecords(t *testing.T, row ExtensionScheduleRow) []json.RawMessage {
	t.Helper()
	var records []json.RawMessage
	if err := json.Unmarshal(row.Runs, &records); err != nil {
		t.Fatalf("unmarshal runs %s: %v", string(row.Runs), err)
	}
	return records
}

// waitForExtensionScheduleLeaseExpiry polls the row's lease against the database clock until
// lease_until is no longer in the future. The lease predicate in Claim/Arm compares against
// now() inside the database transaction, so the wait observes that same clock rather than a
// fixed wall-clock delay. The loop is bounded and paces itself with a ticker (no fixed sleep),
// so a loaded or slow machine cannot make the expiry tests flake.
func waitForExtensionScheduleLeaseExpiry(t *testing.T, d *DB, key ExtensionScheduleKey) {
	t.Helper()
	ctx := context.Background()
	deadline := time.Now().Add(10 * time.Second)
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		var dbNow, leaseUntil time.Time
		err := d.pool.QueryRow(ctx,
			`SELECT now(), lease_until FROM extension_schedules WHERE extension = $1 AND contribution = $2`,
			key.Extension, key.Contribution).Scan(&dbNow, &leaseUntil)
		if err != nil {
			t.Fatalf("poll lease expiry for %+v: %v", key, err)
		}
		if !leaseUntil.IsZero() && !dbNow.Before(leaseUntil) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("lease for %+v did not expire on the database clock within 10s: dbNow=%v leaseUntil=%v",
				key, dbNow, leaseUntil)
		}
		<-ticker.C
	}
}

func extensionScheduleDispatchClaim(now time.Time, runID string, attempt int) (ExtensionScheduleClaim, bool) {
	return ExtensionScheduleClaim{
		Dispatch: true,
		RunID:    runID,
		RunDue:   now,
		Attempt:  attempt,
		NextDue:  now.Add(time.Minute),
	}, true
}

// extensionScheduleRowZero reports whether a refused claim returned the zero row. The row
// holds a json.RawMessage slice, so the struct itself is not comparable with ==.
func extensionScheduleRowZero(r ExtensionScheduleRow) bool {
	return r.Extension == "" && r.Contribution == "" && r.InstalledAt.IsZero() && r.Trigger == "" &&
		r.NextDue.IsZero() && r.PausedAt.IsZero() && r.RunID == "" && r.RunDue.IsZero() && r.Attempt == 0 &&
		r.LeaseToken == "" && r.LeaseUntil.IsZero() && r.StartedAt.IsZero() && len(r.Runs) == 0
}

func TestExtensionScheduleArmInserts(t *testing.T) {
	d, ctx := open(t), context.Background()
	key := extensionScheduleTestKey("arm")
	installed := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	nextDue := installed.Add(30 * time.Minute)
	armExtensionSchedule(t, d, key, installed, "every:30", nextDue)

	rows, err := d.ExtensionSchedules(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("all rows: %d, want 1: %+v", len(rows), rows)
	}
	r := rows[0]
	if r.Extension != key.Extension || r.Contribution != key.Contribution {
		t.Fatalf("key %+v, want %+v", r.ExtensionScheduleKey, key)
	}
	if !r.InstalledAt.Equal(installed) {
		t.Errorf("installed_at %v, want %v", r.InstalledAt, installed)
	}
	if r.Trigger != "every:30" {
		t.Errorf("trigger %q", r.Trigger)
	}
	if !r.NextDue.Equal(nextDue) {
		t.Errorf("next_due %v, want %v", r.NextDue, nextDue)
	}
	if !r.PausedAt.IsZero() || !r.LeaseUntil.IsZero() || !r.StartedAt.IsZero() {
		t.Errorf("new row has pause/lease/start times: %+v", r)
	}
	if r.RunID != "" || r.LeaseToken != "" || r.Attempt != 0 || r.RunDue != (time.Time{}) {
		t.Errorf("new row has open occurrence/lease fields: %+v", r)
	}
	if string(r.Runs) != "[]" {
		t.Errorf("runs %s, want []", string(r.Runs))
	}

	filtered, err := d.ExtensionSchedules(ctx, key.Extension)
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered) != 1 {
		t.Errorf("filter by extension: %d rows, want 1", len(filtered))
	}
	missing, err := d.ExtensionSchedules(ctx, "does-not-exist")
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 0 {
		t.Errorf("missing extension: %d rows, want 0", len(missing))
	}
}

func TestExtensionScheduleArmReinstallEmptiesRuns(t *testing.T) {
	d := open(t)
	key := extensionScheduleTestKey("reinstall")
	first := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	armExtensionSchedule(t, d, key, first, "every:30", first.Add(30*time.Minute))
	seedExtensionScheduleRuns(t, d, key, `[{"id":"old-run"}]`)

	reinstalled := first.Add(2 * time.Hour)
	armExtensionSchedule(t, d, key, reinstalled, "every:30", reinstalled.Add(30*time.Minute))

	r := extensionScheduleRow(t, d, key)
	if !r.InstalledAt.Equal(reinstalled) {
		t.Errorf("installed_at %v, want %v", r.InstalledAt, reinstalled)
	}
	if records := extensionScheduleRecords(t, r); len(records) != 0 {
		t.Fatalf("runs after reinstall: %d records, want 0 (%s)", len(records), string(r.Runs))
	}
}

func TestExtensionScheduleArmNewTriggerKeepsRuns(t *testing.T) {
	d := open(t)
	key := extensionScheduleTestKey("retrigger")
	installed := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	armExtensionSchedule(t, d, key, installed, "every:30", installed.Add(30*time.Minute))
	seedExtensionScheduleRuns(t, d, key, `[{"id":"keep-me"}]`)

	armExtensionSchedule(t, d, key, installed, "cron:0 */15 * * *", installed.Add(15*time.Minute))

	r := extensionScheduleRow(t, d, key)
	if r.Trigger != "cron:0 */15 * * *" {
		t.Errorf("trigger %q, want the new cron rule", r.Trigger)
	}
	records := extensionScheduleRecords(t, r)
	if len(records) != 1 {
		t.Fatalf("runs after trigger change: %d records, want 1 (%s)", len(records), string(r.Runs))
	}
	var kept map[string]string
	if err := json.Unmarshal(records[0], &kept); err != nil || kept["id"] != "keep-me" {
		t.Fatalf("kept record %s, want id keep-me (err %v)", string(records[0]), err)
	}
}

func TestExtensionScheduleArmKeepsLiveLeaseAndClearsStaleLease(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	key := extensionScheduleTestKey("arm-lease")
	installed := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	armExtensionSchedule(t, d, key, installed, "every:30", installed.Add(30*time.Minute))

	// A running occurrence holds a live lease when the reconcile arms the same job again.
	_, dispatch, err := d.ClaimExtensionSchedule(ctx, key, "tok-running", time.Hour,
		func(now time.Time, _ ExtensionScheduleRow) (ExtensionScheduleClaim, bool) {
			return ExtensionScheduleClaim{Dispatch: true, RunID: "run-running", RunDue: now, Attempt: 1}, true
		})
	if err != nil || !dispatch {
		t.Fatalf("claim: dispatch=%v err=%v", dispatch, err)
	}
	rearmNext := installed.Add(60 * time.Minute)
	armExtensionSchedule(t, d, key, installed, "every:30", rearmNext)

	r := extensionScheduleRow(t, d, key)
	if r.RunID != "run-running" || r.LeaseToken != "tok-running" || r.Attempt != 1 {
		t.Fatalf("Arm disturbed the live occurrence: %+v", r)
	}
	if r.LeaseUntil.IsZero() || !r.LeaseUntil.After(time.Now()) {
		t.Fatalf("Arm cleared the live lease_until: %v", r.LeaseUntil)
	}
	if !r.NextDue.Equal(rearmNext) || r.Trigger != "every:30" || !r.PausedAt.IsZero() {
		t.Fatalf("Arm did not update the schedule fields: next=%v trigger=%q paused=%v", r.NextDue, r.Trigger, r.PausedAt)
	}

	// Close the running occurrence with its fence token, then take a short lease that goes stale.
	if ok, err := d.FinishExtensionScheduleRun(ctx, key, "tok-running", json.RawMessage(`{"status":"ok"}`), time.Time{}); err != nil || !ok {
		t.Fatalf("finish running: ok=%v err=%v", ok, err)
	}
	if _, _, err := d.ClaimExtensionSchedule(ctx, key, "tok-expire", time.Millisecond,
		func(now time.Time, _ ExtensionScheduleRow) (ExtensionScheduleClaim, bool) {
			return ExtensionScheduleClaim{Dispatch: true, RunID: "run-expired", RunDue: now, Attempt: 2}, true
		}); err != nil {
		t.Fatal(err)
	}
	// Wait for the 1 ms lease to be stale on the database clock before Arm reconciles the row.
	waitForExtensionScheduleLeaseExpiry(t, d, key)
	armExtensionSchedule(t, d, key, installed, "every:30", rearmNext)
	r = extensionScheduleRow(t, d, key)
	if r.RunID != "" || r.LeaseToken != "" || r.Attempt != 0 || !r.LeaseUntil.IsZero() || !r.StartedAt.IsZero() {
		t.Fatalf("Arm kept a stale occurrence/lease: %+v", r)
	}
}

func TestExtensionSchedulePauseBlocksClaim(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	key := extensionScheduleTestKey("pause")
	installed := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	armExtensionSchedule(t, d, key, installed, "every:30", installed.Add(30*time.Minute))

	pausedAt := time.Now().UTC().Truncate(time.Microsecond)
	if err := d.PauseExtensionSchedule(ctx, key, pausedAt); err != nil {
		t.Fatal(err)
	}
	r := extensionScheduleRow(t, d, key)
	if !r.PausedAt.Equal(pausedAt) {
		t.Errorf("paused_at %v, want %v", r.PausedAt, pausedAt)
	}
	if !r.NextDue.IsZero() {
		t.Errorf("next_due %v after pause, want zero", r.NextDue)
	}

	// A second pause keeps the first pause time (the UPDATE only touches unpaused rows).
	if err := d.PauseExtensionSchedule(ctx, key, pausedAt.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	r = extensionScheduleRow(t, d, key)
	if !r.PausedAt.Equal(pausedAt) {
		t.Errorf("second pause moved paused_at to %v", r.PausedAt)
	}

	decideCalls := 0
	row, dispatch, err := d.ClaimExtensionSchedule(ctx, key, "token", time.Minute,
		func(now time.Time, row ExtensionScheduleRow) (ExtensionScheduleClaim, bool) {
			decideCalls++
			return ExtensionScheduleClaim{Dispatch: true}, true
		})
	if err != nil {
		t.Fatal(err)
	}
	if dispatch {
		t.Fatal("claim of a paused row dispatched")
	}
	if !extensionScheduleRowZero(row) {
		t.Fatalf("refused claim returned a row: %+v", row)
	}
	if decideCalls != 0 {
		t.Fatalf("decide called %d times for a paused row, want 0", decideCalls)
	}
}

func TestExtensionScheduleClaimConcurrentOneDispatch(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	key := extensionScheduleTestKey("concurrent")
	installed := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	armExtensionSchedule(t, d, key, installed, "every:30", time.Now().Add(-time.Minute))

	var decideCalls atomic.Int32
	decide := func(now time.Time, row ExtensionScheduleRow) (ExtensionScheduleClaim, bool) {
		decideCalls.Add(1)
		return extensionScheduleDispatchClaim(now, "run-concurrent", 1)
	}

	type claimResult struct {
		row      ExtensionScheduleRow
		dispatch bool
		err      error
	}
	start := make(chan struct{})
	results := make(chan claimResult, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			row, dispatch, err := d.ClaimExtensionSchedule(ctx, key, "lease-concurrent", time.Minute, decide)
			results <- claimResult{row: row, dispatch: dispatch, err: err}
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	dispatches := 0
	for res := range results {
		if res.err != nil {
			t.Fatalf("concurrent claim: %v", res.err)
		}
		if res.dispatch {
			dispatches++
			if res.row.LeaseToken != "lease-concurrent" {
				t.Errorf("winning row lease token %q", res.row.LeaseToken)
			}
		}
	}
	if dispatches != 1 {
		t.Fatalf("dispatches among two simultaneous claims: %d, want exactly 1", dispatches)
	}
	if got := decideCalls.Load(); got != 1 {
		t.Fatalf("decide calls: %d, want exactly 1 (the live lease blocks the loser)", got)
	}
}

func TestExtensionScheduleClaimLiveLeaseBlocksDecide(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	key := extensionScheduleTestKey("live-lease")
	installed := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	armExtensionSchedule(t, d, key, installed, "every:30", installed.Add(30*time.Minute))

	first, dispatch, err := d.ClaimExtensionSchedule(ctx, key, "tok-live", time.Hour,
		func(now time.Time, _ ExtensionScheduleRow) (ExtensionScheduleClaim, bool) {
			return extensionScheduleDispatchClaim(now, "run-live", 1)
		})
	if err != nil || !dispatch {
		t.Fatalf("first claim: dispatch=%v err=%v", dispatch, err)
	}
	if first.LeaseToken != "tok-live" || first.LeaseUntil.IsZero() || !first.LeaseUntil.After(time.Now()) {
		t.Fatalf("first claim did not take a live lease: %+v", first)
	}

	decideCalls := 0
	row, dispatch, err := d.ClaimExtensionSchedule(ctx, key, "tok-other", time.Hour,
		func(now time.Time, _ ExtensionScheduleRow) (ExtensionScheduleClaim, bool) {
			decideCalls++
			return ExtensionScheduleClaim{Dispatch: true}, true
		})
	if err != nil {
		t.Fatal(err)
	}
	if dispatch {
		t.Fatal("second claim dispatched while the lease was live")
	}
	if !extensionScheduleRowZero(row) {
		t.Fatalf("blocked claim returned a row: %+v", row)
	}
	if decideCalls != 0 {
		t.Fatalf("decide called %d times under a live lease, want 0", decideCalls)
	}
	if got := extensionScheduleRow(t, d, key); got.LeaseToken != "tok-live" {
		t.Fatalf("lease token changed to %q after blocked claim", got.LeaseToken)
	}
}

func TestExtensionScheduleClaimAfterLeaseExpirySeesToken(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	key := extensionScheduleTestKey("expired-lease")
	installed := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	armExtensionSchedule(t, d, key, installed, "every:30", installed.Add(30*time.Minute))

	if _, dispatch, err := d.ClaimExtensionSchedule(ctx, key, "tok-expire", time.Millisecond,
		func(now time.Time, _ ExtensionScheduleRow) (ExtensionScheduleClaim, bool) {
			return extensionScheduleDispatchClaim(now, "run-expire", 1)
		}); err != nil || !dispatch {
		t.Fatalf("first claim: dispatch=%v err=%v", dispatch, err)
	}
	// The 1 ms lease is past on the database clock; the next claim's comparison must admit the row.
	waitForExtensionScheduleLeaseExpiry(t, d, key)

	var seenToken string
	var seenLeaseUntil time.Time
	_, dispatch, err := d.ClaimExtensionSchedule(ctx, key, "tok-second", time.Hour,
		func(_ time.Time, row ExtensionScheduleRow) (ExtensionScheduleClaim, bool) {
			seenToken = row.LeaseToken
			seenLeaseUntil = row.LeaseUntil
			return ExtensionScheduleClaim{NextDue: time.Now().Add(time.Minute)}, true
		})
	if err != nil {
		t.Fatal(err)
	}
	if dispatch {
		t.Fatal("the second claim in this test chooses no dispatch")
	}
	if seenToken != "tok-expire" {
		t.Fatalf("decide saw lease token %q, want the expired fence token tok-expire", seenToken)
	}
	if seenLeaseUntil.IsZero() || seenLeaseUntil.After(time.Now()) {
		t.Fatalf("decide saw lease_until %v, want an expired time in the past", seenLeaseUntil)
	}
}

func TestExtensionScheduleClaimNowIsDatabaseClock(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	key := extensionScheduleTestKey("db-clock")
	installed := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	armExtensionSchedule(t, d, key, installed, "every:30", installed.Add(30*time.Minute))

	var claimNow time.Time
	if _, _, err := d.ClaimExtensionSchedule(ctx, key, "tok-clock", time.Hour,
		func(now time.Time, _ ExtensionScheduleRow) (ExtensionScheduleClaim, bool) {
			claimNow = now
			return ExtensionScheduleClaim{}, true
		}); err != nil {
		t.Fatal(err)
	}
	var dbNow time.Time
	if err := d.pool.QueryRow(ctx, `SELECT now()`).Scan(&dbNow); err != nil {
		t.Fatal(err)
	}
	delta := dbNow.Sub(claimNow)
	if delta < 0 {
		delta = -delta
	}
	if delta > 2*time.Second {
		t.Fatalf("claim now %v differs from a separate SELECT now() %v by %v", claimNow, dbNow, delta)
	}
}

func TestExtensionScheduleFinishWrongTokenChangesNothing(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	key := extensionScheduleTestKey("wrong-token")
	installed := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	armExtensionSchedule(t, d, key, installed, "every:30", installed.Add(30*time.Minute))

	_, dispatch, err := d.ClaimExtensionSchedule(ctx, key, "tok-good", time.Hour,
		func(now time.Time, _ ExtensionScheduleRow) (ExtensionScheduleClaim, bool) {
			return ExtensionScheduleClaim{Dispatch: true, RunID: "run-good", RunDue: now, Attempt: 2}, true
		})
	if err != nil || !dispatch {
		t.Fatalf("claim: dispatch=%v err=%v", dispatch, err)
	}
	if remaining, ok, err := d.StartExtensionScheduleRun(ctx, key, "tok-good", time.Now()); err != nil || !ok {
		t.Fatalf("start: remaining=%v ok=%v err=%v", remaining, ok, err)
	}

	record := json.RawMessage(`{"status":"ok","attempt":2}`)
	ok, err := d.FinishExtensionScheduleRun(ctx, key, "tok-wrong", record, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("finish with a wrong token reported success")
	}
	ok, err = d.FinishExtensionScheduleRun(ctx, key, "", record, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("finish with an empty token reported success")
	}

	r := extensionScheduleRow(t, d, key)
	if r.LeaseToken != "tok-good" {
		t.Errorf("lease token %q after stale finish, want tok-good", r.LeaseToken)
	}
	if r.RunID != "run-good" || r.Attempt != 2 {
		t.Errorf("open occurrence changed by stale finish: run=%q attempt=%d", r.RunID, r.Attempt)
	}
	if records := extensionScheduleRecords(t, r); len(records) != 0 {
		t.Fatalf("stale finish wrote %d records", len(records))
	}
	if _, ok, err := d.StartExtensionScheduleRun(ctx, key, "tok-wrong", time.Now()); err != nil || ok {
		t.Fatalf("start with wrong token: ok=%v err=%v", ok, err)
	}
}

// TestExtensionScheduleStartRequiresLiveUnpausedLeaseOnDBClock pins the round-3 B1 fence: Start authorizes the call
// only while lease_until is after the database clock and the row is unpaused. An expired-but-not-reclaimed lease and a
// paused row both report false with no error; a live lease reports the remaining duration measured on the DB clock.
func TestExtensionScheduleStartRequiresLiveUnpausedLeaseOnDBClock(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	key := extensionScheduleTestKey("start-live-lease")
	installed := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	armExtensionSchedule(t, d, key, installed, "every:30", installed.Add(30*time.Minute))

	_, dispatch, err := d.ClaimExtensionSchedule(ctx, key, "tok-live", time.Hour,
		func(now time.Time, _ ExtensionScheduleRow) (ExtensionScheduleClaim, bool) {
			return ExtensionScheduleClaim{Dispatch: true, RunID: "run-live", RunDue: now, Attempt: 1}, true
		})
	if err != nil || !dispatch {
		t.Fatalf("claim: dispatch=%v err=%v", dispatch, err)
	}
	remaining, ok, err := d.StartExtensionScheduleRun(ctx, key, "tok-live", time.Now())
	if err != nil || !ok {
		t.Fatalf("start on a live lease: remaining=%v ok=%v err=%v", remaining, ok, err)
	}
	if remaining <= 59*time.Minute || remaining > time.Hour {
		t.Fatalf("remaining lease = %v, want about 1h measured on the DB clock", remaining)
	}

	// Expire the lease on the database clock without anyone reclaiming the row.
	if _, err := d.pool.Exec(ctx, `UPDATE extension_schedules SET lease_until = now() - interval '1 second'
		WHERE extension = $1 AND contribution = $2`, key.Extension, key.Contribution); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := d.StartExtensionScheduleRun(ctx, key, "tok-live", time.Now()); err != nil || ok {
		t.Fatalf("start on an expired lease must be refused: ok=%v err=%v", ok, err)
	}

	// A paused row refuses Start even with the matching token and a live lease.
	if err := d.PauseExtensionSchedule(ctx, key, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `UPDATE extension_schedules SET lease_until = now() + interval '1 hour'
		WHERE extension = $1 AND contribution = $2`, key.Extension, key.Contribution); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := d.StartExtensionScheduleRun(ctx, key, "tok-live", time.Now()); err != nil || ok {
		t.Fatalf("start on a paused row must be refused: ok=%v err=%v", ok, err)
	}
}

func TestExtensionScheduleFinishClosesRun(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	key := extensionScheduleTestKey("close")
	installed := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	armExtensionSchedule(t, d, key, installed, "every:30", installed.Add(30*time.Minute))

	_, dispatch, err := d.ClaimExtensionSchedule(ctx, key, "tok-close", time.Hour,
		func(now time.Time, _ ExtensionScheduleRow) (ExtensionScheduleClaim, bool) {
			return ExtensionScheduleClaim{Dispatch: true, RunID: "run-close", RunDue: now, Attempt: 1}, true
		})
	if err != nil || !dispatch {
		t.Fatalf("claim: dispatch=%v err=%v", dispatch, err)
	}
	startedAt := time.Now().UTC().Truncate(time.Microsecond)
	if remaining, ok, err := d.StartExtensionScheduleRun(ctx, key, "tok-close", startedAt); err != nil || !ok {
		t.Fatalf("start: remaining=%v ok=%v err=%v", remaining, ok, err)
	}

	record := json.RawMessage(`{"status":"ok","attempt":1}`)
	ok, err := d.FinishExtensionScheduleRun(ctx, key, "tok-close", record, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("finish with the matching token returned false")
	}

	r := extensionScheduleRow(t, d, key)
	if r.RunID != "" || r.Attempt != 0 || !r.RunDue.IsZero() {
		t.Errorf("occurrence not closed: run=%q due=%v attempt=%d", r.RunID, r.RunDue, r.Attempt)
	}
	if r.LeaseToken != "" || !r.LeaseUntil.IsZero() || !r.StartedAt.IsZero() {
		t.Errorf("lease/start not cleared: token=%q until=%v started=%v", r.LeaseToken, r.LeaseUntil, r.StartedAt)
	}
	records := extensionScheduleRecords(t, r)
	if len(records) != 1 {
		t.Fatalf("runs after finish: %d records, want 1 (%s)", len(records), string(r.Runs))
	}
	var finished map[string]any
	if err := json.Unmarshal(records[0], &finished); err != nil {
		t.Fatalf("finished record %s: %v", string(records[0]), err)
	}
	if finished["status"] != "ok" || finished["attempt"] != float64(1) {
		t.Fatalf("finished record %+v, want status ok attempt 1", finished)
	}
	if _, ok, err := d.StartExtensionScheduleRun(ctx, key, "tok-close", time.Now()); err != nil || ok {
		t.Fatalf("start after finish with the old token: ok=%v err=%v", ok, err)
	}
}

func TestExtensionScheduleFinishRetryKeepsRun(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	key := extensionScheduleTestKey("retry")
	installed := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	armExtensionSchedule(t, d, key, installed, "every:30", installed.Add(30*time.Minute))

	_, dispatch, err := d.ClaimExtensionSchedule(ctx, key, "tok-retry", time.Hour,
		func(now time.Time, _ ExtensionScheduleRow) (ExtensionScheduleClaim, bool) {
			return ExtensionScheduleClaim{Dispatch: true, RunID: "run-retry", RunDue: now, Attempt: 2}, true
		})
	if err != nil || !dispatch {
		t.Fatalf("claim: dispatch=%v err=%v", dispatch, err)
	}

	retryAt := time.Now().UTC().Add(30 * time.Second).Truncate(time.Microsecond)
	record := json.RawMessage(`{"status":"interrupted","attempt":2}`)
	ok, err := d.FinishExtensionScheduleRun(ctx, key, "tok-retry", record, retryAt)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("retry finish returned false")
	}

	r := extensionScheduleRow(t, d, key)
	if r.RunID != "run-retry" || r.Attempt != 2 {
		t.Errorf("retry finish dropped the open occurrence: run=%q attempt=%d", r.RunID, r.Attempt)
	}
	if !r.NextDue.Equal(retryAt) {
		t.Errorf("next_due %v, want retryAt %v", r.NextDue, retryAt)
	}
	if r.LeaseToken != "" || !r.LeaseUntil.IsZero() || !r.StartedAt.IsZero() {
		t.Errorf("lease fields not cleared on retry finish: %+v", r)
	}
	if records := extensionScheduleRecords(t, r); len(records) != 1 {
		t.Fatalf("runs: %d records, want 1", len(records))
	}
}

func TestExtensionScheduleRunsCappedAt20(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	key := extensionScheduleTestKey("cap")
	installed := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	armExtensionSchedule(t, d, key, installed, "every:1", installed)

	const finishes = 25
	for i := 0; i < finishes; i++ {
		_, dispatch, err := d.ClaimExtensionSchedule(ctx, key, "tok-cap", time.Hour,
			func(now time.Time, _ ExtensionScheduleRow) (ExtensionScheduleClaim, bool) {
				return ExtensionScheduleClaim{Dispatch: true, RunID: "run-cap", RunDue: now, Attempt: 1}, true
			})
		if err != nil || !dispatch {
			t.Fatalf("claim %d: dispatch=%v err=%v", i, dispatch, err)
		}
		record := json.RawMessage(fmt.Sprintf(`{"i":%d}`, i))
		ok, err := d.FinishExtensionScheduleRun(ctx, key, "tok-cap", record, time.Time{})
		if err != nil || !ok {
			t.Fatalf("finish %d: ok=%v err=%v", i, ok, err)
		}
	}

	r := extensionScheduleRow(t, d, key)
	records := extensionScheduleRecords(t, r)
	if len(records) != 20 {
		t.Fatalf("records after %d finishes: %d, want 20", finishes, len(records))
	}
	var newest, oldest map[string]int
	if err := json.Unmarshal(records[0], &newest); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(records[len(records)-1], &oldest); err != nil {
		t.Fatal(err)
	}
	if newest["i"] != finishes-1 {
		t.Errorf("newest record i=%d, want %d", newest["i"], finishes-1)
	}
	if oldest["i"] != finishes-extensionScheduleRunKeep {
		t.Errorf("oldest kept record i=%d, want %d", oldest["i"], finishes-extensionScheduleRunKeep)
	}
}

func TestExtensionScheduleDelete(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	deletedA := ExtensionScheduleKey{Extension: "ext-delete", Contribution: "job-1"}
	deletedB := ExtensionScheduleKey{Extension: "ext-delete", Contribution: "job-2"}
	kept := ExtensionScheduleKey{Extension: "ext-keep", Contribution: "job-1"}
	installed := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	for _, key := range []ExtensionScheduleKey{deletedA, deletedB, kept} {
		armExtensionSchedule(t, d, key, installed, "every:30", installed.Add(30*time.Minute))
	}

	if err := d.DeleteExtensionSchedules(ctx, "ext-delete"); err != nil {
		t.Fatal(err)
	}
	rows, err := d.ExtensionSchedules(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows after delete: %d, want 1: %+v", len(rows), rows)
	}
	if rows[0].Extension != kept.Extension || rows[0].Contribution != kept.Contribution {
		t.Fatalf("remaining row %+v, want %+v", rows[0].ExtensionScheduleKey, kept)
	}
	// Deleting an extension with no rows is not an error.
	if err := d.DeleteExtensionSchedules(ctx, "ext-delete"); err != nil {
		t.Fatalf("delete absent extension: %v", err)
	}
}
