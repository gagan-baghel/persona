package extmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	pserve "github.com/nwverse/persona/server/internal/extension/serve"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
)

// serveScheduleRunForTest is the PERSONA_TEST_PLUGIN=schedule fixture for the T9 runner tests (#13402). It serves
// the schedule namespace's run method exactly as a real extension program would: every params JSON object is appended
// as one line to SCHEDULE_RUN_LOG. Behavior is keyed by the contribution id so the runner's outcome and retry paths
// are exercised through the real process protocol without product test knobs:
//
//   - "fail": returns a coded RPC error with code "quota" and a message carrying a private marker the stored record
//     must never contain;
//   - "exit": appends the call and exits the process mid-run, so the host sees a dropped transport (interrupted);
//   - "slow": appends and sleeps SCHEDULE_RUN_SLOW_MS milliseconds (default 45 s, past the host's 30 s call timeout);
//   - every other id: answers the empty ScheduleRunResult.
//
// When SCHEDULE_RUN_START_LOG is set, the process writes one start marker as soon as it serves, letting the on_call
// wake test prove the run started a program that install left stopped.
func serveScheduleRunForTest() {
	logPath := os.Getenv("SCHEDULE_RUN_LOG")
	startLog := os.Getenv("SCHEDULE_RUN_START_LOG")
	slowMS := 45000
	if v := os.Getenv("SCHEDULE_RUN_SLOW_MS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			slowMS = n
		}
	}
	var writeMu sync.Mutex
	appendLine := func(path string, line []byte) {
		if path == "" {
			return
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return
		}
		_, _ = f.Write(append(append([]byte{}, line...), '\n'))
		_ = f.Close()
	}
	if startLog != "" {
		appendLine(startLog, []byte(`{"event":"schedule-fixture-start"}`))
	}
	_ = pserve.Serve(context.Background(), os.Stdin, os.Stdout, pserve.Program{
		ID:      os.Getenv("SCHEDULE_FIXTURE_ID"),
		Version: "1.0.0",
		Namespaces: map[string]pserve.Handler{"schedule": func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			if method != "run" {
				return nil, pserve.UnknownMethod(method)
			}
			appendLine(logPath, params)
			switch pserve.Contribution(params) {
			case "fail":
				return nil, &ext.Error{Code: "quota", Message: "quota exhausted: PRIVATE-FIXTURE-DETAIL"}
			case "exit":
				// The params line is closed before the exit, so the test's log sees the attempt.
				os.Exit(1)
			case "slow":
				timer := time.NewTimer(time.Duration(slowMS) * time.Millisecond)
				defer timer.Stop()
				select {
				case <-timer.C:
				case <-ctx.Done():
				}
				return map[string]any{}, nil
			default:
				return map[string]any{}, nil
			}
			// The "exit" case terminates the process; this unreachable return keeps the handler's result shape.
			return nil, nil
		}},
	})
}

// scheduleRunFixtureOpts configures the PERSONA_TEST_PLUGIN=schedule package written by scheduleRunPackageDir.
type scheduleRunFixtureOpts struct {
	// Log is SCHEDULE_RUN_LOG: the file every schedule.run params line is appended to.
	Log string
	// StartLog is SCHEDULE_RUN_START_LOG: an optional process-start marker file.
	StartLog string
	// SlowMS is SCHEDULE_RUN_SLOW_MS (the "slow" contribution's sleep).
	SlowMS string
	// Activation is the manifest activation_events; defaults to on_startup and on_call.
	Activation []string
}

// scheduleRunPackageDir writes an installable package whose RPC program is the test binary under
// PERSONA_TEST_PLUGIN=schedule. schedulesJSON is the raw contributes.schedules array. It returns the package dir.
func scheduleRunPackageDir(t *testing.T, id, schedulesJSON string, opts scheduleRunFixtureOpts) string {
	t.Helper()
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	activation := opts.Activation
	if len(activation) == 0 {
		activation = []string{"on_startup", "on_call"}
	}
	env := map[string]string{"SCHEDULE_FIXTURE_ID": id}
	if opts.Log != "" {
		env["SCHEDULE_RUN_LOG"] = opts.Log
	}
	if opts.StartLog != "" {
		env["SCHEDULE_RUN_START_LOG"] = opts.StartLog
	}
	if opts.SlowMS != "" {
		env["SCHEDULE_RUN_SLOW_MS"] = opts.SlowMS
	}
	envJSON, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	activationJSON, err := json.Marshal(activation)
	if err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Sprintf(`{"manifest_version":1,"id":%q,"name":"Schedule run %s","version":"1.0.0",
		"engines":{"extension_protocol":1},"activation_events":%s,
		"runtime":{"command":{%q:"schedule"},"env":%s},
		"contributes":{"schedules":%s}}`,
		id, id, activationJSON, runtime.GOOS+"-"+runtime.GOARCH, envJSON, schedulesJSON)
	if err := os.WriteFile(filepath.Join(dir, extension.ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	wrapper := fmt.Sprintf("#!/bin/sh\nPERSONA_TEST_PLUGIN=schedule exec %q \"$@\"\n", self)
	if err := os.WriteFile(filepath.Join(dir, "schedule"), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// readScheduleRunLog decodes the fixture's params log into one ScheduleRunParams per non-marker line. A missing
// file means no call was made.
func readScheduleRunLog(t *testing.T, path string) []wire.ScheduleRunParams {
	t.Helper()
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("read schedule run log %s: %v", path, err)
	}
	var out []wire.ScheduleRunParams
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var p wire.ScheduleRunParams
		if err := json.Unmarshal([]byte(line), &p); err != nil {
			t.Fatalf("decode fixture log line %q: %v", line, err)
		}
		if p.Run == "" {
			// A fixture marker line (for example the start marker) is not a call.
			continue
		}
		out = append(out, p)
	}
	return out
}

// scheduleDecodeRecords decodes a row's newest-first runs history.
func scheduleDecodeRecords(t *testing.T, runs json.RawMessage) []extwire.ExtensionScheduleRun {
	t.Helper()
	var records []extwire.ExtensionScheduleRun
	if err := json.Unmarshal(runs, &records); err != nil {
		t.Fatalf("decode run records %s: %v", string(runs), err)
	}
	return records
}

// scheduleInflight reports the scheduler's current dispatch slot count.
func (s *scheduler) scheduleInflight() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.inflight)
}

// waitScheduleRowRecords waits until the key's row holds at least n records, has no live lease and no dispatch slot
// is still finishing, then returns the fresh row copy.
func waitScheduleRowRecords(t *testing.T, s *scheduler, mem *memScheduleStore, key db.ExtensionScheduleKey, n int) db.ExtensionScheduleRow {
	t.Helper()
	var row db.ExtensionScheduleRow
	waitLong(t, fmt.Sprintf("schedule %s/%s run records (want %d)", key.Extension, key.Contribution, n), func() bool {
		row = memScheduleRow(t, mem, key)
		return memScheduleRecordCount(t, row) >= n && row.LeaseToken == "" && s.scheduleInflight() == 0
	})
	return memScheduleRow(t, mem, key)
}

// forceMemScheduleNextDue rewrites a mem row's next_due directly so a test can place an occurrence at an arbitrary
// instant without waiting for the rule's cadence.
func forceMemScheduleNextDue(mem *memScheduleStore, key db.ExtensionScheduleKey, at time.Time) {
	mem.mu.Lock()
	defer mem.mu.Unlock()
	row, ok := mem.rows[key]
	if !ok {
		panic(fmt.Sprintf("force next_due: no row %+v", key))
	}
	row.NextDue = at
}

// bindScheduleFixture installs the real PERSONA_TEST_PLUGIN=schedule package declaring schedulesJSON (a single job
// in the fence tests) through the manager routes and runs one reconcile, so the scheduler binds the job through the
// real registry settings epoch and the row is armed in the scheduler's injected store. It returns the row key (the
// extension id and the first declared schedule item's id). Tests that inject s.call still get the real registry slot
// and runtime target; only the transport is replaced.
func bindScheduleFixture(t *testing.T, h *Manager, s *scheduler, id, schedulesJSON string,
	opts scheduleRunFixtureOpts) db.ExtensionScheduleKey {
	t.Helper()
	var items []map[string]any
	if err := json.Unmarshal([]byte(schedulesJSON), &items); err != nil || len(items) == 0 {
		t.Fatalf("bindScheduleFixture schedules JSON must be a non-empty array: %v", err)
	}
	cid, _ := items[0]["id"].(string)
	if cid == "" {
		t.Fatalf("bindScheduleFixture first schedule item has no id: %s", schedulesJSON)
	}
	dir := scheduleRunPackageDir(t, id, schedulesJSON, opts)
	installForTest(t, h, dir)
	s.reconcile(context.Background())
	return scheduleKey(id, cid)
}

// scheduleBoundEpoch reads the bound job's settings epoch from the scheduler map.
func scheduleBoundEpoch(t *testing.T, s *scheduler, key db.ExtensionScheduleKey) uint64 {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	job, ok := s.jobs[key]
	if !ok {
		t.Fatalf("scheduler has no bound job %+v", key)
	}
	return job.epoch
}

