package extmgr

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
)

// The Postgres-backed runner tests (#13402, slice T13402-9) exercise the real *db.DB lease store with two
// schedulers on one database and the crash/lease-expiry path. They skip without PERSONA_TEST_DATABASE_URL; the
// extmgr TestMain's dbtest.Main points that variable at a throwaway migrated database for the test binary.

func schedulePGURL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PERSONA_TEST_DATABASE_URL not set")
	}
	return url
}

func openSchedulePG(t *testing.T) *db.DB {
	t.Helper()
	d, err := db.Open(context.Background(), schedulePGURL(t), db.ManagerSet)
	if err != nil {
		t.Fatalf("open schedule Postgres store: %v", err)
	}
	t.Cleanup(d.Close)
	return d
}

func schedulePGRow(t *testing.T, d *db.DB, key db.ExtensionScheduleKey) db.ExtensionScheduleRow {
	t.Helper()
	rows, err := d.ExtensionSchedules(context.Background(), key.Extension)
	if err != nil {
		t.Fatalf("list pg schedule rows for %s: %v", key.Extension, err)
	}
	for _, row := range rows {
		if row.Contribution == key.Contribution {
			return row
		}
	}
	t.Fatalf("pg schedule row %+v not found", key)
	return db.ExtensionScheduleRow{}
}

func schedulePGRecordCount(t *testing.T, row db.ExtensionScheduleRow) int {
	t.Helper()
	var records []json.RawMessage
	if err := json.Unmarshal(row.Runs, &records); err != nil {
		t.Fatalf("unmarshal pg runs %s: %v", row.Runs, err)
	}
	return len(records)
}

// schedulePGExec runs raw SQL against the test database through a short-lived connection (the db.DB pool is
// unexported); used to place rows at deterministic clock states such as a due next_due or an expired lease.
func schedulePGExec(t *testing.T, query string, args ...any) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, schedulePGURL(t))
	if err != nil {
		t.Fatalf("connect raw pg for exec: %v", err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, query, args...); err != nil {
		t.Fatalf("pg exec %q: %v", query, err)
	}
}

// schedulePGFakeCall is the injected schedule.run transport for PG runner tests.
func schedulePGFakeCall(calls *[]wire.ScheduleRunParams, mu *sync.Mutex) scheduleCallFunc {
	return func(_ context.Context, _ *hubExtension, p wire.ScheduleRunParams) error {
		mu.Lock()
		*calls = append(*calls, p)
		mu.Unlock()
		return nil
	}
}

