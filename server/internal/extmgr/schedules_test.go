package extmgr

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/cronrule"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	pserve "github.com/nwverse/persona/server/internal/extension/serve"
)

// serveSchedulesForTest is the PERSONA_TEST_PLUGIN=schedules fixture program for the arm/pause tests (#13402). It
// speaks the process protocol and serves the schedule namespace. T8 never dispatches schedule.run; the handler
// appends every call to SCHEDULE_FIXTURE_CALLS so a test can prove no run was dispatched.
func serveSchedulesForTest() {
	callsLog := os.Getenv("SCHEDULE_FIXTURE_CALLS")
	id := os.Getenv("SCHEDULE_FIXTURE_ID")
	_ = pserve.Serve(context.Background(), os.Stdin, os.Stdout, pserve.Program{
		ID:      id,
		Version: "1.0.0",
		Namespaces: map[string]pserve.Handler{"schedule": func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			if method != "run" {
				return nil, pserve.UnknownMethod(method)
			}
			if callsLog != "" {
				if f, err := os.OpenFile(callsLog, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
					_, _ = f.Write(append(append([]byte{}, params...), '\n'))
					_ = f.Close()
				}
			}
			return map[string]any{}, nil
		}},
	})
}

// schedulePackageDir writes an installable package declaring schedulesJSON (the raw array of ScheduleItem objects)
// with the test binary as its RPC program under the PERSONA_TEST_PLUGIN=schedules branch. It returns the package
// directory and the path the fixture would append schedule.run calls to.
func schedulePackageDir(t *testing.T, id, version, schedulesJSON string) (dir, calls string) {
	t.Helper()
	dir = t.TempDir()
	calls = filepath.Join(dir, "schedule-calls")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Sprintf(`{"manifest_version":1,"id":%q,"name":"Schedule %s","version":%q,
		"engines":{"extension_protocol":1},"activation_events":["on_startup","on_call"],
		"runtime":{"command":{%q:"schedule"},"env":{"SCHEDULE_FIXTURE_ID":%q,"SCHEDULE_FIXTURE_CALLS":%q}},
		"contributes":{"schedules":%s}}`,
		id, id, version, runtime.GOOS+"-"+runtime.GOARCH, id, calls, schedulesJSON)
	if err := os.WriteFile(filepath.Join(dir, extension.ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	wrapper := fmt.Sprintf("#!/bin/sh\nPERSONA_TEST_PLUGIN=schedules exec %q \"$@\"\n", self)
	if err := os.WriteFile(filepath.Join(dir, "schedule"), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, calls
}

// scheduleSecretPackageDir writes an installable schedules package that also declares a required secret
// (api_key). Until the secret is saved, Registry.Missing reports the extension as needs setup while
// Extension.Problem stays empty — the real readiness path the reconcile gate must honor (#22929). The program is
// the same PERSONA_TEST_PLUGIN=schedules fixture.
func scheduleSecretPackageDir(t *testing.T, id, schedulesJSON string) string {
	t.Helper()
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Sprintf(`{"manifest_version":1,"id":%q,"name":"Schedule %s","version":"1.0.0",
		"engines":{"extension_protocol":1},"activation_events":["on_startup","on_call"],
		"runtime":{"command":{%q:"schedule"}},
		"secrets":[{"name":"api_key","title":"API Key","required":true}],
		"contributes":{"schedules":%s}}`,
		id, id, runtime.GOOS+"-"+runtime.GOARCH, schedulesJSON)
	if err := os.WriteFile(filepath.Join(dir, extension.ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	wrapper := fmt.Sprintf("#!/bin/sh\nPERSONA_TEST_PLUGIN=schedules exec %q \"$@\"\n", self)
	if err := os.WriteFile(filepath.Join(dir, "schedule"), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// installScheduleForTest installs a schedules package through the manager's preview/install routes.
func installScheduleForTest(t *testing.T, h *Manager, id, schedulesJSON string) string {
	t.Helper()
	dir, calls := schedulePackageDir(t, id, "1.0.0", schedulesJSON)
	installForTest(t, h, dir)
	return calls
}

// newTestScheduleScheduler replaces h's scheduler with one backed by the in-memory store and a fixed clock. The
// returned clock is shared with the store so lease/pause timestamps are deterministic. The store is published through
// the scheduler's mutex before the loop or any reconcile starts.
func newTestScheduleScheduler(t *testing.T, h *Manager) (*scheduler, *memScheduleStore, *scheduleTestClock) {
	t.Helper()
	clk := &scheduleTestClock{t: time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)}
	mem := newMemScheduleStore(clk.now)
	s := newScheduler(h)
	s.setStore(mem)
	s.now = clk.now
	h.schedules = s
	return s, mem, clk
}

func scheduleKey(extensionID, contribution string) db.ExtensionScheduleKey {
	return db.ExtensionScheduleKey{Extension: extensionID, Contribution: contribution}
}

func scheduleRowMap(t *testing.T, mem *memScheduleStore) map[db.ExtensionScheduleKey]db.ExtensionScheduleRow {
	t.Helper()
	rows, err := mem.ExtensionSchedules(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[db.ExtensionScheduleKey]db.ExtensionScheduleRow, len(rows))
	for _, r := range rows {
		out[r.ExtensionScheduleKey] = r
	}
	return out
}

func seedMemScheduleRuns(t *testing.T, mem *memScheduleStore, key db.ExtensionScheduleKey, records ...json.RawMessage) {
	t.Helper()
	raw, err := json.Marshal(records)
	if err != nil {
		t.Fatal(err)
	}
	mem.mu.Lock()
	defer mem.mu.Unlock()
	row, ok := mem.rows[key]
	if !ok {
		t.Fatalf("seed runs: no row %+v", key)
	}
	row.Runs = raw
}

func memScheduleRecordCount(t *testing.T, row db.ExtensionScheduleRow) int {
	t.Helper()
	var records []json.RawMessage
	if err := json.Unmarshal(row.Runs, &records); err != nil {
		t.Fatalf("unmarshal runs %s: %v", row.Runs, err)
	}
	return len(records)
}

// The basic arm: an interval job's first due is now + every minutes and the trigger identity is canonical.
func TestScheduleReconcileArmsInterval(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Timezone = func() string { return "UTC" }
	s, mem, clk := newTestScheduleScheduler(t, h)
	calls := installScheduleForTest(t, h, "sched-every", `[{"id":"water","title":"Water reminders","every_minutes":5}]`)

	// The PERSONA_TEST_PLUGIN=schedules fixture is a real RPC program: it must start and complete initialize.
	hp := h.extensions.get("sched-every")
	if hp == nil || hp.proc == nil {
		t.Fatal("schedule fixture program was not started")
	}
	readyCtx, readyCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer readyCancel()
	if err := hp.proc.Wait(readyCtx); err != nil {
		state, why := hp.proc.Status()
		t.Fatalf("schedule fixture did not become ready: %v; proc state=%s why=%q hp.status=%q hp.err=%q",
			err, state, why, hp.status, hp.err)
	}

	s.reconcile(context.Background())

	key := scheduleKey("sched-every", "water")
	row := memScheduleRow(t, mem, key)
	if row.Trigger != "every:5" {
		t.Fatalf("trigger = %q, want every:5", row.Trigger)
	}
	if want := clk.now().Add(5 * time.Minute); !row.NextDue.Equal(want) {
		t.Fatalf("next_due = %v, want %v (now+5m)", row.NextDue, want)
	}
	if !row.PausedAt.IsZero() || row.InstalledAt.IsZero() {
		t.Fatalf("armed row has pause/install fields wrong: %+v", row)
	}
	s.mu.Lock()
	job, ok := s.jobs[key]
	s.mu.Unlock()
	if !ok {
		t.Fatal("job was not saved in the scheduler map")
	}
	if job.ext != "sched-every" || job.item.ID.String() != "water" || job.trigger.canonical() != "every:5" {
		t.Fatalf("saved job = %+v", job)
	}
	// T8 dispatches nothing: the fixture must never have seen schedule.run.
	if _, err := os.Stat(calls); !os.IsNotExist(err) {
		t.Fatalf("schedule.run was dispatched in the arm slice: stat %v", err)
	}
}

// A cron job arms at the next match in the owner's time zone.
func TestScheduleReconcileArmsCronInOwnerZone(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Timezone = func() string { return "Asia/Shanghai" }
	s, mem, clk := newTestScheduleScheduler(t, h)
	installScheduleForTest(t, h, "sched-cron", `[{"id":"digest","title":"Morning check","cron":"0 7 * * 1-5"}]`)

	s.reconcile(context.Background())

	key := scheduleKey("sched-cron", "digest")
	row := memScheduleRow(t, mem, key)
	rule, err := cronrule.Parse("0 7 * * 1-5", extension.ScheduleMinMinutes)
	if err != nil {
		t.Fatal(err)
	}
	want := rule.Next(clk.now(), h.userLocation())
	if !row.NextDue.Equal(want) {
		t.Fatalf("cron next_due = %v, want next match %v in %s", row.NextDue, want, h.userLocation())
	}
	if row.Trigger != "cron:0 7 * * 1-5" {
		t.Fatalf("trigger = %q", row.Trigger)
	}
}

// Disabling the extension pauses the row but keeps it and its run history; re-enabling re-arms from the new now
// with no catch-up to the time it was off.
func TestScheduleReconcileDisablePausesAndReArmsFromNow(t *testing.T) {
	h, _ := extensionTestHub(t)
	s, mem, clk := newTestScheduleScheduler(t, h)
	installScheduleForTest(t, h, "sched-off", `[{"id":"water","title":"Water","every_minutes":5}]`)
	ctx := context.Background()

	s.reconcile(ctx)
	key := scheduleKey("sched-off", "water")
	seedMemScheduleRuns(t, mem, key, json.RawMessage(`{"run":"old-run","status":"ok","attempt":1}`))
	firstDue := memScheduleRow(t, mem, key).NextDue

	// The owner switches the whole extension off.
	clk.advance(time.Hour)
	if err := h.extensions.reg.SetEnabled(ctx, "sched-off", false, "test"); err != nil {
		t.Fatal(err)
	}
	s.reconcile(ctx)
	paused := memScheduleRow(t, mem, key)
	if paused.PausedAt.IsZero() {
		t.Fatal("disabled extension's job was not paused")
	}
	if !paused.NextDue.IsZero() {
		t.Fatalf("paused row keeps next_due %v", paused.NextDue)
	}
	if got := memScheduleRecordCount(t, paused); got != 1 {
		t.Fatalf("pause dropped history: %d records", got)
	}
	if rows := scheduleRowMap(t, mem); len(rows) != 1 {
		t.Fatalf("pause must keep the row, got %d rows", len(rows))
	}

	// Back on two hours after the pause: the first due is the new now + 5m, never the old pointer.
	clk.advance(2 * time.Hour)
	if err := h.extensions.reg.SetEnabled(ctx, "sched-off", true, "test"); err != nil {
		t.Fatal(err)
	}
	s.reconcile(ctx)
	rearmed := memScheduleRow(t, mem, key)
	if !rearmed.PausedAt.IsZero() {
		t.Fatal("re-enabled job is still paused")
	}
	wantDue := clk.now().Add(5 * time.Minute)
	if !rearmed.NextDue.Equal(wantDue) {
		t.Fatalf("re-arm next_due = %v, want %v (new now + 5m); old first due was %v", rearmed.NextDue, wantDue, firstDue)
	}
	if rearmed.NextDue.Equal(firstDue) {
		t.Fatal("re-arm reused the old next_due: catch-up happened")
	}
	if got := memScheduleRecordCount(t, rearmed); got != 1 {
		t.Fatalf("re-arm lost history: %d records", got)
	}
}

// Switching one job's contribution off removes it from the effective manifest and pauses only that row; switching
// it back on re-arms from the new now.
func TestScheduleReconcileContributionSwitch(t *testing.T) {
	h, _ := extensionTestHub(t)
	s, mem, clk := newTestScheduleScheduler(t, h)
	installScheduleForTest(t, h, "sched-switch", `[
		{"id":"water","title":"Water","every_minutes":5},
		{"id":"other","title":"Other","every_minutes":10}]`)
	ctx := context.Background()

	s.reconcile(ctx)
	water := scheduleKey("sched-switch", "water")
	other := scheduleKey("sched-switch", "other")
	seedMemScheduleRuns(t, mem, water, json.RawMessage(`{"run":"w","status":"ok","attempt":1}`))

	if err := h.extensions.reg.SetContribution(ctx, "sched-switch", "schedules", "water", false, "test"); err != nil {
		t.Fatal(err)
	}
	clk.advance(30 * time.Minute)
	s.reconcile(ctx)

	waterRow := memScheduleRow(t, mem, water)
	if waterRow.PausedAt.IsZero() || !waterRow.NextDue.IsZero() {
		t.Fatalf("switched-off job not paused: %+v", waterRow)
	}
	if got := memScheduleRecordCount(t, waterRow); got != 1 {
		t.Fatal("contribution switch-off dropped the run history")
	}
	otherRow := memScheduleRow(t, mem, other)
	if !otherRow.PausedAt.IsZero() || otherRow.Trigger != "every:10" {
		t.Fatalf("the other job must stay armed: %+v", otherRow)
	}

	if err := h.extensions.reg.SetContribution(ctx, "sched-switch", "schedules", "water", true, "test"); err != nil {
		t.Fatal(err)
	}
	clk.advance(time.Hour)
	s.reconcile(ctx)
	waterRow = memScheduleRow(t, mem, water)
	if !waterRow.PausedAt.IsZero() {
		t.Fatal("switched-back job still paused")
	}
	if want := clk.now().Add(5 * time.Minute); !waterRow.NextDue.Equal(want) {
		t.Fatalf("re-arm after switch = %v, want %v", waterRow.NextDue, want)
	}
	if got := memScheduleRecordCount(t, waterRow); got != 1 {
		t.Fatal("re-arm after switch lost history")
	}
}

// An upgrade that changes only the timing re-arms with the new trigger identity and keeps the run history.
func TestScheduleReconcileUpgradeTriggerChangeKeepsRuns(t *testing.T) {
	h, _ := extensionTestHub(t)
	s, mem, clk := newTestScheduleScheduler(t, h)
	dir, _ := schedulePackageDir(t, "sched-up", "1.0.0", `[{"id":"job","title":"Job","every_minutes":5}]`)
	installForTest(t, h, dir)
	ctx := context.Background()

	s.reconcile(ctx)
	key := scheduleKey("sched-up", "job")
	if row := memScheduleRow(t, mem, key); row.Trigger != "every:5" {
		t.Fatalf("initial trigger = %q", row.Trigger)
	}
	seedMemScheduleRuns(t, mem, key, json.RawMessage(`{"run":"kept","status":"ok","attempt":1}`))

	// The upgraded package changes every_minutes 5 -> 15; the job id and installed_at stay.
	manifest := fmt.Sprintf(`{"manifest_version":1,"id":"sched-up","name":"Schedule sched-up","version":"1.1.0",
		"engines":{"extension_protocol":1},"activation_events":["on_call"],
		"runtime":{"command":{%q:"schedule"}},
		"contributes":{"schedules":[{"id":"job","title":"Job","every_minutes":15}]}}`,
		runtime.GOOS+"-"+runtime.GOARCH)
	if err := os.WriteFile(filepath.Join(dir, extension.ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	pv, err := h.extensions.reg.Preview(ctx, "dir:"+dir, "sched-up")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.installExtensionPlan(ctx, "sched-up", pv.ID, pv.Digest, nil, "test"); err != nil {
		t.Fatal(err)
	}
	if got := h.extensions.reg.Get("sched-up").Manifest.Schedules(); len(got) != 1 || got[0].EveryMinutes != 15 {
		t.Fatalf("upgraded manifest schedules = %+v", got)
	}

	clk.advance(10 * time.Minute)
	s.reconcile(ctx)
	row := memScheduleRow(t, mem, key)
	if row.Trigger != "every:15" {
		t.Fatalf("trigger after upgrade = %q, want every:15", row.Trigger)
	}
	if want := clk.now().Add(15 * time.Minute); !row.NextDue.Equal(want) {
		t.Fatalf("re-arm next_due = %v, want %v", row.NextDue, want)
	}
	if got := memScheduleRecordCount(t, row); got != 1 {
		t.Fatalf("timing upgrade must keep history, got %d records", got)
	}
}

// A reinstall that gives the extension a new installed_at resets the run history while arming afresh.
func TestScheduleReconcileReinstallResetsHistory(t *testing.T) {
	h, _ := extensionTestHub(t)
	s, mem, clk := newTestScheduleScheduler(t, h)
	installScheduleForTest(t, h, "sched-reinstall", `[{"id":"job","title":"Job","every_minutes":5}]`)
	ctx := context.Background()

	s.reconcile(ctx)
	key := scheduleKey("sched-reinstall", "job")
	seedMemScheduleRuns(t, mem, key,
		json.RawMessage(`{"run":"old-1","status":"ok","attempt":1}`),
		json.RawMessage(`{"run":"old-2","status":"failed","attempt":1,"error_code":"boom"}`))
	if got := memScheduleRecordCount(t, memScheduleRow(t, mem, key)); got != 2 {
		t.Fatalf("seed history = %d", got)
	}

	// A reinstall records a new InstalledAt for the same id (the registry's fromRow/record path).
	p := h.extensions.reg.Get("sched-reinstall")
	if p == nil {
		t.Fatal("extension missing from registry")
	}
	p.Record.InstalledAt = clk.now().Add(24 * time.Hour)
	clk.advance(time.Minute)
	s.reconcile(ctx)

	row := memScheduleRow(t, mem, key)
	if got := memScheduleRecordCount(t, row); got != 0 {
		t.Fatalf("reinstall must empty the run history, got %d records (%s)", got, row.Runs)
	}
	if want := clk.now().Add(5 * time.Minute); !row.NextDue.Equal(want) {
		t.Fatalf("reinstall arm next_due = %v, want %v", row.NextDue, want)
	}
}

// A fresh install stamps Record.InstalledAt at nanosecond precision (extension plan uses the registry clock), while
// PostgreSQL timestamptz and pgx's binary encoding keep only microseconds. The scheduler must normalize InstalledAt
// to microseconds before comparing/storing; otherwise the row read back never equals the raw registry value and every
// reconcile is mistaken for a reinstall, re-arming next_due from the current instant so a fresh job never becomes
// due. This regression drives two reconciles with the clock advanced between them and the mem store applying the
// same microsecond truncation as the database round-trip (#22929).
func TestScheduleReconcileSubMicrosecondInstalledAtKeepsNextDue(t *testing.T) {
	h, _ := extensionTestHub(t)
	s, mem, clk := newTestScheduleScheduler(t, h)
	const id = "sched-precision"
	installScheduleForTest(t, h, id, `[{"id":"job","title":"Job","every_minutes":5}]`)
	ctx := context.Background()
	key := scheduleKey(id, "job")

	// The fresh install's InstalledAt carries sub-microsecond nanos, exactly what time.Now produces on Linux.
	installedNanos := time.Date(2026, 12, 5, 9, 0, 0, 123456789, time.UTC)
	p := h.extensions.reg.Get(id)
	if p == nil {
		t.Fatal("extension missing from registry")
	}
	p.Record.InstalledAt = installedNanos

	s.reconcile(ctx)
	first := memScheduleRow(t, mem, key)
	wantInstalled := installedNanos.Truncate(time.Microsecond)
	if !first.InstalledAt.Equal(wantInstalled) {
		t.Fatalf("armed installed_at = %v, want microsecond-normalized %v", first.InstalledAt, wantInstalled)
	}
	firstDue := first.NextDue
	if want := clk.now().Add(5 * time.Minute); !firstDue.Equal(want) {
		t.Fatalf("first next_due = %v, want %v", firstDue, want)
	}

	// Time passes (as it does between the loop's reconciles): a spurious reinstall re-arm would move next_due to
	// the new clock + 5m instead of keeping the first occurrence.
	clk.advance(30 * time.Second)
	s.reconcile(ctx)
	second := memScheduleRow(t, mem, key)
	if !second.NextDue.Equal(firstDue) {
		t.Fatalf("second reconcile moved next_due from %v to %v: the sub-microsecond InstalledAt mismatch made "+
			"every reconcile look like a reinstall", firstDue, second.NextDue)
	}
	if !second.InstalledAt.Equal(wantInstalled) {
		t.Fatalf("second installed_at = %v, want %v", second.InstalledAt, wantInstalled)
	}
	if second.PausedAt.IsZero() == false {
		t.Fatalf("the stable job must stay armed, paused_at = %v", second.PausedAt)
	}
}

// Uninstalling deletes the extension's schedule rows through the registry change hook.
func TestScheduleReconcileUninstallDeletesRows(t *testing.T) {
	h, _ := extensionTestHub(t)
	s, mem, _ := newTestScheduleScheduler(t, h)
	calls := installScheduleForTest(t, h, "sched-del", `[{"id":"job","title":"Job","every_minutes":5}]`)
	ctx := context.Background()
	s.reconcile(ctx)
	key := scheduleKey("sched-del", "job")
	seedMemScheduleRuns(t, mem, key, json.RawMessage(`{"run":"gone","status":"ok","attempt":1}`))
	if _, err := mem.ExtensionSchedules(ctx, "sched-del"); err != nil {
		t.Fatal(err)
	}

	code, out := call(t, h.routes(), "DELETE", "/api/v1/extensions/sched-del/-/", h.cfg.Token, "")
	if code != 200 {
		t.Fatalf("uninstall: %d %v", code, out)
	}
	if rows, err := mem.ExtensionSchedules(ctx, "sched-del"); err != nil || len(rows) != 0 {
		t.Fatalf("after uninstall rows=%d err=%v", len(rows), err)
	}
	if rows := scheduleRowMap(t, mem); len(rows) != 0 {
		t.Fatalf("other rows remain: %+v", rows)
	}
	if _, err := os.Stat(calls); !os.IsNotExist(err) {
		t.Fatalf("schedule.run dispatched during the arm slice: %v", err)
	}
}

// A registry change that renames an id deletes the old id's rows (the new id's rows are reconciled separately).
func TestScheduleChangedRenameDeletesOldRows(t *testing.T) {
	h, _ := extensionTestHub(t)
	s, mem, _ := newTestScheduleScheduler(t, h)
	installScheduleForTest(t, h, "sched-new", `[{"id":"job","title":"Job","every_minutes":5}]`)
	ctx := context.Background()
	s.reconcile(ctx)
	newKey := scheduleKey("sched-new", "job")
	if _, ok := scheduleRowMap(t, mem)[newKey]; !ok {
		t.Fatal("new-id row not armed")
	}
	oldKey := scheduleKey("sched-old", "job")
	if err := mem.ArmExtensionSchedule(ctx, db.ExtensionScheduleRow{
		ExtensionScheduleKey: oldKey, InstalledAt: time.Now(), Trigger: "every:5", NextDue: time.Now().Add(5 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	// The registry emits a renamed change: c.ID is the new public id (still registered), Old is the previous
	// snapshot carrying the old id and the real manifest the change machinery reads.
	current := h.extensions.reg.Get("sched-new")
	if current == nil {
		t.Fatal("sched-new missing")
	}
	oldSnapshot := *current
	oldSnapshot.Record = current.Record
	oldSnapshot.Record.ID = "sched-old"
	h.extensions.changed(extension.Change{
		ID:   "sched-new",
		Kind: "renamed",
		Old:  &oldSnapshot,
	})

	if rows, err := mem.ExtensionSchedules(ctx, "sched-old"); err != nil || len(rows) != 0 {
		t.Fatalf("old-id rows after rename: %d err=%v", len(rows), err)
	}
	if _, ok := scheduleRowMap(t, mem)[newKey]; !ok {
		t.Fatal("new-id rows must survive a rename")
	}
}

// An extension the registry marks with a Problem (cannot run on this hub: incompatible engine, missing package or an
// unresolved setup blocker) is not a runnable job, so its row pauses; clearing the problem re-arms it.
func TestScheduleReconcileProblemPauses(t *testing.T) {
	h, _ := extensionTestHub(t)
	s, mem, clk := newTestScheduleScheduler(t, h)
	installScheduleForTest(t, h, "sched-setup", `[{"id":"job","title":"Job","every_minutes":5}]`)
	ctx := context.Background()
	s.reconcile(ctx)
	key := scheduleKey("sched-setup", "job")
	seedMemScheduleRuns(t, mem, key, json.RawMessage(`{"run":"kept","status":"ok","attempt":1}`))

	p := h.extensions.reg.Get("sched-setup")
	if p == nil {
		t.Fatal("extension missing")
	}
	p.Problem = "extension-status.package_missing" // the registry's not-runnable marker (needs setup / cannot run)
	clk.advance(time.Minute)
	s.reconcile(ctx)
	paused := memScheduleRow(t, mem, key)
	if paused.PausedAt.IsZero() {
		t.Fatal("a problem extension's job was not paused")
	}
	if got := memScheduleRecordCount(t, paused); got != 1 {
		t.Fatal("pause on problem dropped history")
	}

	p.Problem = ""
	clk.advance(time.Hour)
	s.reconcile(ctx)
	rearmed := memScheduleRow(t, mem, key)
	if !rearmed.PausedAt.IsZero() || !rearmed.NextDue.Equal(clk.now().Add(5*time.Minute)) {
		t.Fatalf("clearing the problem did not re-arm from now: %+v", rearmed)
	}
}

// A schedule extension that declares a required secret but has no value is genuinely "needs setup": Registry.Missing
// reports it through the dependency graph independently of Extension.Problem (which stays empty for a compatible
// package). Reconcile must hold the job back while Missing is non-empty — no armed row on first reconcile — and then
// arm from now once the secret is saved. Losing the secret again pauses the existing row with history kept, and
// completing setup once more re-arms from the new now. This covers the missing-setting/secret path the Problem test
// does not (#22929).
func TestScheduleReconcileNeedsSetupSecretPausesAndRearms(t *testing.T) {
	h, _ := extensionTestHub(t)
	s, mem, clk := newTestScheduleScheduler(t, h)
	const id = "sched-needs-secret"
	dir := scheduleSecretPackageDir(t, id, `[{"id":"job","title":"Job","every_minutes":5}]`)
	installForTest(t, h, dir)
	ctx := context.Background()
	key := scheduleKey(id, "job")

	p := h.extensions.reg.Get(id)
	if p == nil {
		t.Fatal("extension missing from registry")
	}
	if p.Problem != "" {
		t.Fatalf("the fixture is compatible, so Problem must stay empty; got %q", p.Problem)
	}
	if missing := h.extensions.reg.Missing(ctx, p); len(missing) == 0 {
		t.Fatal("a required secret with no value must make Registry.Missing non-empty")
	}

	// Setup incomplete: the job is not runnable and reconcile must not create an armed row.
	s.reconcile(ctx)
	if rows, err := mem.ExtensionSchedules(ctx, id); err != nil {
		t.Fatal(err)
	} else if len(rows) != 0 {
		t.Fatalf("needs-setup job was armed instead of held: %+v", rows)
	}

	// The owner saves the required secret through the same route the app uses.
	code, out := call(t, h.routes(), "PUT", "/api/v1/extensions/"+id+"/-/secrets/api_key", h.cfg.Token,
		`{"value":"fixture-secret-value"}`)
	if code != 200 {
		t.Fatalf("put secret: %d %v", code, out)
	}
	if missing := h.extensions.reg.Missing(ctx, h.extensions.reg.Get(id)); len(missing) != 0 {
		t.Fatalf("setup should be complete after saving the secret, Missing=%v", missing)
	}

	clk.advance(2 * time.Minute)
	s.reconcile(ctx)
	armed := memScheduleRow(t, mem, key)
	if !armed.PausedAt.IsZero() || armed.Trigger != "every:5" {
		t.Fatalf("job not armed after setup completed: %+v", armed)
	}
	if want := clk.now().Add(5 * time.Minute); !armed.NextDue.Equal(want) {
		t.Fatalf("next_due after setup = %v, want %v (now+5m)", armed.NextDue, want)
	}
	seedMemScheduleRuns(t, mem, key, json.RawMessage(`{"run":"kept","status":"ok","attempt":1}`))

	// The secret is removed: the extension needs setup again and the existing row pauses, history kept.
	code, out = call(t, h.routes(), "DELETE", "/api/v1/extensions/"+id+"/-/secrets/api_key", h.cfg.Token, "")
	if code != 200 {
		t.Fatalf("delete secret: %d %v", code, out)
	}
	if missing := h.extensions.reg.Missing(ctx, h.extensions.reg.Get(id)); len(missing) == 0 {
		t.Fatal("removing the secret must make Registry.Missing non-empty again")
	}
	clk.advance(time.Hour)
	s.reconcile(ctx)
	paused := memScheduleRow(t, mem, key)
	if paused.PausedAt.IsZero() {
		t.Fatal("job was not paused when setup became incomplete again")
	}
	if got := memScheduleRecordCount(t, paused); got != 1 {
		t.Fatalf("pause on needs-setup dropped history: %d records", got)
	}

	// Setup completes again: re-arm from the new now with no catch-up and keep the history.
	code, out = call(t, h.routes(), "PUT", "/api/v1/extensions/"+id+"/-/secrets/api_key", h.cfg.Token,
		`{"value":"fixture-secret-value-2"}`)
	if code != 200 {
		t.Fatalf("put secret again: %d %v", code, out)
	}
	clk.advance(30 * time.Minute)
	s.reconcile(ctx)
	rearmed := memScheduleRow(t, mem, key)
	if !rearmed.PausedAt.IsZero() {
		t.Fatal("job still paused after setup completed again")
	}
	if want := clk.now().Add(5 * time.Minute); !rearmed.NextDue.Equal(want) {
		t.Fatalf("re-arm after setup = %v, want %v (new now+5m)", rearmed.NextDue, want)
	}
	if got := memScheduleRecordCount(t, rearmed); got != 1 {
		t.Fatalf("re-arm after setup lost history: %d records", got)
	}
}

// The loop waits on h.started, reconciles immediately, and wakes at once when a registry change kicks it; it stops
// when its context ends.
func TestScheduleLoopWakesOnRegistryChange(t *testing.T) {
	h, _ := extensionTestHub(t)
	_, mem, _ := newTestScheduleScheduler(t, h)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	// newTestManager already closed h.started, so the loop's start gate is open.

	done := make(chan struct{})
	go func() {
		h.scheduleLoop(ctx)
		close(done)
	}()

	calls := installScheduleForTest(t, h, "sched-loop", `[{"id":"job","title":"Job","every_minutes":5}]`)
	waitLong(t, "the schedule loop armed the installed job after the change kick", func() bool {
		rows, err := mem.ExtensionSchedules(context.Background(), "")
		return err == nil && len(rows) == 1 && rows[0].Extension == "sched-loop" && rows[0].Contribution == "job"
	})
	if _, err := os.Stat(calls); !os.IsNotExist(err) {
		t.Fatalf("the arm loop dispatched schedule.run: %v", err)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("scheduleLoop did not stop after cancel")
	}
}

// A Manager whose store does not implement scheduleStore (the plain test store) makes the loop log and return
// instead of panicking.
func TestScheduleLoopIdleWithoutScheduleStore(t *testing.T) {
	h := newTestManager(t) // h.started is already closed; h.store is nil
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		h.scheduleLoop(ctx)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("scheduleLoop should return when the store has no schedule tables")
	}
}

// scheduleRaceStore is a Manager Store (Setting/PutSetting) that also keeps schedule rows through the in-memory
// double. It lets the production loop resolve h.store.(scheduleStore) on its own startup path instead of a test
// injecting s.store before the loop starts.
type scheduleRaceStore struct {
	*memScheduleStore
}

func (scheduleRaceStore) Setting(context.Context, string, any) (bool, error) { return false, nil }
func (scheduleRaceStore) PutSetting(context.Context, string, any) error      { return nil }

// TestScheduleLoopStoreResolutionRace exercises the production initialization path under the race detector: the
// scheduler starts with no injected store and publishes the resolved store while registry-change handling
// (deleteExtensionSchedules and schedulesChanged, as an uninstall/rename would drive them) and other accessors read
// it concurrently. The store interface must be published through the scheduler's mutex, not a bare field write
// (#22929). The overlap is synchronized with the polling helper and bounded iteration groups, never a fixed sleep
// (the sleep ratchet holds this file at zero time.Sleep calls).
func TestScheduleLoopStoreResolutionRace(t *testing.T) {
	h := newTestManager(t) // h.started is already closed.
	race := scheduleRaceStore{memScheduleStore: newMemScheduleStore(time.Now)}
	h.store = race

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	loopDone := make(chan struct{})
	go func() {
		h.scheduleLoop(ctx)
		close(loopDone)
	}()

	// Wait until the loop's startup resolution has published the Manager's schedule store through the same
	// accessor the hammer uses; this is the publication point the race detector watches.
	waitLong(t, "the schedule loop resolved the schedule store", func() bool {
		_, ok := h.schedules.storeFor(h).(scheduleRaceStore)
		return ok
	})

	// The two paths a registry change takes, driven for a bounded number of iterations from eight goroutines so
	// the test ends by WaitGroup synchronization rather than a wall-clock sleep.
	const hammerIters = 2000
	var hammer sync.WaitGroup
	for i := 0; i < 8; i++ {
		hammer.Add(1)
		go func() {
			defer hammer.Done()
			for j := 0; j < hammerIters; j++ {
				h.deleteExtensionSchedules(context.Background(), "race-ext")
				h.schedulesChanged()
				// Every reader goes through the same synchronized accessor.
				_ = h.schedules.storeFor(h)
				runtime.Gosched()
			}
		}()
	}
	hammer.Wait()
	cancel()
	select {
	case <-loopDone:
	case <-time.After(5 * time.Second):
		t.Fatal("scheduleLoop did not stop after cancel")
	}
	if got := h.schedules.storeFor(h); got == nil {
		t.Fatal("the loop did not resolve the Manager's schedule store")
	} else if _, ok := got.(scheduleRaceStore); !ok {
		t.Fatalf("resolved store = %T, want scheduleRaceStore", got)
	}
}

// TestScheduleReconcileConcurrentRegistryMutationsRace runs reconcile continuously while the registry's own
// locked mutation paths switch the extension on/off (writing Record.Enabled) and toggle one schedule contribution
// (replacing the effective Manifest). It uses a bare registry with no Manager change fan-out or program host, so the
// scheduler's walk is the only concurrent reader of the extension state. The walk must use Registry.Snapshots: with
// List() the race detector flags the unlocked reads of Record.Enabled and the Manifest against the registry's
// locked writes (#22929). The test is synchronization-driven (a stop channel plus WaitGroups), with no fixed sleep.
func TestScheduleReconcileConcurrentRegistryMutationsRace(t *testing.T) {
	h := newTestManager(t) // h.started is already closed; only the scheduler and its helpers are used.
	ps := newExtensionsWith(t.TempDir(), nil, h.logf, h)
	h.extensions = ps
	reg := ps.reg

	const id = "sched-registry-race"
	manifestJSON := fmt.Sprintf(`{"manifest_version":1,"id":%q,"name":"Schedule race","version":"1.0.0",
		"engines":{"extension_protocol":1},
		"runtime":{"command":{%q:"schedule"}},
		"contributes":{"schedules":[
			{"id":"water","title":"Water","every_minutes":5},
			{"id":"other","title":"Other","every_minutes":10}]}}`,
		id, runtime.GOOS+"-"+runtime.GOARCH)
	m, err := extension.Parse([]byte(manifestJSON))
	if err != nil {
		t.Fatal(err)
	}
	// AddBuiltin gives the entry a mutable record (AddHubJSON entries are read-only and refuse SetEnabled); the
	// scheduler only reads the registry, so no program or Manager change hook is involved.
	if err := reg.AddBuiltin(m, "", true); err != nil {
		t.Fatal(err)
	}
	if p := reg.Get(id); p != nil {
		p.Record.InstalledAt = time.Date(2026, 12, 5, 9, 0, 0, 123456000, time.UTC)
	}

	s, mem, _ := newTestScheduleScheduler(t, h)
	ctx := context.Background()
	keyWater := scheduleKey(id, "water")
	keyOther := scheduleKey(id, "other")

	// The first reconcile arms both jobs from the stable registry before the hammer starts.
	s.reconcile(ctx)
	if rows := scheduleRowMap(t, mem); len(rows) != 2 {
		t.Fatalf("initial reconcile armed %d rows, want 2", len(rows))
	}

	var recWg, mutWg sync.WaitGroup
	stop := make(chan struct{})
	recWg.Add(1)
	go func() {
		defer recWg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			s.reconcile(ctx)
			runtime.Gosched()
		}
	}()

	// One mutator alternates the whole-extension switch and the contribution switch so registry operations stay
	// serialized by the registry's own operation lock; 24 steps end with the extension enabled and water on.
	mutWg.Add(1)
	go func() {
		defer mutWg.Done()
		for i := 0; i < 24; i++ {
			switch {
			case i%2 == 0:
				on := (i/2)%2 == 1 // i=0 disables; i=2 enables; ... i=22 enables
				if err := reg.SetEnabled(ctx, id, on, "race"); err != nil {
					t.Errorf("SetEnabled(%v): %v", on, err)
					return
				}
			default:
				on := ((i-1)/2)%2 == 1 // i=1 switches water off; i=3 on; ... i=23 on
				if err := reg.SetContribution(ctx, id, "schedules", "water", on, "race"); err != nil {
					t.Errorf("SetContribution(water,%v): %v", on, err)
					return
				}
			}
		}
	}()

	mutWg.Wait()
	close(stop)
	recWg.Wait()

	// The registry is back to its fully on state; a final reconcile must arm both rows and leave none paused.
	s.reconcile(ctx)
	for _, key := range []db.ExtensionScheduleKey{keyWater, keyOther} {
		row := memScheduleRow(t, mem, key)
		if !row.PausedAt.IsZero() {
			t.Fatalf("final row %+v is paused at %v after the mutations ended on", key, row.PausedAt)
		}
	}
}

// The wait math picks the earliest due/lease wake, caps to the tick and floors at one second, and ignores paused rows.
func TestScheduleWait(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	key := scheduleKey("ext", "job")
	if d := scheduleWait(now, nil); d != scheduleTick {
		t.Fatalf("no rows wait = %v, want %v", d, scheduleTick)
	}
	rows := []db.ExtensionScheduleRow{{ExtensionScheduleKey: key, NextDue: now.Add(500 * time.Millisecond)}}
	if d := scheduleWait(now, rows); d != time.Second {
		t.Fatalf("near due wait = %v, want 1s floor", d)
	}
	rows = []db.ExtensionScheduleRow{{ExtensionScheduleKey: key, NextDue: now.Add(-time.Second)}}
	if d := scheduleWait(now, rows); d != time.Second {
		t.Fatalf("overdue wait = %v, want 1s floor", d)
	}
	rows = []db.ExtensionScheduleRow{{ExtensionScheduleKey: key, NextDue: now.Add(5 * time.Minute)}}
	if d := scheduleWait(now, rows); d != scheduleTick {
		t.Fatalf("far due wait = %v, want tick cap", d)
	}
	rows = []db.ExtensionScheduleRow{
		{ExtensionScheduleKey: key, PausedAt: now, NextDue: now.Add(time.Second)},
	}
	if d := scheduleWait(now, rows); d != scheduleTick {
		t.Fatalf("paused row wait = %v, want tick", d)
	}
	rows = []db.ExtensionScheduleRow{
		{ExtensionScheduleKey: key, NextDue: now.Add(5 * time.Minute)},
		{ExtensionScheduleKey: scheduleKey("ext", "leased"), LeaseToken: "tok", LeaseUntil: now.Add(20 * time.Second)},
	}
	if d := scheduleWait(now, rows); d != 20*time.Second {
		t.Fatalf("lease wake wait = %v, want 20s", d)
	}
}

// The trigger constructor maps manifest items to the canonical identity and first-occurrence rule.
func TestScheduleTriggerFromItem(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	loc := time.UTC
	trig, err := scheduleTriggerFromItem(wire.ScheduleItem{ID: "a", EveryMinutes: 30, Durable: true})
	if err != nil {
		t.Fatal(err)
	}
	if trig.canonical() != "every:30" || !trig.first(now, loc).Equal(now.Add(30*time.Minute)) || !trig.durable || trig.isCron {
		t.Fatalf("interval trigger = %+v", trig)
	}
	trig, err = scheduleTriggerFromItem(wire.ScheduleItem{ID: "b", Cron: "@daily"})
	if err != nil {
		t.Fatal(err)
	}
	// Expr keeps the alias as written (the parsed fields carry the expansion); canonical is the stored identity.
	if !trig.isCron || trig.canonical() != "cron:@daily" {
		t.Fatalf("alias cron trigger = %+v canonical %q", trig, trig.canonical())
	}
	if _, err := scheduleTriggerFromItem(wire.ScheduleItem{ID: "c", Cron: "not a cron"}); err == nil {
		t.Fatal("unparsable cron was accepted")
	}
}