// scheduleManifestDeclares reports whether m's effective schedules point still declares the contribution id (test
// precondition helper; the production fence uses scheduleJobsOf/sameScheduleJob).
func scheduleManifestDeclares(m *extension.Manifest, id string) bool {
	if m == nil {
		return false
	}
	for _, item := range m.Schedules() {
		if item.ID.String() == id {
			return true
		}
	}
	return false
}

// scheduleMemRecordTotal counts every stored run record across the mem store (safe to call from a driver goroutine).
func scheduleMemRecordTotal(mem *memScheduleStore) int {
	rows, err := mem.ExtensionSchedules(context.Background(), "")
	if err != nil {
		return 0
	}
	total := 0
	for _, row := range rows {
		var records []json.RawMessage
		if json.Unmarshal(row.Runs, &records) == nil {
			total += len(records)
		}
	}
	return total
}

// A due interval job is dispatched exactly once with the full ScheduleRunParams, and its stored ok record carries
// the measured start delay and run time as separate numbers (design principle 7). The timing clock is the real wall
// clock here so the two numbers are actual measurements of the claim and the RPC, not the frozen test clock. The
// job uses the fixture's "slow" contribution with a short sleep so the run-time number is a real positive measurement
// (the same branch that, with its default 45 s sleep, would exceed the host call timeout).
func TestScheduleRunDueOkRecordsLatency(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	mem := newMemScheduleStore(time.Now)
	s := newScheduler(h)
	s.setStore(mem)
	s.now = time.Now
	h.schedules = s

	logPath := filepath.Join(t.TempDir(), "run-log")
	const id = "sched-run-ok"
	dir := scheduleRunPackageDir(t, id, `[{"id":"slow","title":"Slow job","every_minutes":5}]`,
		scheduleRunFixtureOpts{Log: logPath, SlowMS: "25"})
	installForTest(t, h, dir)

	hp := h.extensions.get(id)
	if hp == nil || hp.proc == nil {
		t.Fatal("schedule run fixture program was not started")
	}
	readyCtx, readyCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer readyCancel()
	if err := hp.proc.Wait(readyCtx); err != nil {
		state, why := hp.proc.Status()
		t.Fatalf("schedule run fixture did not become ready: %v; state=%s why=%q", err, state, why)
	}

	ctx := context.Background()
	s.reconcile(ctx)
	key := scheduleKey(id, "slow")
	// The arm set next_due to now + 5 minutes; force the occurrence due now.
	forceMemScheduleNextDue(mem, key, time.Now().Add(-time.Millisecond))

	s.runDue(ctx)
	row := waitScheduleRowRecords(t, s, mem, key, 1)
	rawRecords := mustRawRecords(t, row.Runs)
	records := scheduleDecodeRecords(t, row.Runs)
	if len(records) != 1 {
		t.Fatalf("history has %d records: %s", len(records), row.Runs)
	}
	rec := records[0]
	if rec.Status != extwire.ExtensionScheduleRunStatusOk || rec.Attempt != 1 {
		t.Fatalf("record = %+v, want ok attempt 1", rec)
	}
	if rec.StartDelayMs == nil || rec.DurationMs == nil {
		t.Fatalf("ok record must carry start_delay_ms and duration_ms: %+v", rec)
	}
	if *rec.DurationMs < 20 {
		t.Fatalf("duration_ms = %d, want at least the 25 ms fixture sleep", *rec.DurationMs)
	}
	t.Logf("measured schedule run %s: start delay %d ms, run time %d ms", rec.Run, *rec.StartDelayMs, *rec.DurationMs)
	scheduleAssertNoStatusText(t, rawRecords[0])

	params := readScheduleRunLog(t, logPath)
	if len(params) != 1 {
		t.Fatalf("fixture received %d schedule.run calls, want 1: %v", len(params), params)
	}
	p := params[0]
	if p.Contribution != "slow" || p.Run != string(rec.Run) || p.Attempt != 1 ||
		p.Language != "en" || p.TimeZone != "UTC" {
		t.Fatalf("dispatch params = %+v; record run = %q", p, rec.Run)
	}
	if p.Due.IsZero() {
		t.Fatal("params.due must be set")
	}
}

// An on_call-only program is left stopped by install and is started by the schedule.run call itself: the fixture's
// start marker appears only after the run, and the call reaches its handler with attempt 1.
func TestScheduleRunWakesOnCallProgram(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	s, mem, clk := newTestScheduleScheduler(t, h)

	logPath := filepath.Join(t.TempDir(), "run-log")
	startPath := filepath.Join(t.TempDir(), "start-log")
	const id = "sched-run-oncall"
	dir := scheduleRunPackageDir(t, id, `[{"id":"water","title":"Water","every_minutes":5}]`, scheduleRunFixtureOpts{
		Log:        logPath,
		StartLog:   startPath,
		Activation: []string{"on_call"},
	})
	installForTest(t, h, dir)

	hp := h.extensions.get(id)
	if hp == nil || hp.proc == nil {
		t.Fatal("on_call fixture proc was not created")
	}
	if state, _ := hp.proc.Status(); state != host.StateStopped {
		t.Fatalf("an on_call-only program must stay stopped until a call; state=%q", state)
	}
	if _, err := os.Stat(startPath); !os.IsNotExist(err) {
		t.Fatalf("on_call fixture started before the run: stat err=%v", err)
	}

	ctx := context.Background()
	s.reconcile(ctx)
	key := scheduleKey(id, "water")
	clk.advance(5 * time.Minute)
	s.runDue(ctx)
	row := waitScheduleRowRecords(t, s, mem, key, 1)
	if recs := scheduleDecodeRecords(t, row.Runs); recs[0].Status != extwire.ExtensionScheduleRunStatusOk {
		t.Fatalf("on_call run record = %+v", recs[0])
	}
	waitLong(t, "the on_call fixture process start marker", func() bool {
		_, err := os.Stat(startPath)
		return err == nil
	})
	params := readScheduleRunLog(t, logPath)
	if len(params) != 1 || params[0].Contribution != "water" || params[0].Attempt != 1 {
		t.Fatalf("on_call fixture calls = %+v", params)
	}
	if !hp.proc.Ready() {
		t.Fatal("the on_call program must be ready after the run woke it")
	}
}

// A cron occurrence more than 30 minutes late is recorded skipped/missed by the claim and never calls the program;
// the pointer moves to the next cron match after now.
func TestScheduleRunCronLateSkippedMissed(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Timezone = func() string { return "UTC" }
	s, mem, _ := newTestScheduleScheduler(t, h) // the mem store keeps the frozen 2026-12-05 10:00 UTC clock

	logPath := filepath.Join(t.TempDir(), "run-log")
	const id = "sched-run-cron-late"
	dir := scheduleRunPackageDir(t, id, `[{"id":"digest","title":"Morning check","cron":"0 7 * * *"}]`,
		scheduleRunFixtureOpts{Log: logPath})
	installForTest(t, h, dir)

	ctx := context.Background()
	s.reconcile(ctx)
	key := scheduleKey(id, "digest")
	// The frozen clock is 2026-12-05 10:00 UTC; the armed pointer is the next 07:00 (tomorrow). Move the candidate
	// to today 07:00, three hours late: beyond scheduleCatchUp.
	late := time.Date(2026, 12, 5, 7, 0, 0, 0, time.UTC)
	forceMemScheduleNextDue(mem, key, late)

	s.runDue(ctx)
	waitLong(t, "the missed cron skip record", func() bool {
		row := memScheduleRow(t, mem, key)
		return memScheduleRecordCount(t, row) == 1 && s.scheduleInflight() == 0
	})
	row := memScheduleRow(t, mem, key)
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 1 {
		t.Fatalf("records = %s", row.Runs)
	}
	rec := recs[0]
	if rec.Status != extwire.ExtensionScheduleRunStatusSkipped || rec.SkipReason != extwire.ExtensionScheduleSkipReasonMissed || rec.Attempt != 1 {
		t.Fatalf("late cron record = %+v", rec)
	}
	if !rec.Started.IsZero() || rec.DurationMs != nil || rec.StartDelayMs != nil {
		t.Fatalf("a missed occurrence must carry no timing: %+v", rec)
	}
	if params := readScheduleRunLog(t, logPath); len(params) != 0 {
		t.Fatalf("a missed cron job must not be called: %+v", params)
	}
	wantNext := time.Date(2026, 12, 6, 7, 0, 0, 0, time.UTC)
	if !row.NextDue.Equal(wantNext) {
		t.Fatalf("next_due = %v, want next cron match %v", row.NextDue, wantNext)
	}
}

// Disabling the extension pauses its row and removes the job from the scheduler map, so runDue makes no call.
func TestScheduleRunDisabledMakesNoCall(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Timezone = func() string { return "UTC" }
	s, mem, clk := newTestScheduleScheduler(t, h)

	logPath := filepath.Join(t.TempDir(), "run-log")
	const id = "sched-run-disabled"
	dir := scheduleRunPackageDir(t, id, `[{"id":"water","title":"Water","every_minutes":5}]`,
		scheduleRunFixtureOpts{Log: logPath})
	installForTest(t, h, dir)
	ctx := context.Background()
	key := scheduleKey(id, "water")

	s.reconcile(ctx)
	clk.advance(5 * time.Minute)
	if err := h.extensions.reg.SetEnabled(ctx, id, false, "test"); err != nil {
		t.Fatal(err)
	}
	s.reconcile(ctx)
	paused := memScheduleRow(t, mem, key)
	if paused.PausedAt.IsZero() || !paused.NextDue.IsZero() {
		t.Fatalf("disabled job row not paused: %+v", paused)
	}
	s.runDue(ctx)
	if params := readScheduleRunLog(t, logPath); len(params) != 0 {
		t.Fatalf("a disabled extension's job was called: %+v", params)
	}
}