// TestSchedulePGTwoSchedulersOncePerRun is the database counterpart of
// TestScheduleTwoSchedulersSharedStoreOncePerRun: two schedulers share one *db.DB and drive the 20 jobs declared by
// the three race fixture packages with an injected call func. The row lock and lease token make the two claimants
// serialize, so every run id is dispatched exactly once.
func TestSchedulePGTwoSchedulersOncePerRun(t *testing.T) {
	d := openSchedulePG(t)
	ctx := context.Background()
	const n = scheduleRaceJobCount

	h, _ := extensionTestHub(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	logPath := filepath.Join(t.TempDir(), "pg-race-run-log")
	for _, dir := range scheduleRacePackageDirs(t, logPath) {
		installForTest(t, h, dir)
	}

	mkScheduler := func() *scheduler {
		s := newScheduler(h)
		s.setStore(d)
		s.now = time.Now
		return s
	}
	s1, s2 := mkScheduler(), mkScheduler()
	h.schedules = s1
	s1.reconcile(ctx)
	s2.reconcile(ctx)
	if got := len(s1.jobs); got != n {
		t.Fatalf("s1 jobs = %d, want %d", got, n)
	}
	if got := len(s2.jobs); got != n {
		t.Fatalf("s2 jobs = %d, want %d", got, n)
	}
	// The reconciles armed next_due = now + cadence; force every row due on the database clock.
	schedulePGExec(t, `UPDATE extension_schedules SET next_due = now() - interval '1 second'`)

	var callMu sync.Mutex
	var calls []wire.ScheduleRunParams
	fakeCall := schedulePGFakeCall(&calls, &callMu)
	s1.call = fakeCall
	s2.call = fakeCall

	driverDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(2 * time.Millisecond)
		defer ticker.Stop()
		deadline := time.Now().Add(30 * time.Second)
		for {
			s1.runDue(ctx)
			s2.runDue(ctx)
			callMu.Lock()
			got := len(calls)
			callMu.Unlock()
			if got == n && s1.scheduleInflight() == 0 && s2.scheduleInflight() == 0 {
				close(driverDone)
				return
			}
			if time.Now().After(deadline) {
				close(driverDone)
				return
			}
			select {
			case <-ticker.C:
			}
		}
	}()
	waitScheduleTestDone(t, driverDone, "two PG schedulers driving 20 occurrences")

	callMu.Lock()
	gotCalls := append([]wire.ScheduleRunParams(nil), calls...)
	callMu.Unlock()
	if len(gotCalls) != n {
		t.Fatalf("PG injected calls = %d, want %d", len(gotCalls), n)
	}
	seen := make(map[string]int, n)
	for _, p := range gotCalls {
		seen[p.Run]++
		if p.Attempt != 1 || p.Language != "en" || p.TimeZone != "UTC" || p.Contribution == "" {
			t.Fatalf("PG dispatch params wrong: %+v", p)
		}
	}
	if len(seen) != n {
		t.Fatalf("distinct PG run ids = %d, want %d", len(seen), n)
	}
	for runID, count := range seen {
		if count != 1 {
			t.Fatalf("PG run id %s dispatched %d times", runID, count)
		}
	}
	rows, err := d.ExtensionSchedules(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != n {
		t.Fatalf("PG rows = %d, want %d", len(rows), n)
	}
	for _, row := range rows {
		recs := scheduleDecodeRecords(t, row.Runs)
		if len(recs) != 1 || recs[0].Status != extwire.ExtensionScheduleRunStatusOk || recs[0].Attempt != 1 {
			t.Fatalf("PG row %s/%s history = %s", row.Extension, row.Contribution, row.Runs)
		}
	}
}

// A claimed occurrence whose manager dies without finishing (the claim is abandoned) and whose lease is then
// expired in SQL is discovered by the next claim as a crash: the crashed attempt is recorded interrupted, and a
// durable job is re-dispatched with the SAME run id at attempt 2.
func TestSchedulePGCrashExpiredLeaseRetriesSameRun(t *testing.T) {
	d := openSchedulePG(t)
	url := schedulePGURL(t)
	ctx := context.Background()
	key := db.ExtensionScheduleKey{Extension: "pg-crash-durable", Contribution: "job"}
	trig := scheduleTrigger{every: 5, durable: true}

	h, _ := extensionTestHub(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	s := newScheduler(h)
	s.setStore(d)
	s.now = time.Now
	h.schedules = s
	dir := scheduleRunPackageDir(t, key.Extension,
		`[{"id":"job","title":"Job","every_minutes":5,"durable":true}]`, scheduleRunFixtureOpts{})
	installForTest(t, h, dir)
	s.reconcile(ctx)
	schedulePGExec(t, `UPDATE extension_schedules SET next_due = now() - interval '1 minute'
		WHERE extension = $1 AND contribution = $2`, key.Extension, key.Contribution)

	// Simulate a manager that claimed the occurrence under token dead-token-1 and then crashed before Start/Finish.
	claimed, dispatch, err := d.ClaimExtensionSchedule(ctx, key, "dead-token-1", scheduleLease,
		planClaim(trig, time.UTC, newScheduleRunID))
	if err != nil || !dispatch {
		t.Fatalf("crash setup claim: dispatch=%v err=%v row=%+v", dispatch, err, claimed)
	}
	runID := claimed.RunID
	if runID == "" || claimed.Attempt != 1 || claimed.LeaseToken != "dead-token-1" {
		t.Fatalf("crash setup claim row wrong: %+v", claimed)
	}

	// Expire the lease on the database clock, exactly as the three-minute lease does after a crash.
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("connect raw pg: %v", err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `UPDATE extension_schedules SET lease_until = now() - interval '1 second'
		WHERE extension = $1 AND contribution = $2`, key.Extension, key.Contribution); err != nil {
		t.Fatalf("expire lease in SQL: %v", err)
	}

	var callMu sync.Mutex
	var calls []wire.ScheduleRunParams
	s.call = schedulePGFakeCall(&calls, &callMu)

	s.runDue(ctx)
	waitLong(t, "the expired-lease crash record and durable redispatch", func() bool {
		row := schedulePGRow(t, d, key)
		return schedulePGRecordCount(t, row) >= 2 && row.LeaseToken == "" && s.scheduleInflight() == 0
	})

	row := schedulePGRow(t, d, key)
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 2 {
		t.Fatalf("crash row history = %s", row.Runs)
	}
	// Newest first: the redispatch's ok finish (attempt 2), then the crash record for attempt 1.
	okRec, crashRec := recs[0], recs[1]
	if okRec.Run != extwire.ExtensionScheduleRunID(runID) || okRec.Attempt != 2 ||
		okRec.Status != extwire.ExtensionScheduleRunStatusOk {
		t.Fatalf("redispatch record = %+v, want ok attempt 2 of %s", okRec, runID)
	}
	if crashRec.Run != extwire.ExtensionScheduleRunID(runID) || crashRec.Attempt != 1 ||
		crashRec.Status != extwire.ExtensionScheduleRunStatusInterrupted || crashRec.SkipReason != "" {
		t.Fatalf("crash record = %+v, want interrupted attempt 1 of %s", crashRec, runID)
	}
	// The crashed manager never stamped a start or a finish, so the crash record carries no timing (the outage
	// length must not be fabricated).
	if !crashRec.Started.IsZero() || !crashRec.Finished.IsZero() || crashRec.StartDelayMs != nil || crashRec.DurationMs != nil {
		t.Fatalf("crash record must omit timing: %+v", crashRec)
	}

	callMu.Lock()
	gotCalls := append([]wire.ScheduleRunParams(nil), calls...)
	callMu.Unlock()
	if len(gotCalls) != 1 {
		t.Fatalf("redispatch calls = %d, want 1", len(gotCalls))
	}
	if gotCalls[0].Run != runID || gotCalls[0].Attempt != 2 {
		t.Fatalf("redispatch params = %+v, want run %s attempt 2", gotCalls[0], runID)
	}
}

// TestSchedulePGStartFenceLostAfterDeleteMakesNoCall is the database counterpart of
// TestScheduleRunStartFenceLostAfterDeleteMakesNoCall: the claim takes the lease on the real
// extension_schedules row, then a rename/uninstall deletes the row before Start stamps the fence.
// The dispatch must not call schedule.run and its token-fenced finalize writes nothing.
func TestSchedulePGStartFenceLostAfterDeleteMakesNoCall(t *testing.T) {
	d := openSchedulePG(t)
	ctx := context.Background()
	key := db.ExtensionScheduleKey{Extension: "pg-fence-delete", Contribution: "job"}

	h, _ := extensionTestHub(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	s := newScheduler(h)
	s.now = time.Now
	h.schedules = s
	dir := scheduleRunPackageDir(t, key.Extension,
		`[{"id":"job","title":"Job","every_minutes":5}]`, scheduleRunFixtureOpts{})
	installForTest(t, h, dir)
	s.setStore(d)
	s.reconcile(ctx)
	schedulePGExec(t, `UPDATE extension_schedules SET next_due = now() - interval '1 second'
		WHERE extension = $1 AND contribution = $2`, key.Extension, key.Contribution)

	race := &scheduleStartHookStore{
		scheduleStore: d,
		beforeStart: func(k db.ExtensionScheduleKey, _ string) {
			if err := d.DeleteExtensionSchedules(ctx, k.Extension); err != nil {
				t.Errorf("delete race row in PG: %v", err)
			}
		},
	}
	s.setStore(race)
	var calls atomic.Int32
	s.call = func(context.Context, *hubExtension, wire.ScheduleRunParams) error {
		calls.Add(1)
		return nil
	}

	s.runDue(ctx)
	waitScheduleDispatchIdle(t, s, race)

	if calls.Load() != 0 {
		t.Fatalf("the stale PG dispatch called schedule.run %d times after the row was deleted", calls.Load())
	}
	rows, err := d.ExtensionSchedules(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Extension == key.Extension && row.Contribution == key.Contribution {
			t.Fatalf("the deleted PG row was resurrected by the stale dispatch: %+v", row)
		}
	}
}

// TestSchedulePGLeaseExpiredBeforeStartReclaimedNoOverlap is the Postgres counterpart of the mem two-scheduler B1
// regression: scheduler A's Start is gated after its claim; the lease is expired in SQL and scheduler B reclaims the
// durable occurrence (crash attempt 1, dispatch attempt 2) before A's Start proceeds. A's Start then fails the
// database-clock liveness predicate and A's fenced Finish is a no-op (token lost). Exactly the attempt-2 call happens
// and the overlap detector never sees two concurrent calls for one run.
func TestSchedulePGLeaseExpiredBeforeStartReclaimedNoOverlap(t *testing.T) {
	d := openSchedulePG(t)
	url := schedulePGURL(t)
	ctx := context.Background()
	key := db.ExtensionScheduleKey{Extension: "pg--b1-reclaim", Contribution: "job"}

	h, _ := extensionTestHub(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	s1 := newScheduler(h)
	s1.now = time.Now
	h.schedules = s1
	dir := scheduleRunPackageDir(t, key.Extension,
		`[{"id":"job","title":"Job","every_minutes":5,"durable":true}]`, scheduleRunFixtureOpts{})
	installForTest(t, h, dir)
	s1.setStore(d)
	s1.reconcile(ctx)
	schedulePGExec(t, `UPDATE extension_schedules SET next_due = now() - interval '1 second'
		WHERE extension = $1 AND contribution = $2`, key.Extension, key.Contribution)
	s2 := newScheduler(h)
	s2.setStore(d)
	s2.now = time.Now
	s2.reconcile(ctx)

	detector := newScheduleOverlapDetector()
	var callMu sync.Mutex
	var callHistory []string // "attempt:<n>" in call order
	mkCall := func(s *scheduler) scheduleCallFunc {
		return func(_ context.Context, _ *hubExtension, p wire.ScheduleRunParams) error {
			leave := detector.enter(p.Run)
			defer leave()
			callMu.Lock()
			callHistory = append(callHistory, fmt.Sprintf("%s:attempt:%d", p.Run, p.Attempt))
			callMu.Unlock()
			return nil
		}
	}
	s1.call = mkCall(s1)
	s2.call = mkCall(s2)

	// Gate A inside Start: signal entered, then wait for the driver to expire the lease and let B reclaim.
	startEntered := make(chan struct{}, 1)
	releaseAStart := make(chan struct{})
	var releaseOnce sync.Once
	race := &scheduleStartHookStore{
		scheduleStore: d,
		beforeStart: func(k db.ExtensionScheduleKey, tokenA string) {
			select {
			case startEntered <- struct{}{}:
			default:
			}
			<-releaseAStart
		},
	}
	s1.setStore(race)

	// Drive A's runDue in a goroutine: it claims token A and its dispatch blocks in the Start hook.
	go s1.runDue(ctx)
	select {
	case <-startEntered:
	case <-time.After(10 * time.Second):
		t.Fatal("scheduler A's Start hook never entered")
	}

	// Expire A's lease on the DB clock and run B's due pass: B claims the expired row as the crash path
	// (attempt 1 interrupted, attempt 2 dispatched under token B). B's call runs to completion.
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("connect raw pg: %v", err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `UPDATE extension_schedules SET lease_until = now() - interval '1 second'
		WHERE extension = $1 AND contribution = $2`, key.Extension, key.Contribution); err != nil {
		t.Fatalf("expire A lease in SQL: %v", err)
	}
	s2.runDue(ctx)
	waitLong(t, "scheduler B's attempt-2 dispatch to finish", func() bool { return s2.scheduleInflight() == 0 })

	// Release A's gated Start: its underlying Start now refuses the expired/wrong-token fence; A finalizes uncalled
	// and its Finish is fenced out by B's token.
	releaseOnce.Do(func() { close(releaseAStart) })
	waitScheduleDispatchIdle(t, s1, race)

	if got := detector.maxOverlap(); got > 1 {
		t.Fatalf("overlap detector saw %d concurrent calls for one run, want at most 1", got)
	}
	callMu.Lock()
	history := append([]string(nil), callHistory...)
	callMu.Unlock()
	if len(history) != 1 || !containsSuffix(history[0], ":attempt:2") {
		t.Fatalf("call history = %v, want exactly the reclaimed attempt-2 call", history)
	}
	row := schedulePGRow(t, d, key)
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 2 {
		t.Fatalf("b1 reclaim history = %s", row.Runs)
	}
	// Newest first: B's ok attempt 2, then the crash record for A's attempt 1 written by B's claim.
	if recs[0].Attempt != 2 || recs[0].Status != extwire.ExtensionScheduleRunStatusOk {
		t.Fatalf("newest record = %+v, want ok attempt 2", recs[0])
	}
	if recs[1].Attempt != 1 || recs[1].Status != extwire.ExtensionScheduleRunStatusInterrupted {
		t.Fatalf("older record = %+v, want interrupted attempt 1", recs[1])
	}
}

func containsSuffix(s, suffix string) bool {
	return len(s) >= len(suffix) && s[len(s)-len(suffix):] == suffix
}

// TestSchedulePGDurableRetryFencedAcrossOffOnBoundary is the Postgres counterpart of
// TestScheduleRunDurableRetryFencedAcrossOffOnBoundary: the same Finish-gated disable→enable→reconcile sequence
// against the real extension_schedules table. The opMu atomic tail serializes the final generation recheck and
// the token-fenced Finish with the change hook's Pause and reconcile's Arm; the re-arm from the current instant
// wins over the stale finished+30 s retry and the discarded run is never redispatched at attempt 2.
func TestSchedulePGDurableRetryFencedAcrossOffOnBoundary(t *testing.T) {
	d := openSchedulePG(t)
	ctx := context.Background()
	const id = "pg-or2-offon-fence"
	key := db.ExtensionScheduleKey{Extension: id, Contribution: "job"}

	h, _ := extensionTestHub(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	s := newScheduler(h)
	s.now = time.Now
	h.schedules = s

	gate := &scheduleFinishGateStore{
		scheduleStore: d,
		entered:       make(chan struct{}),
		release:       make(chan struct{}),
	}
	s.setStore(gate)
	dir := scheduleRunPackageDir(t, id,
		`[{"id":"job","title":"Job","every_minutes":5,"durable":true}]`, scheduleRunFixtureOpts{})
	installForTest(t, h, dir)
	s.reconcile(ctx)
	schedulePGExec(t, `UPDATE extension_schedules SET next_due = now() - interval '1 minute'
		WHERE extension = $1 AND contribution = $2`, key.Extension, key.Contribution)

	var callMu sync.Mutex
	var calls []wire.ScheduleRunParams
	s.call = func(_ context.Context, _ *hubExtension, p wire.ScheduleRunParams) error {
		callMu.Lock()
		calls = append(calls, p)
		n := len(calls)
		callMu.Unlock()
		if n == 1 {
			return rpc.ErrDropped
		}
		return nil
	}

	s.runDue(ctx)
	select {
	case <-gate.entered:
	case <-time.After(15 * time.Second):
		t.Fatal("the PG dispatch never entered the gated Finish")
	}
	if s.opMu.TryLock() {
		s.opMu.Unlock()
		t.Fatal("the PG Finish tail must hold s.opMu across the generation recheck and the Finish write")
	}
	firstRunID := schedulePGRow(t, d, key).RunID
	if firstRunID == "" {
		t.Fatal("the gated PG row must carry the claimed run id")
	}

	toggleErr := make(chan error, 1)
	go func() {
		if err := h.extensions.reg.SetEnabled(ctx, id, false, "test"); err != nil {
			toggleErr <- err
			return
		}
		if err := h.extensions.reg.SetEnabled(ctx, id, true, "test"); err != nil {
			toggleErr <- err
			return
		}
		s.reconcile(ctx)
		toggleErr <- nil
	}()
	close(gate.release)
	select {
	case err := <-toggleErr:
		if err != nil {
			t.Fatalf("PG off/on/reconcile sequence: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the PG disable→enable→reconcile sequence did not complete after releasing the gate")
	}
	waitLong(t, "the PG fenced first dispatch to release its slot", func() bool { return s.scheduleInflight() == 0 })

	row := schedulePGRow(t, d, key)
	if !row.PausedAt.IsZero() {
		t.Fatalf("the PG re-armed row must be unpaused: %+v", row)
	}
	// The reconcile armed next_due at the scheduler's current instant + 5 minutes; allow clock/ scheduling skew.
	if row.NextDue.Before(time.Now().Add(4*time.Minute)) || row.NextDue.After(time.Now().Add(6*time.Minute)) {
		t.Fatalf("PG re-arm next_due=%v, want about now+5m; the stale finished+30s pointer must not win", row.NextDue)
	}
	if row.RunID != "" || row.Attempt != 0 {
		t.Fatalf("the discarded PG run must not stay open after the re-arm: run=%q attempt=%d", row.RunID, row.Attempt)
	}

	// Force the re-armed pointer due on the database clock and run the next pass: a fresh run id at attempt 1.
	schedulePGExec(t, `UPDATE extension_schedules SET next_due = now() - interval '1 second'
		WHERE extension = $1 AND contribution = $2`, key.Extension, key.Contribution)
	s.runDue(ctx)
	waitLong(t, "the PG fresh re-armed run to record", func() bool {
		r := schedulePGRow(t, d, key)
		return schedulePGRecordCount(t, r) >= 2 && r.LeaseToken == "" && s.scheduleInflight() == 0
	})

	callMu.Lock()
	gotCalls := append([]wire.ScheduleRunParams(nil), calls...)
	callMu.Unlock()
	if len(gotCalls) != 2 {
		t.Fatalf("PG schedule.run calls = %d, want 2 (the discarded attempt 1 and the fresh re-armed attempt 1)", len(gotCalls))
	}
	if string(gotCalls[0].Run) != firstRunID || gotCalls[0].Attempt != 1 {
		t.Fatalf("PG first call = run %q attempt %d, want the discarded run %s attempt 1",
			gotCalls[0].Run, gotCalls[0].Attempt, firstRunID)
	}
	if string(gotCalls[1].Run) == firstRunID || gotCalls[1].Attempt != 1 {
		t.Fatalf("PG re-armed call = run %q attempt %d, want a fresh run attempt 1 (discarded run %s)",
			gotCalls[1].Run, gotCalls[1].Attempt, firstRunID)
	}
	row = schedulePGRow(t, d, key)
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 2 {
		t.Fatalf("PG history = %s, want the two attempt-1 records", row.Runs)
	}
	if string(recs[0].Run) != gotCalls[1].Run || recs[0].Attempt != 1 ||
		recs[0].Status != extwire.ExtensionScheduleRunStatusOk {
		t.Fatalf("PG newest record = %+v, want the fresh re-armed run ok attempt 1", recs[0])
	}
	if recs[1].Run != extwire.ExtensionScheduleRunID(firstRunID) || recs[1].Attempt != 1 ||
		recs[1].Status != extwire.ExtensionScheduleRunStatusInterrupted {
		t.Fatalf("PG older record = %+v, want the discarded run interrupted attempt 1", recs[1])
	}
}