// A program-reported RPC error with a code is stored as failed with only the sanitized code; the error message text
// (which may contain private data) never reaches the record.
func TestScheduleRunFailedKeepsCodeOnly(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	s, mem, clk := newTestScheduleScheduler(t, h)

	logPath := filepath.Join(t.TempDir(), "run-log")
	const id = "sched-run-fail"
	dir := scheduleRunPackageDir(t, id, `[{"id":"fail","title":"Fail job","every_minutes":5}]`,
		scheduleRunFixtureOpts{Log: logPath})
	installForTest(t, h, dir)
	ctx := context.Background()
	key := scheduleKey(id, "fail")
	s.reconcile(ctx)
	clk.advance(5 * time.Minute)

	s.runDue(ctx)
	row := waitScheduleRowRecords(t, s, mem, key, 1)
	rawRecords := mustRawRecords(t, row.Runs)
	rec := scheduleDecodeRecord(t, rawRecords[0])
	if rec.Status != extwire.ExtensionScheduleRunStatusFailed || rec.ErrorCode != "quota" || rec.Attempt != 1 {
		t.Fatalf("failed record = %+v", rec)
	}
	for _, raw := range rawRecords {
		if bytes.Contains(raw, []byte("PRIVATE-FIXTURE-DETAIL")) || bytes.Contains(raw, []byte("quota exhausted")) {
			t.Fatalf("stored record must keep the code only, got %s", string(raw))
		}
	}
	scheduleAssertNoStatusText(t, rawRecords[0])
	params := readScheduleRunLog(t, logPath)
	if len(params) != 1 || params[0].Contribution != "fail" {
		t.Fatalf("fail fixture calls = %+v", params)
	}
}

// A non-durable job whose program exits mid-run is recorded interrupted and the occurrence is closed: the same run
// id is never dispatched again (the next cadence occurrence would mint a new id).
func TestScheduleRunNonDurableExitRecordsInterruptedOnce(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Timezone = func() string { return "UTC" }
	s, mem, clk := newTestScheduleScheduler(t, h)

	logPath := filepath.Join(t.TempDir(), "run-log")
	const id = "sched-run-exit"
	dir := scheduleRunPackageDir(t, id, `[{"id":"exit","title":"Exit job","every_minutes":5}]`,
		scheduleRunFixtureOpts{Log: logPath})
	installForTest(t, h, dir)
	ctx := context.Background()
	key := scheduleKey(id, "exit")
	s.reconcile(ctx)
	clk.advance(5 * time.Minute)

	s.runDue(ctx)
	row := waitScheduleRowRecords(t, s, mem, key, 1)
	recs := scheduleDecodeRecords(t, row.Runs)
	if recs[0].Status != extwire.ExtensionScheduleRunStatusInterrupted || recs[0].Attempt != 1 {
		t.Fatalf("exit record = %+v", recs[0])
	}
	if row.RunID != "" || row.Attempt != 0 || row.LeaseToken != "" {
		t.Fatalf("a non-durable interrupted occurrence must close the row: %+v", row)
	}
	params := readScheduleRunLog(t, logPath)
	if len(params) != 1 {
		t.Fatalf("exit fixture log calls = %d, want 1", len(params))
	}
	if params[0].Run != string(recs[0].Run) {
		t.Fatalf("logged run %q != record run %q", params[0].Run, recs[0].Run)
	}
	// The closed pointer is the next cadence slot (still ahead of the frozen clock), so another pass claims nothing.
	s.runDue(ctx)
	if got := readScheduleRunLog(t, logPath); len(got) != 1 {
		t.Fatalf("the interrupted occurrence was called again: %d calls", len(got))
	}
	if got := memScheduleRecordCount(t, memScheduleRow(t, mem, key)); got != 1 {
		t.Fatalf("history grew to %d records without a new occurrence", got)
	}
}

// A durable job interrupted by a dropped call is retried with the SAME run id and attempt 2 after the 30 s retry
// delay, then attempt 3; the third attempt closes the occurrence and there is never a fourth dispatch of it.
func TestScheduleRunDurableRetriesSameRunThreeAttempts(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	s, mem, clk := newTestScheduleScheduler(t, h)
	const id = "sched-durable-retry"
	key := bindScheduleFixture(t, h, s, id,
		`[{"id":"job","title":"Job","every_minutes":5,"durable":true}]`, scheduleRunFixtureOpts{})
	base := clk.now()
	forceMemScheduleNextDue(mem, key, base)

	var callMu sync.Mutex
	var calls []wire.ScheduleRunParams
	// Every attempt fails with a dropped transport, which scheduleOutcome classifies interrupted; planFinish then
	// schedules the durable retry. The fake records the exact params so the same run id and increasing attempts are
	// asserted through both the call log and the stored records.
	s.call = func(_ context.Context, _ *hubExtension, p wire.ScheduleRunParams) error {
		callMu.Lock()
		calls = append(calls, p)
		callMu.Unlock()
		return rpc.ErrDropped
	}
	ctx := context.Background()

	s.runDue(ctx)
	row := waitScheduleRowRecords(t, s, mem, key, 1)
	callMu.Lock()
	if len(calls) != 1 {
		callMu.Unlock()
		t.Fatalf("attempt 1 calls = %d", len(calls))
	}
	runID := calls[0].Run
	if calls[0].Attempt != 1 || calls[0].Contribution != "job" || calls[0].Language != "en" || calls[0].TimeZone != "UTC" {
		got := calls[0]
		callMu.Unlock()
		t.Fatalf("attempt 1 params = %+v", got)
	}
	callMu.Unlock()
	if want := base.Add(scheduleRetryAfter); !row.NextDue.Equal(want) {
		t.Fatalf("attempt 1 retry next_due = %v, want %v", row.NextDue, want)
	}
	if recs := scheduleDecodeRecords(t, row.Runs); recs[0].Run != extwire.ExtensionScheduleRunID(runID) ||
		recs[0].Status != extwire.ExtensionScheduleRunStatusInterrupted || recs[0].Attempt != 1 {
		t.Fatalf("attempt 1 record = %+v", recs[0])
	}

	// After the retry delay the same occurrence is claimed again with attempt 2 and the same run id.
	clk.advance(scheduleRetryAfter + time.Second)
	cycleNow := clk.now()
	s.runDue(ctx)
	row = waitScheduleRowRecords(t, s, mem, key, 2)
	callMu.Lock()
	if len(calls) != 2 || calls[1].Run != runID || calls[1].Attempt != 2 {
		got := append([]wire.ScheduleRunParams(nil), calls...)
		callMu.Unlock()
		t.Fatalf("attempt 2 calls = %+v (run %q)", got, runID)
	}
	callMu.Unlock()
	if want := cycleNow.Add(scheduleRetryAfter); !row.NextDue.Equal(want) {
		t.Fatalf("attempt 2 retry next_due = %v, want %v", row.NextDue, want)
	}

	// The third attempt is the last: its finish closes the occurrence.
	clk.advance(scheduleRetryAfter + time.Second)
	s.runDue(ctx)
	row = waitScheduleRowRecords(t, s, mem, key, 3)
	callMu.Lock()
	if len(calls) != 3 || calls[2].Run != runID || calls[2].Attempt != 3 {
		got := append([]wire.ScheduleRunParams(nil), calls...)
		callMu.Unlock()
		t.Fatalf("attempt 3 calls = %+v (run %q)", got, runID)
	}
	callMu.Unlock()
	if row.RunID != "" || row.Attempt != 0 || row.LeaseToken != "" {
		t.Fatalf("after attempt 3 the occurrence must close: %+v", row)
	}
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 3 {
		t.Fatalf("history = %d records", len(recs))
	}
	for i, wantAttempt := range []int{3, 2, 1} { // newest first
		if recs[i].Run != extwire.ExtensionScheduleRunID(runID) || recs[i].Attempt != wantAttempt ||
			recs[i].Status != extwire.ExtensionScheduleRunStatusInterrupted {
			t.Fatalf("record[%d] = %+v, want run %s attempt %d interrupted", i, recs[i], runID, wantAttempt)
		}
	}

	// The closed pointer (the cadence successor of the original due) is still ahead of the frozen clock, so repeated
	// passes claim nothing and no fourth attempt of this run exists.
	for range 3 {
		s.runDue(ctx)
	}
	callMu.Lock()
	gotCalls := len(calls)
	callMu.Unlock()
	if gotCalls != 3 {
		t.Fatalf("the durable occurrence was dispatched %d times, want exactly 3", gotCalls)
	}
}

// Cancelling the run's context while the call is in flight classifies the attempt interrupted and finishes it on a
// detached two-second context, leaving the row with no lease and the occurrence closed (non-durable here).
func TestScheduleRunCancelReleasesLeaseInterrupted(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	s, mem, clk := newTestScheduleScheduler(t, h)
	const id = "sched-cancel-lease"
	key := bindScheduleFixture(t, h, s, id,
		`[{"id":"job","title":"Job","every_minutes":5}]`, scheduleRunFixtureOpts{})
	base := clk.now()
	forceMemScheduleNextDue(mem, key, base)

	started := make(chan struct{}, 1)
	s.call = func(ctx context.Context, _ *hubExtension, _ wire.ScheduleRunParams) error {
		started <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	s.runDue(ctx)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the injected schedule.run call never started")
	}
	cancel()

	row := waitScheduleRowRecords(t, s, mem, key, 1)
	recs := scheduleDecodeRecords(t, row.Runs)
	if recs[0].Status != extwire.ExtensionScheduleRunStatusInterrupted || recs[0].Attempt != 1 {
		t.Fatalf("canceled run record = %+v", recs[0])
	}
	if row.LeaseToken != "" || row.RunID != "" {
		t.Fatalf("a canceled run must finish with no lease and a closed occurrence: %+v", row)
	}
}

// A mesh member's scheduler claims nothing and makes no call even when rows are due (design 7.8).
func TestScheduleRunMeshMemberMakesNoCall(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.isMemberNow.Store(true)
	s, mem, clk := newTestScheduleScheduler(t, h)
	const id = "sched-mesh-member"
	key := bindScheduleFixture(t, h, s, id,
		`[{"id":"job","title":"Job","every_minutes":5}]`, scheduleRunFixtureOpts{})
	base := clk.now()
	forceMemScheduleNextDue(mem, key, base)
	var calls atomic.Int32
	s.call = func(context.Context, *hubExtension, wire.ScheduleRunParams) error {
		calls.Add(1)
		return nil
	}

	s.runDue(context.Background())
	if calls.Load() != 0 {
		t.Fatalf("a mesh member dispatched %d schedule.run calls", calls.Load())
	}
	rows, err := mem.ExtensionSchedules(context.Background(), "")
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows = %+v err=%v", rows, err)
	}
	if rows[0].RunID != "" || rows[0].LeaseToken != "" || string(rows[0].Runs) != "[]" {
		t.Fatalf("a member must not claim or write the row: %+v", rows[0])
	}
}

// TestScheduleTwoSchedulersSharedStoreOncePerRun is the in-memory fence race: two schedulers (two simulated
// managers) share one memScheduleStore and both drive 20 forced occurrences through the real schedule fixture. The
// lease claim serializes the two claimants, so the fixture log contains each run id exactly once.
func TestScheduleTwoSchedulersSharedStoreOncePerRun(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	logPath := filepath.Join(t.TempDir(), "race-run-log")
	for _, dir := range scheduleRacePackageDirs(t, logPath) {
		installForTest(t, h, dir)
	}

	clk := &scheduleTestClock{t: time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)}
	mem := newMemScheduleStore(clk.now)
	s1 := newScheduler(h)
	s1.setStore(mem)
	s1.now = clk.now
	h.schedules = s1
	s2 := newScheduler(h)
	s2.setStore(mem)
	s2.now = clk.now

	ctx := context.Background()
	s1.reconcile(ctx)
	s2.reconcile(ctx)
	if got := len(s1.jobs); got != scheduleRaceJobCount {
		t.Fatalf("s1 jobs = %d, want %d", got, scheduleRaceJobCount)
	}
	if got := len(s2.jobs); got != scheduleRaceJobCount {
		t.Fatalf("s2 jobs = %d, want %d", got, scheduleRaceJobCount)
	}
	clk.advance(5 * time.Minute) // every armed next_due (T0+5m) is now due

	driverDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		deadline := time.Now().Add(30 * time.Second)
		for {
			s1.runDue(ctx)
			s2.runDue(ctx)
			if scheduleMemRecordTotal(mem) == scheduleRaceJobCount && s1.scheduleInflight() == 0 && s2.scheduleInflight() == 0 {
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
	waitScheduleTestDone(t, driverDone, "two schedulers driving 20 shared-store occurrences")

	rows, err := mem.ExtensionSchedules(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != scheduleRaceJobCount {
		t.Fatalf("store rows = %d, want %d", len(rows), scheduleRaceJobCount)
	}
	recordRuns := make(map[string]int, scheduleRaceJobCount)
	for _, row := range rows {
		recs := scheduleDecodeRecords(t, row.Runs)
		if len(recs) != 1 || recs[0].Status != extwire.ExtensionScheduleRunStatusOk || recs[0].Attempt != 1 {
			t.Fatalf("row %s/%s history = %s", row.Extension, row.Contribution, row.Runs)
		}
		recordRuns[string(recs[0].Run)]++
	}
	if len(recordRuns) != scheduleRaceJobCount {
		t.Fatalf("distinct record run ids = %d, want %d", len(recordRuns), scheduleRaceJobCount)
	}

	params := readScheduleRunLog(t, logPath)
	if len(params) != scheduleRaceJobCount {
		t.Fatalf("fixture log calls = %d, want %d", len(params), scheduleRaceJobCount)
	}
	logRuns := make(map[string]int, scheduleRaceJobCount)
	for _, p := range params {
		logRuns[p.Run]++
		if p.Attempt != 1 || p.Language != "en" || p.TimeZone != "UTC" || p.Contribution == "" {
			t.Fatalf("race dispatch params wrong: %+v", p)
		}
	}
	if len(logRuns) != scheduleRaceJobCount {
		t.Fatalf("distinct fixture-log run ids = %d, want %d", len(logRuns), scheduleRaceJobCount)
	}
	for run, count := range logRuns {
		if count != 1 {
			t.Fatalf("run id %s appeared %d times in the fixture log", run, count)
		}
		if recordRuns[run] != 1 {
			t.Fatalf("fixture run %s has %d stored records", run, recordRuns[run])
		}
	}
}

const scheduleRaceJobCount = 20

// scheduleRacePackageDirs writes three schedule-fixture packages carrying 8, 8 and 4 jobs (the manifest cap is 8
// per extension), all appending to the same shared fixture log.
func scheduleRacePackageDirs(t *testing.T, logPath string) []string {
	t.Helper()
	groups := []struct {
		id string
		n  int
	}{
		{id: "sched-race-a", n: 8},
		{id: "sched-race-b", n: 8},
		{id: "sched-race-c", n: 4},
	}
	var dirs []string
	idx := 0
	for _, group := range groups {
		items := make([]string, 0, group.n)
		for j := 0; j < group.n; j++ {
			cid := fmt.Sprintf("job%02d", idx)
			items = append(items, fmt.Sprintf(`{"id":%q,"title":"Job %d","every_minutes":5}`, cid, idx))
			idx++
		}
		dir := scheduleRunPackageDir(t, group.id, "["+strings.Join(items, ",")+"]", scheduleRunFixtureOpts{Log: logPath})
		dirs = append(dirs, dir)
	}
	return dirs
}

func mustRawRecords(t *testing.T, runs json.RawMessage) []json.RawMessage {
	t.Helper()
	var records []json.RawMessage
	if err := json.Unmarshal(runs, &records); err != nil {
		t.Fatalf("decode raw records %s: %v", string(runs), err)
	}
	return records
}

// scheduleStartHookStore wraps a scheduleStore and runs beforeStart inside StartExtensionScheduleRun,
// letting a test deterministically create the fence-loss race (the row deleted by an uninstall or
// rename, or the lease expired and reclaimed by a replacement) in the gap between the claim and the
// start stamp.
type scheduleStartHookStore struct {
	scheduleStore
	beforeStart func(key db.ExtensionScheduleKey, token string)
	startCalls  atomic.Int32
}

func (w *scheduleStartHookStore) StartExtensionScheduleRun(ctx context.Context, key db.ExtensionScheduleKey,
	token string, at time.Time) (time.Duration, bool, error) {
	w.startCalls.Add(1)
	if w.beforeStart != nil {
		w.beforeStart(key, token)
	}
	return w.scheduleStore.StartExtensionScheduleRun(ctx, key, token, at)
}

// scheduleStartErrorStore makes StartExtensionScheduleRun fail without touching the wrapped store,
// simulating a transient store error after the claim took the fence.
type scheduleStartErrorStore struct {
	scheduleStore
	startErr error
}

func (w *scheduleStartErrorStore) StartExtensionScheduleRun(context.Context, db.ExtensionScheduleKey,
	string, time.Time) (time.Duration, bool, error) {
	return 0, false, w.startErr
}

// scheduleFinishGateStore blocks inside FinishExtensionScheduleRun until release or the call context ends, modeling a
// blocked fenced write (the real Postgres Finish aborts when its context is canceled). It lets the shutdown finding
// (B3) pin that the finish runs on a cancellation-detached context and Manager.Run joins it.
type scheduleFinishGateStore struct {
	scheduleStore
	entered     chan struct{}
	release     chan struct{}
	once        sync.Once
	finishCalls atomic.Int32
}

func (g *scheduleFinishGateStore) FinishExtensionScheduleRun(ctx context.Context, key db.ExtensionScheduleKey,
	token string, record json.RawMessage, retryAt time.Time) (bool, error) {
	g.finishCalls.Add(1)
	g.once.Do(func() { close(g.entered) })
	select {
	case <-g.release:
	case <-ctx.Done():
		// Model the canceled SQL write aborting before the row is touched.
		return false, ctx.Err()
	}
	return g.scheduleStore.FinishExtensionScheduleRun(ctx, key, token, record, retryAt)
}

// scheduleOverlapDetector counts in-flight calls per run id and records the maximum concurrency. A call fake enters
// before the call and leaves after; Overlap closes the first time two calls for one run are in flight at once, so a
// race test can wait on it with a timer instead of polling sleeps (the sleep ratchet).
type scheduleOverlapDetector struct {
	mu       sync.Mutex
	inflight map[string]int
	max      int
	overlap  chan struct{}
	once     sync.Once
}

func newScheduleOverlapDetector() *scheduleOverlapDetector {
	return &scheduleOverlapDetector{inflight: map[string]int{}, overlap: make(chan struct{})}
}

// Overlap returns the channel closed when two calls for the same run are concurrently in flight.
func (d *scheduleOverlapDetector) Overlap() <-chan struct{} { return d.overlap }

// enter records a call start for run and returns the leave function.
func (d *scheduleOverlapDetector) enter(run string) func() {
	d.mu.Lock()
	d.inflight[run]++
	if d.inflight[run] > d.max {
		d.max = d.inflight[run]
	}
	if d.inflight[run] >= 2 {
		d.once.Do(func() { close(d.overlap) })
	}
	d.mu.Unlock()
	return func() {
		d.mu.Lock()
		d.inflight[run]--
		d.mu.Unlock()
	}
}

func (d *scheduleOverlapDetector) maxOverlap() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.max
}

// waitScheduleDispatchIdle waits until the scheduler has no dispatch slot and the start hook ran at
// least once; the fence-lost dispatch finishes without the record-wait helper because its fenced
// finish may deliberately write nothing (the row is gone or the token replaced).
func waitScheduleDispatchIdle(t *testing.T, s *scheduler, hook *scheduleStartHookStore) {
	t.Helper()
	waitLong(t, "the fence-gated dispatch to finish", func() bool {
		return s.scheduleInflight() == 0 && hook.startCalls.Load() >= 1
	})
}

// A Start that reports the fence is gone because the row was deleted (an uninstall or a rename's
// old-id delete, while the id canonicalizes to the successor) must block the schedule.run call and
// must not resurrect or write the deleted row: the fenced finalize is a no-op.
func TestScheduleRunStartFenceLostAfterDeleteMakesNoCall(t *testing.T) {
	h, _ := extensionTestHub(t)
	s, mem, clk := newTestScheduleScheduler(t, h)
	const id = "sched-fence-delete"
	key := bindScheduleFixture(t, h, s, id,
		`[{"id":"job","title":"Job","every_minutes":5}]`, scheduleRunFixtureOpts{})
	base := clk.now()
	forceMemScheduleNextDue(mem, key, base)

	race := &scheduleStartHookStore{
		scheduleStore: mem,
		beforeStart: func(k db.ExtensionScheduleKey, _ string) {
			// The rename/uninstall transition deletes the old id's rows before the stale dispatch starts.
			if err := mem.DeleteExtensionSchedules(context.Background(), k.Extension); err != nil {
				t.Errorf("delete race row: %v", err)
			}
		},
	}
	s.setStore(race)
	var calls atomic.Int32
	s.call = func(context.Context, *hubExtension, wire.ScheduleRunParams) error {
		calls.Add(1)
		return nil
	}

	s.runDue(context.Background())
	waitScheduleDispatchIdle(t, s, race)

	if calls.Load() != 0 {
		t.Fatalf("the program was called %d times after the start fence was lost to a delete", calls.Load())
	}
	rows, err := mem.ExtensionSchedules(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("the deleted row must not be resurrected by the stale dispatch: %+v", rows)
	}
}

// A Start whose token no longer owns the row because the lease expired and a replacement claimed the
// occurrence must block the stale call; the stale fenced finalize writes nothing, so the
// replacement's crash/retry history is not duplicated.
func TestScheduleRunStartFenceReclaimedMakesNoCall(t *testing.T) {
	h, _ := extensionTestHub(t)
	s, mem, clk := newTestScheduleScheduler(t, h)
	const id = "sched-fence-reclaim"
	key := bindScheduleFixture(t, h, s, id,
		`[{"id":"job","title":"Job","every_minutes":5,"durable":true}]`, scheduleRunFixtureOpts{})
	base := clk.now()
	forceMemScheduleNextDue(mem, key, base)
	trig := scheduleTrigger{every: 5, durable: true}

	race := &scheduleStartHookStore{
		scheduleStore: mem,
		beforeStart: func(k db.ExtensionScheduleKey, tokenA string) {
			// The old lease runs out on the clock and the replacement manager claims the same
			// durable occurrence as attempt 2 under a fresh token.
			clk.advance(scheduleLease + time.Second)
			claimed, dispatch, err := mem.ClaimExtensionSchedule(context.Background(), k, "replacement-token",
				scheduleLease, planClaim(trig, time.UTC, newScheduleRunID))
			if err != nil || !dispatch {
				t.Fatalf("replacement reclaim claim: dispatch=%v err=%v row=%+v", dispatch, err, claimed)
			}
			if claimed.LeaseToken != "replacement-token" || claimed.Attempt != 2 || claimed.RunID == "" {
				t.Fatalf("replacement reclaim row wrong: %+v", claimed)
			}
		},
	}
	s.setStore(race)
	var calls atomic.Int32
	s.call = func(context.Context, *hubExtension, wire.ScheduleRunParams) error {
		calls.Add(1)
		return nil
	}

	s.runDue(context.Background())
	waitScheduleDispatchIdle(t, s, race)

	if calls.Load() != 0 {
		t.Fatalf("the stale scheduler called schedule.run %d times after losing the lease", calls.Load())
	}
	row := memScheduleRow(t, mem, key)
	if row.LeaseToken != "replacement-token" || row.Attempt != 2 {
		t.Fatalf("the replacement's fence must stand untouched: %+v", row)
	}
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 1 || recs[0].Status != extwire.ExtensionScheduleRunStatusInterrupted || recs[0].Attempt != 1 {
		t.Fatalf("only the reclaim's crash record may exist, got %s", row.Runs)
	}
}

// A Start that returns a transient error while the token still fences the row must skip the call
// and safely finalize the attempt interrupted through the fenced Finish, releasing the lease.
func TestScheduleRunStartErrorFinalizesInterruptedWhileFenced(t *testing.T) {
	h, _ := extensionTestHub(t)
	s, mem, clk := newTestScheduleScheduler(t, h)
	const id = "sched-fence-starterr"
	key := bindScheduleFixture(t, h, s, id,
		`[{"id":"job","title":"Job","every_minutes":5}]`, scheduleRunFixtureOpts{})
	base := clk.now()
	forceMemScheduleNextDue(mem, key, base)

	bad := &scheduleStartErrorStore{scheduleStore: mem, startErr: errors.New("schedule store unavailable")}
	s.setStore(bad)
	var calls atomic.Int32
	s.call = func(context.Context, *hubExtension, wire.ScheduleRunParams) error {
		calls.Add(1)
		return nil
	}

	s.runDue(context.Background())
	waitLong(t, "the start-error dispatch to finish", func() bool { return s.scheduleInflight() == 0 })

	if calls.Load() != 0 {
		t.Fatalf("the program must not be called when Start fails: %d calls", calls.Load())
	}
	row := memScheduleRow(t, mem, key)
	if row.LeaseToken != "" || row.RunID != "" || row.Attempt != 0 {
		t.Fatalf("the fenced interrupted finalize must close the non-durable occurrence: %+v", row)
	}
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 1 || recs[0].Status != extwire.ExtensionScheduleRunStatusInterrupted || recs[0].Attempt != 1 {
		t.Fatalf("start-error record = %s", row.Runs)
	}
	// Finding 3: Start rejected the lease and the program was never invoked, so the record must not carry
	// fabricated started/start_delay_ms/duration_ms timing.
	if !recs[0].Started.IsZero() || !recs[0].Finished.IsZero() ||
		recs[0].StartDelayMs != nil || recs[0].DurationMs != nil {
		t.Fatalf("the Start-rejected attempt must omit execution timing: %+v", recs[0])
	}
	rawFirst := mustRawRecords(t, row.Runs)[0]
	for _, key := range []string{`"started"`, `"finished"`, `"start_delay_ms"`, `"duration_ms"`} {
		if bytes.Contains(rawFirst, []byte(key)) {
			t.Fatalf("the Start-rejected record JSON must omit %s: %s", key, rawFirst)
		}
	}
}

// TestScheduleRunDisabledDuringFlightRecordsInterrupted is the spec-required in-flight disable
// regression (the Round-1 blocking finding 3): a deterministically gated schedule.run is entered,
// the extension is disabled and reconciled while the call is still in flight, then the call fails
// with a message carrying a private marker. The stored result must be interrupted, the marker must
// reach neither the record nor the log, and the occurrence must not be retried.
func TestScheduleRunDisabledDuringFlightRecordsInterrupted(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	s, mem, clk := newTestScheduleScheduler(t, h)

	var logMu sync.Mutex
	var logs []string
	h.opts.Logf = func(format string, args ...any) {
		logMu.Lock()
		logs = append(logs, fmt.Sprintf(format, args...))
		logMu.Unlock()
	}

	logPath := filepath.Join(t.TempDir(), "run-log")
	const id = "sched-run-disable-flight"
	dir := scheduleRunPackageDir(t, id, `[{"id":"water","title":"Water","every_minutes":5}]`,
		scheduleRunFixtureOpts{Log: logPath})
	installForTest(t, h, dir)
	ctx := context.Background()
	key := scheduleKey(id, "water")

	s.reconcile(ctx)
	clk.advance(5 * time.Minute)

	const privateMarker = "PRIVATE-INFLIGHT-DETAIL-9f3a2c"
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	var calls atomic.Int32
	s.call = func(callCtx context.Context, _ *hubExtension, _ wire.ScheduleRunParams) error {
		calls.Add(1)
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		// The in-flight call fails as the disabled extension's program is stopped; its message is private.
		return errors.New(privateMarker)
	}

	s.runDue(ctx)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the gated in-flight schedule.run never entered")
	}

	// Disable the extension for real and reconcile while the call is blocked.
	if err := h.extensions.reg.SetEnabled(ctx, id, false, "test"); err != nil {
		t.Fatal(err)
	}
	s.reconcile(ctx)
	if row := memScheduleRow(t, mem, key); row.LeaseToken == "" {
		t.Fatal("precondition failed: the in-flight run still holds its lease after disable/reconcile")
	}

	releaseOnce.Do(func() { close(release) })
	row := waitScheduleRowRecords(t, s, mem, key, 1)
	rawRecords := mustRawRecords(t, row.Runs)
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 1 || recs[0].Status != extwire.ExtensionScheduleRunStatusInterrupted || recs[0].Attempt != 1 {
		t.Fatalf("in-flight disable record = %+v (raw %s)", recs, row.Runs)
	}
	if bytes.Contains(rawRecords[0], []byte(privateMarker)) {
		t.Fatalf("the private call error text reached the stored record: %s", rawRecords[0])
	}
	logMu.Lock()
	logText := strings.Join(logs, "\n")
	logMu.Unlock()
	if strings.Contains(logText, privateMarker) {
		t.Fatalf("the private call error text reached the logs:\n%s", logText)
	}
	if calls.Load() != 1 {
		t.Fatalf("the in-flight call count = %d, want exactly 1", calls.Load())
	}

	// The job is paused and removed from the runnable map: another pass must not retry the occurrence.
	s.runDue(ctx)
	if calls.Load() != 1 {
		t.Fatalf("the interrupted in-flight occurrence was retried: %d calls", calls.Load())
	}
	if got := memScheduleRecordCount(t, memScheduleRow(t, mem, key)); got != 1 {
		t.Fatalf("history grew to %d records after the disabled in-flight run", got)
	}
	if params := readScheduleRunLog(t, logPath); len(params) != 0 {
		// The injected call replaces the program transport; the fixture log must stay empty.
		t.Fatalf("the real fixture program was called despite the injected gate: %+v", params)
	}
}

// A call that returns success just as the extension is disabled mid-flight is still accounted
// interrupted: the reconcile removed the job from the runnable map and the disable transition owns
// the row. This pins the spec's "a run in flight finishes interrupted" for the successful-return
// race, not only the error path.
func TestScheduleRunDisabledDuringSuccessfulCallMarksInterrupted(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Timezone = func() string { return "UTC" }
	s, mem, clk := newTestScheduleScheduler(t, h)

	const id = "sched-run-disable-ok-flight"
	dir := scheduleRunPackageDir(t, id, `[{"id":"water","title":"Water","every_minutes":5}]`,
		scheduleRunFixtureOpts{})
	installForTest(t, h, dir)
	ctx := context.Background()
	key := scheduleKey(id, "water")
	s.reconcile(ctx)
	clk.advance(5 * time.Minute)

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	var calls atomic.Int32
	s.call = func(context.Context, *hubExtension, wire.ScheduleRunParams) error {
		calls.Add(1)
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return nil // the call completed around the disable
	}

	s.runDue(ctx)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the gated in-flight schedule.run never entered")
	}
	if err := h.extensions.reg.SetEnabled(ctx, id, false, "test"); err != nil {
		t.Fatal(err)
	}
	s.reconcile(ctx)
	releaseOnce.Do(func() { close(release) })

	row := waitScheduleRowRecords(t, s, mem, key, 1)
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 1 || recs[0].Status != extwire.ExtensionScheduleRunStatusInterrupted || recs[0].Attempt != 1 {
		t.Fatalf("successful call racing disable record = %+v (raw %s)", recs, row.Runs)
	}
	if row.LeaseToken != "" || row.RunID != "" {
		t.Fatalf("the interrupted occurrence must close with no lease: %+v", row)
	}
	if calls.Load() != 1 {
		t.Fatalf("call count = %d, want 1", calls.Load())
	}
}

// TestScheduleRunManagerShutdownJoinsInFlightDispatch is the production-lifecycle regression for
// the shutdown fencing finding: the real Manager.Run launches the schedule loop tracked and every
// dispatch tracked. After Run's context ends, Run must not return while a dispatch still holds the
// row's lease (the gated call stands in for a schedule.run that does not unwind at once). Releasing
// the gate lets the fenced interrupted finish land; only then does Run return, with the lease
// released and the record stored. Before the fix the loop and dispatches were untracked and Run
// returned after stopping programs, leaving the lease live for up to the three-minute lease.
func TestScheduleRunManagerShutdownJoinsInFlightDispatch(t *testing.T) {
	h := newRunOrderTestManager(t)
	h.store = newExtensionStore() // lets Run's attachExtensions wire the registry store for the installed fixture
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }

	mem := newMemScheduleStore(time.Now)
	s := h.schedules
	s.setStore(mem)

	const id = "sched-life-shutdown"
	key := scheduleKey(id, "life")
	dir := scheduleRunPackageDir(t, id, `[{"id":"life","title":"Life","every_minutes":5}]`,
		scheduleRunFixtureOpts{})

	const privateMarker = "PRIVATE-SHUTDOWN-DETAIL-2c71e0"
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	var calls atomic.Int32
	s.call = func(callCtx context.Context, _ *hubExtension, _ wire.ScheduleRunParams) error {
		calls.Add(1)
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return errors.New(privateMarker)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() { runErr <- h.Run(ctx) }()
	select {
	case <-h.Started():
	case <-time.After(30 * time.Second):
		t.Fatal("Manager.Run did not reach Started within 30s")
	}

	installForTest(t, h, dir)

	// The real loop's reconcile arms the installed job into the injected mem store; wait for the
	// job map and row, then force the occurrence due and kick the loop so its own runDue dispatches
	// with Run's lifecycle context.
	waitLong(t, "the loop arms the installed schedule job", func() bool {
		rows, err := mem.ExtensionSchedules(context.Background(), id)
		if err != nil {
			return false
		}
		for _, r := range rows {
			if r.Contribution == "life" {
				return true
			}
		}
		return false
	})
	waitLong(t, "the scheduler job map knows the key", func() bool {
		s.mu.Lock()
		_, ok := s.jobs[key]
		s.mu.Unlock()
		return ok
	})
	forceMemScheduleNextDue(mem, key, time.Now().Add(-time.Second))
	h.schedulesChanged()

	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the real schedule loop never entered the gated schedule.run")
	}
	waitLong(t, "the claimed row holds its lease", func() bool {
		rows, err := mem.ExtensionSchedules(context.Background(), id)
		if err != nil {
			return false
		}
		for _, r := range rows {
			if r.Contribution == "life" {
				return r.LeaseToken != ""
			}
		}
		return false
	})

	cancel()
	// The gate is still closed: Run's shutdown must be blocked joining the dispatch and the row
	// must still carry the lease. The pre-fix untracked path returned at once.
	select {
	case err := <-runErr:
		t.Fatalf("Manager.Run returned while the in-flight dispatch still held the lease: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	rows, err := mem.ExtensionSchedules(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var leased bool
	for _, r := range rows {
		if r.Contribution == "life" {
			leased = r.LeaseToken != ""
		}
	}
	if !leased {
		t.Fatal("the lease was released before the gated dispatch finished")
	}
	if calls.Load() != 1 {
		t.Fatalf("gated call count = %d, want 1", calls.Load())
	}

	releaseOnce.Do(func() { close(release) })
	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("Manager.Run returned error after the dispatch finished: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Manager.Run did not return within 30s after releasing the in-flight call")
	}

	row := memScheduleRow(t, mem, key)
	if row.LeaseToken != "" || row.RunID != "" || row.Attempt != 0 {
		t.Fatalf("after Run joined the dispatch the occurrence must be closed with no lease: %+v", row)
	}
	rawRecords := mustRawRecords(t, row.Runs)
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 1 || recs[0].Status != extwire.ExtensionScheduleRunStatusInterrupted || recs[0].Attempt != 1 {
		t.Fatalf("shutdown run record = %s", row.Runs)
	}
	if bytes.Contains(rawRecords[0], []byte(privateMarker)) {
		t.Fatalf("the private call error text reached the stored record: %s", rawRecords[0])
	}
	if calls.Load() != 1 {
		t.Fatalf("the shutdown occurrence was dispatched %d times, want 1", calls.Load())
	}
}

// scheduleDeleteGateStore parks the named extension's DeleteExtensionSchedules inside the delete hook after
// signaling, so a test can hold the registry identity transition committed while the old-id schedule row still
// exists: the reconcile→runDue window the round-2 GPT finding describes for a rename (the change hook's delete is
// normally immediate, but the runner's revision fence must reject the stale job even when the row is still there).
type scheduleDeleteGateStore struct {
	*memScheduleStore
	once      sync.Once
	deleteExt string
	entered   chan struct{}
	release   chan struct{}
}

func (g *scheduleDeleteGateStore) DeleteExtensionSchedules(ctx context.Context, extension string) error {
	if extension == g.deleteExt {
		g.once.Do(func() {
			close(g.entered)
			<-g.release
		})
	}
	return g.memScheduleStore.DeleteExtensionSchedules(ctx, extension)
}

// TestScheduleRunSwitchOffInReconcileWindowMakesNoCall is the direct regression for the round-2/round-3 ABA finding:
// reconcile binds the job at an even settings epoch, then the owner switches the schedule contribution off BEFORE
// runDue runs in the same loop tick. The Change hook now runs the synchronous settle pass as its first statement: it
// bumps offGen and pauses the row before SetContribution returns (the coalesced wake only drives the next reconcile
// after this runDue). The pre-claim F1 epoch fence also rejects the stale binding because the mutation moved the
// epoch. Either fence alone blocks the claim; the real schedule fixture's handler must never run. A follow-up
// reconcile keeps the paused row (history kept).
func TestScheduleRunSwitchOffInReconcileWindowMakesNoCall(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	s, mem, clk := newTestScheduleScheduler(t, h)

	logPath := filepath.Join(t.TempDir(), "run-log")
	const id = "sched-window-switchoff"
	dir := scheduleRunPackageDir(t, id, `[{"id":"water","title":"Water","every_minutes":5}]`,
		scheduleRunFixtureOpts{Log: logPath})
	installForTest(t, h, dir)
	ctx := context.Background()
	key := scheduleKey(id, "water")

	s.reconcile(ctx)
	boundEpoch := scheduleBoundEpoch(t, s, key)
	if boundEpoch == 0 || boundEpoch&1 != 0 {
		t.Fatalf("reconcile must bind each job at a nonzero even settings epoch, got %d", boundEpoch)
	}
	clk.advance(5 * time.Minute)
	forceMemScheduleNextDue(mem, key, clk.now().Add(-time.Second))

	// Switch the contribution off in the reconcile→runDue window, with no reconcile between the mutation and
	// runDue — exactly the loop's sequential reconcile-then-runDue ordering (the wake is consumed only after runDue).
	if err := h.extensions.reg.SetContribution(ctx, id, "schedules", "water", false, "test"); err != nil {
		t.Fatal(err)
	}
	// F1: the completed mutation moved the monotonic epoch, so the bound epoch is stale.
	if !h.extensions.reg.SettingsMoved(id, boundEpoch) {
		t.Fatalf("precondition: the switch-off must move the settings epoch %d", boundEpoch)
	}
	// F2/I4: the hook paused the row synchronously before the mutating call returned, with no reconcile.
	if paused := memScheduleRow(t, mem, key); paused.PausedAt.IsZero() || !paused.NextDue.IsZero() {
		t.Fatalf("the Change hook must pause the switched-off row synchronously: %+v", paused)
	}

	s.runDue(ctx)

	// The paused/stale window job is not claimed: no lease, no run, no record.
	row := memScheduleRow(t, mem, key)
	if row.LeaseToken != "" || row.RunID != "" || memScheduleRecordCount(t, row) != 0 {
		t.Fatalf("the stale window job must not be claimed: %+v", row)
	}
	if got := s.scheduleInflight(); got != 0 {
		t.Fatalf("no dispatch slot may be reserved for the rejected job: %d in flight", got)
	}
	if params := readScheduleRunLog(t, logPath); len(params) != 0 {
		t.Fatalf("the switched-off schedule handler executed in the reconcile→runDue window: %+v", params)
	}

	// The queued registry-change wake drives the next reconcile: the job is gone from the effective manifest and
	// its row stays paused (history kept).
	s.reconcile(ctx)
	paused := memScheduleRow(t, mem, key)
	if paused.PausedAt.IsZero() || !paused.NextDue.IsZero() {
		t.Fatalf("the follow-up reconcile must keep the switched-off job paused: %+v", paused)
	}
	if params := readScheduleRunLog(t, logPath); len(params) != 0 {
		t.Fatalf("the paused switched-off job was called after the settle reconcile: %+v", params)
	}
}

// TestScheduleRunUpgradeDropInReconcileWindowMakesNoCall reproduces the upgrade/drop half of the finding: reconcile
// binds the v1 manifest declaring the job; a real upgrade commits a v1.1.0 manifest that drops the schedules
// contribution (replacing the manifest pointer and the runtime) before runDue. The stale bound job must fail the
// pre-claim fence and the real fixture must receive no schedule.run; the next reconcile pauses the dropped row.
func TestScheduleRunUpgradeDropInReconcileWindowMakesNoCall(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	s, mem, clk := newTestScheduleScheduler(t, h)

	logPath := filepath.Join(t.TempDir(), "run-log")
	const id = "sched-window-upgrade-drop"
	dir := scheduleRunPackageDir(t, id, `[{"id":"water","title":"Water","every_minutes":5}]`,
		scheduleRunFixtureOpts{Log: logPath})
	installForTest(t, h, dir)
	ctx := context.Background()
	key := scheduleKey(id, "water")

	s.reconcile(ctx)
	boundEpoch := scheduleBoundEpoch(t, s, key)
	if boundEpoch == 0 || boundEpoch&1 != 0 {
		t.Fatal("reconcile must bind each job at a nonzero even settings epoch")
	}
	clk.advance(5 * time.Minute)
	forceMemScheduleNextDue(mem, key, clk.now().Add(-time.Second))

	// Commit a real upgrade whose manifest drops the water job and declares a different replacement job (the
	// schedules point stays non-empty and valid); editManifest preserves the runtime command/env block so the same
	// fixture package is the upgraded program.
	editManifest(t, dir, func(m map[string]any) {
		m["version"] = "1.1.0"
		m["contributes"] = map[string]any{
			"schedules": []any{
				map[string]any{"id": "replacement", "title": "Replacement job", "every_minutes": 5},
			},
		}
	})
	pv, err := h.extensions.reg.Preview(ctx, "dir:"+dir, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.installExtensionPlan(ctx, id, pv.ID, pv.Digest, nil, "test"); err != nil {
		t.Fatal(err)
	}
	current := h.extensions.reg.SnapshotExact(id)
	if current == nil || !scheduleManifestDeclares(current.Manifest, "replacement") ||
		scheduleManifestDeclares(current.Manifest, "water") {
		t.Fatalf("precondition: the upgrade must replace the manifest and drop water: %+v", current)
	}
	// F1: the upgrade moved the settings epoch; F2: the hook synchronously paused the dropped water row.
	if !h.extensions.reg.SettingsMoved(id, boundEpoch) {
		t.Fatalf("precondition: the upgrade must move the settings epoch %d", boundEpoch)
	}
	if dropped := memScheduleRow(t, mem, key); dropped.PausedAt.IsZero() {
		t.Fatalf("the Change hook must pause the dropped water row synchronously: %+v", dropped)
	}

	s.runDue(ctx)

	row := memScheduleRow(t, mem, key)
	if row.LeaseToken != "" || row.RunID != "" || memScheduleRecordCount(t, row) != 0 {
		t.Fatalf("the dropped stale job must not be claimed: %+v", row)
	}
	if got := s.scheduleInflight(); got != 0 {
		t.Fatalf("no dispatch slot may be reserved for the dropped job: %d in flight", got)
	}
	if params := readScheduleRunLog(t, logPath); len(params) != 0 {
		t.Fatalf("the dropped job's handler ran after the upgrade in the window: %+v", params)
	}

	s.reconcile(ctx)
	paused := memScheduleRow(t, mem, key)
	if paused.PausedAt.IsZero() || !paused.NextDue.IsZero() {
		t.Fatalf("the follow-up reconcile must keep the dropped job paused: %+v", paused)
	}
	if params := readScheduleRunLog(t, logPath); len(params) != 0 {
		t.Fatalf("the paused dropped job was called after the settle reconcile: %+v", params)
	}
}

// TestScheduleRunRenameInReconcileWindowMakesNoCall reproduces the rename half of the finding with a deterministic
// window: a real market rename swaps the registry's exact slot from the old id to the new id (the old id survives
// only as an alias) while a gate holds the old-id row delete inside the Change hook, so the old schedule row is
// still present and due when runDue runs with the stale bound job. The exact-slot validation must reject it (a
// Snapshot canonicalizing the alias to the successor would wrongly pass), the injected call seam must not fire, and
// releasing the delete lets the transition remove the old rows; the follow-up reconcile arms the new id's job.
func TestScheduleRunRenameInReconcileWindowMakesNoCall(t *testing.T) {
	h, phone, _ := marketDevices(t)
	mux := h.routes()
	s, mem, clk := newTestScheduleScheduler(t, h)

	const oldID = "sched-window-rename-old"
	const newID = "sched-window-rename-new"
	const contribution = "job"
	schedulesJSON := `[{"id":"` + contribution + `","title":"Job","every_minutes":5}]`
	ctx := context.Background()
	oldKey := scheduleKey(oldID, contribution)
	newKey := scheduleKey(newID, contribution)

	dir, callsLog := schedulePackageDir(t, oldID, "1.0.0", schedulesJSON)
	mk := newUpgradeMarket(t)
	h.extensions.markets.client = mk.srv.Client()
	mk.publish(dir)

	code, market := call(t, mux, "POST", "/api/v1/extensions/-/markets", phone,
		fmt.Sprintf(`{"spec":%q}`, mk.srv.URL+"/plugins/"))
	if code != 200 {
		t.Fatalf("add market: %d %+v", code, market)
	}
	mid, _ := market["id"].(string)
	if mid == "" {
		t.Fatalf("market response has no id: %+v", market)
	}
	code, pv := call(t, mux, "POST", "/api/v1/extensions/-/catalog/preview", phone,
		fmt.Sprintf(`{"market":%q,"extension":%q}`, mid, oldID))
	if code != 200 {
		t.Fatalf("preview old id: %d %+v", code, pv)
	}
	code, installed := call(t, mux, "POST", "/api/v1/extensions/-/install", phone,
		fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q}`, pv["preview_id"], pv["permissions_digest"]))
	if code != 200 {
		t.Fatalf("install old id from market: %d %+v", code, installed)
	}

	s.reconcile(ctx)
	if _, ok := scheduleRowMap(t, mem)[oldKey]; !ok {
		t.Fatal("setup reconcile did not arm the old-id job")
	}

	// Publish the renamed successor (new id, 1.1.0) whose catalog entry replaces the old id, then refresh the index.
	editManifest(t, dir, func(m map[string]any) {
		m["id"] = newID
		m["version"] = "1.1.0"
	})
	mk.publish(dir)
	mk.mu.Lock()
	var catalog map[string]any
	if err := json.Unmarshal(mk.index, &catalog); err != nil {
		mk.mu.Unlock()
		t.Fatal(err)
	}
	plugins, _ := catalog["plugins"].([]any)
	if len(plugins) != 1 {
		mk.mu.Unlock()
		t.Fatalf("market index must list one plugin, got %d", len(plugins))
	}
	plugins[0].(map[string]any)["replaces"] = oldID
	mk.index, _ = json.Marshal(catalog)
	mk.mu.Unlock()
	if _, err := h.marketRead(ctx, mid); err != nil {
		t.Fatalf("refresh market index: %v", err)
	}

	// Hold the old-id row delete in the Change hook so the stale row survives into runDue.
	gate := &scheduleDeleteGateStore{
		memScheduleStore: mem,
		deleteExt:        oldID,
		entered:          make(chan struct{}),
		release:          make(chan struct{}),
	}
	s.setStore(gate)
	t.Cleanup(func() {
		select {
		case <-gate.release:
		default:
			close(gate.release)
		}
	})

	renameDone := make(chan struct {
		code int
		out  map[string]any
	}, 1)
	go func() {
		code, renamePV := call(t, mux, "POST", "/api/v1/extensions/-/catalog/preview", phone,
			fmt.Sprintf(`{"market":%q,"extension":%q}`, mid, newID))
		if code != 200 || renamePV["rename_from"] != oldID {
			renameDone <- struct {
				code int
				out  map[string]any
			}{code, renamePV}
			return
		}
		code, changed := call(t, mux, "POST", "/api/v1/extensions/-/install", phone,
			fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q}`, renamePV["preview_id"], renamePV["permissions_digest"]))
		renameDone <- struct {
			code int
			out  map[string]any
		}{code, changed}
	}()

	select {
	case <-gate.entered:
	case <-time.After(30 * time.Second):
		t.Fatal("the rename delete hook never entered the gated old-id delete")
	}
	if p := h.extensions.reg.SnapshotExact(oldID); p != nil {
		t.Fatalf("precondition: the rename must remove the old exact slot, got %+v", p.Record)
	}
	if got := h.extensions.reg.CanonicalID(oldID); got != newID {
		t.Fatalf("precondition: the old id must alias to %s, got %s", newID, got)
	}
	s.mu.Lock()
	_, jobKnown := s.jobs[oldKey]
	s.mu.Unlock()
	if !jobKnown {
		t.Fatal("precondition: the stale reconcile job must still be in the map inside the window")
	}
	// Place the occurrence on the scheduler's frozen clock, which is shared with the mem store,
	// not the real wall clock. Once real time passes the frozen instant, a real-clock due time is
	// after s.now() and runDue claims nothing; this regression would then pass without exercising
	// the rename-window fence at all.
	forceMemScheduleNextDue(mem, oldKey, clk.now().Add(-time.Second))
	dueRow := memScheduleRow(t, mem, oldKey)
	if dueRow.NextDue.IsZero() || dueRow.NextDue.After(clk.now()) {
		t.Fatalf("precondition: the stale old-id row must be due on the scheduler clock %s, got next_due %s",
			clk.now().Format(time.RFC3339Nano), dueRow.NextDue.Format(time.RFC3339Nano))
	}

	var calls atomic.Int32
	s.call = func(context.Context, *hubExtension, wire.ScheduleRunParams) error {
		calls.Add(1)
		return nil
	}
	s.runDue(ctx)
	if calls.Load() != 0 {
		t.Fatalf("the renamed-away job's stale handler was dispatched %d times in the window", calls.Load())
	}
	oldRow := memScheduleRow(t, mem, oldKey)
	if oldRow.LeaseToken != "" || oldRow.RunID != "" {
		t.Fatalf("the stale old-id row must not be claimed by the rejected job: %+v", oldRow)
	}

	close(gate.release)
	select {
	case res := <-renameDone:
		if res.code != 200 || res.out["id"] != newID {
			t.Fatalf("rename install after releasing the delete gate: code=%d out=%+v", res.code, res.out)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the rename install did not finish within 30s after releasing the delete gate")
	}

	// The transition's delete removed the old-id rows and the fixture never saw a schedule.run.
	if rows, err := mem.ExtensionSchedules(ctx, oldID); err != nil {
		t.Fatal(err)
	} else if len(rows) != 0 {
		t.Fatalf("the rename delete must remove the old-id rows: %+v", rows)
	}
	if params := readScheduleRunLog(t, callsLog); len(params) != 0 {
		t.Fatalf("the renamed-away job's program received schedule.run calls: %+v", params)
	}

	// The follow-up reconcile arms the renamed successor's job under the new exact id.
	s.reconcile(ctx)
	if _, ok := scheduleRowMap(t, mem)[newKey]; !ok {
		t.Fatal("the renamed successor's job was not armed under the new id")
	}
}

// TestScheduleRunRevisionInvalidatedBetweenClaimAndCallMakesNoCall covers the second validation point ("again
// before calling"): the pre-claim fence passes, the claim takes the lease and Start confirms it, but the registry
// changes in the claim→start gap (the Start hook switches the contribution off). The dispatch must re-validate the
// bound revision, finalize the claimed occurrence interrupted through the token fence, and never reach the call
// seam or the program.
func TestScheduleRunRevisionInvalidatedBetweenClaimAndCallMakesNoCall(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	s, mem, clk := newTestScheduleScheduler(t, h)

	const id = "sched-window-callgap"
	dir := scheduleRunPackageDir(t, id, `[{"id":"water","title":"Water","every_minutes":5}]`,
		scheduleRunFixtureOpts{})
	installForTest(t, h, dir)
	ctx := context.Background()
	key := scheduleKey(id, "water")

	s.reconcile(ctx)
	clk.advance(5 * time.Minute)
	forceMemScheduleNextDue(mem, key, clk.now().Add(-time.Second))

	hook := &scheduleStartHookStore{
		scheduleStore: mem,
		beforeStart: func(k db.ExtensionScheduleKey, _ string) {
			// The contribution is switched off after the claim but before Start stamps / the call.
			if err := h.extensions.reg.SetContribution(ctx, id, "schedules", "water", false, "test"); err != nil {
				t.Errorf("switch off in the Start hook: %v", err)
			}
		},
	}
	s.setStore(hook)
	var calls atomic.Int32
	s.call = func(context.Context, *hubExtension, wire.ScheduleRunParams) error {
		calls.Add(1)
		return nil
	}

	s.runDue(ctx)
	row := waitScheduleRowRecords(t, s, mem, key, 1)
	if calls.Load() != 0 {
		t.Fatalf("the call seam was reached %d times after the pre-call revision fence rejected the job", calls.Load())
	}
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 1 || recs[0].Status != extwire.ExtensionScheduleRunStatusInterrupted || recs[0].Attempt != 1 {
		t.Fatalf("the claim→call invalidation must close the attempt interrupted: %s", row.Runs)
	}
	if row.LeaseToken != "" || row.RunID != "" {
		t.Fatalf("the interrupted attempt must release the lease and close the occurrence: %+v", row)
	}

	// The settle reconcile pauses the now-switched-off row; no retry may dispatch.
	s.reconcile(ctx)
	paused := memScheduleRow(t, mem, key)
	if paused.PausedAt.IsZero() {
		t.Fatalf("the follow-up reconcile must pause the switched-off row: %+v", paused)
	}
	s.runDue(ctx)
	if calls.Load() != 0 {
		t.Fatalf("the paused job was dispatched after settle: %d calls", calls.Load())
	}
}
