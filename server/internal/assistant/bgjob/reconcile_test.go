package bgjob

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/settings"
	w "github.com/nwverse/persona/server/internal/bgjobwire"
)

type reconcileFixture struct {
	*fixture
	jobs      map[string]w.Job
	profile   ownerProfile
	eligible  map[string]bool
	saves     int
	readError error
}

func newReconcileFixture(snapshots ...w.JobSnapshot) *reconcileFixture {
	if snapshots == nil {
		snapshots = []w.JobSnapshot{}
	}
	return &reconcileFixture{
		fixture:  &fixture{snapshots: snapshots},
		jobs:     map[string]w.Job{},
		profile:  ownerProfile{Main: "main", BackgroundSupervisor: "bg"},
		eligible: map[string]bool{"bg": true},
	}
}

func (f *reconcileFixture) JobStore() Store { return f }

func (f *reconcileFixture) HistorySupervisedJobs(context.Context) ([]w.Job, error) {
	if f.readError != nil {
		return nil, f.readError
	}
	out := make([]w.Job, 0, len(f.jobs))
	for _, j := range f.jobs {
		out = append(out, j)
	}
	return out, nil
}

func (f *reconcileFixture) Setting(_ context.Context, key string, out any) (bool, error) {
	if key == settings.ProfileKey {
		*out.(*ownerProfile) = f.profile
		return true, nil
	}
	*out.(*bool) = false
	return true, nil
}

func (f *reconcileFixture) SaveSupervisedJob(_ context.Context, j w.Job) error {
	cur, ok := f.jobs[string(j.ID)]
	if ok && cur.Revision != j.Revision {
		return errors.New("revision conflict")
	}
	j.Revision++
	f.jobs[string(j.ID)] = j
	f.saves++
	return nil
}

func (f *reconcileFixture) JobRoute(_ context.Context, id string) (string, string, bool, bool) {
	main := f.profile.Main
	if id == main {
		return main, "", false, true
	}
	if f.eligible[id] {
		return main, "parent", false, true
	}
	return main, "", true, false
}

func reconcileModule(f *reconcileFixture) *Module {
	m := New(f, f)
	return &m
}

func TestResolveJobOwnerPrecedence(t *testing.T) {
	eligible := func(id string) bool { return id == "main" || id == "bg" || id == "explicit" }
	tests := []struct {
		name                   string
		binding, mode, current string
		background, main, want string
	}{
		{"explicit binding", "explicit", "managed", "bg", "bg", "main", "explicit"},
		{"invalid explicit falls back", "gone", "managed", "bg", "bg", "main", "bg"},
		{"background default", "", "managed", "main", "bg", "main", "bg"},
		{"main fallback", "", "managed", "bg", "gone", "main", "main"},
		{"adopted owner preserved", "", "adopted", "explicit", "bg", "main", "explicit"},
		{"invalid adopted owner replaced", "", "adopted", "gone", "gone", "main", "main"},
		{"no eligible owner", "", "managed", "gone", "gone", "gone", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveJobOwner(tt.binding, tt.mode, tt.current, tt.background, tt.main, eligible)
			if got != tt.want {
				t.Fatalf("resolveJobOwner() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestReconcileCreatesUnavailableHistoryOnce(t *testing.T) {
	now := time.Date(2026, 12, 18, 6, 0, 0, 0, time.UTC)
	f := newReconcileFixture(w.JobSnapshot{JobKey: "source-a", State: w.StateUnavailable})
	m := reconcileModule(f)
	m.reconcileHistorySources(t.Context(), f, now)
	if len(f.jobs) != 1 {
		t.Fatalf("created %d jobs, want 1", len(f.jobs))
	}
	var j w.Job
	for _, got := range f.jobs {
		j = got
	}
	if j.ManagementMode != "managed" || j.SupervisorID != "bg" || !j.Enabled || j.ObservedState != w.StateUnknown {
		t.Fatalf("unexpected registration: %+v", j)
	}
	if j.DedupKey == "" || j.ProbeSpec.Source != "source-a" || j.NextPollAt != now {
		t.Fatalf("identity/scheduling not initialized: %+v", j)
	}
	saves := f.saves
	m.reconcileHistorySources(t.Context(), f, now.Add(3*time.Minute))
	if len(f.jobs) != 1 || f.saves != saves {
		t.Fatalf("second pass duplicated or rewrote the row: jobs=%d saves=%d", len(f.jobs), f.saves-saves)
	}
}

func TestReconcileTransfersOwnerWithoutResettingIncident(t *testing.T) {
	now := time.Date(2026, 12, 18, 6, 0, 0, 0, time.UTC)
	opened := now.Add(-2 * time.Hour)
	acked := now.Add(-time.Hour)
	until := now.Add(time.Hour)
	escalated := now.Add(-30 * time.Minute)
	j := w.Job{
		ID: "job-1", SupervisorID: "bg", ManagementMode: "managed", Enabled: true,
		ProbeKind: "builtin", ProbeTarget: "kb_history", ProbeSpec: w.ProbeSpec{Source: "source-a"},
		ObservedState: w.StateFailed, AlertState: "failed", IncidentSeq: 4,
		IncidentKey: "same-episode", IncidentOpenedAt: &opened, AckedAt: &acked, AckUntil: &until,
		AckNote: "looking", EscalatedAt: &escalated, NotifyCount: 3, Revision: 1,
		CreatedAt: now.Add(-day), UpdatedAt: now.Add(-time.Minute),
	}
	f := newReconcileFixture(w.JobSnapshot{JobKey: "source-a", State: w.StateFailed})
	f.jobs[string(j.ID)] = j
	f.profile.BackgroundSupervisor = "gone"
	m := reconcileModule(f)
	m.reconcileHistorySources(t.Context(), f, now)
	got := f.jobs[string(j.ID)]
	if got.SupervisorID != "main" {
		t.Fatalf("owner = %q, want main", got.SupervisorID)
	}
	if got.IncidentKey != j.IncidentKey || got.IncidentSeq != j.IncidentSeq ||
		!equalTime(got.IncidentOpenedAt, &opened) || !equalTime(got.AckedAt, &acked) ||
		!equalTime(got.AckUntil, &until) || got.AckNote != j.AckNote ||
		!equalTime(got.EscalatedAt, &escalated) {
		t.Fatalf("incident state changed: %+v", got)
	}
	if got.NotifyCount != 0 || got.LastNotifiedAt != nil {
		t.Fatalf("current episode was not made due once to the new owner: %+v", got)
	}
}

func TestReconcileRespectsOperatorDisableAndCompletedRow(t *testing.T) {
	now := time.Date(2026, 12, 18, 6, 0, 0, 0, time.UTC)
	disabled := w.Job{ID: "off", SupervisorID: "bg", ManagementMode: "managed", Enabled: false,
		ProbeSpec: w.ProbeSpec{Source: "off"}, ObservedState: w.StatePaused, Revision: 1}
	completed := w.Job{ID: "done", SupervisorID: "bg", ManagementMode: "managed", Enabled: true,
		ProbeSpec: w.ProbeSpec{Source: "done"}, ObservedState: w.StateCompleted, Revision: 1}
	f := newReconcileFixture(
		w.JobSnapshot{JobKey: "off", State: w.StateRunning},
		w.JobSnapshot{JobKey: "done", State: w.StateCompleted},
	)
	f.jobs["off"], f.jobs["done"] = disabled, completed
	m := reconcileModule(f)
	m.reconcileHistorySources(t.Context(), f, now)
	if got := f.jobs["off"]; got.Enabled || got.ReconcileSuspended {
		t.Fatalf("operator disable was overwritten: %+v", got)
	}
	if len(f.jobs) != 2 {
		t.Fatalf("completed source produced a duplicate: %d", len(f.jobs))
	}
}

func TestReconcileDetectsDuplicateCandidates(t *testing.T) {
	now := time.Date(2026, 12, 18, 6, 0, 0, 0, time.UTC)
	f := newReconcileFixture(w.JobSnapshot{JobKey: "source-a", State: w.StateRunning})
	for _, id := range []string{"a", "b"} {
		f.jobs[id] = w.Job{ID: w.JobID(id), SupervisorID: "bg", ManagementMode: "managed", Enabled: true,
			ProbeSpec: w.ProbeSpec{Source: "source-a"}, ObservedState: w.StateFailed, Revision: 1}
	}
	m := reconcileModule(f)
	saves := f.saves
	m.reconcileHistorySources(t.Context(), f, now)
	if f.saves != saves {
		t.Fatal("duplicate candidates must not be silently rewritten")
	}
	if m.lastCoverage == "" || !strings.Contains(m.lastCoverage, "duplicate=1") {
		t.Fatalf("duplicate not reported: %q", m.lastCoverage)
	}
}

func TestReconcileGlobalDisableAndReenable(t *testing.T) {
	now := time.Date(2026, 12, 18, 6, 0, 0, 0, time.UTC)
	j := w.Job{ID: "job-1", SupervisorID: "bg", ManagementMode: "managed", Enabled: true,
		ProbeSpec: w.ProbeSpec{Source: "source-a"}, ObservedState: w.StateRunning, Revision: 1}
	f := newReconcileFixture(w.JobSnapshot{State: w.StateUnavailable, Expected: true, ReasonCode: "intentional_stop"})
	f.jobs["job-1"] = j
	m := reconcileModule(f)
	m.reconcileHistorySources(t.Context(), f, now)
	if got := f.jobs["job-1"]; got.Enabled || !got.ReconcileSuspended {
		t.Fatalf("global disable did not suspend the managed row: %+v", got)
	}

	f.snapshots = []w.JobSnapshot{{JobKey: "source-a", State: w.StateRunning}}
	m.reconcileHistorySources(t.Context(), f, now.Add(3*time.Minute))
	if got := f.jobs["job-1"]; !got.Enabled || got.ReconcileSuspended {
		t.Fatalf("re-enable did not restore the row: %+v", got)
	}
}

func TestReconcileRemovedSourceGrace(t *testing.T) {
	now := time.Date(2026, 12, 18, 6, 0, 0, 0, time.UTC)
	j := w.Job{ID: "job-1", SupervisorID: "bg", ManagementMode: "managed", Enabled: true,
		ProbeSpec: w.ProbeSpec{Source: "removed"}, ObservedState: w.StateRunning, Revision: 1}
	f := newReconcileFixture()
	f.jobs["job-1"] = j
	m := reconcileModule(f)
	m.reconcileHistorySources(t.Context(), f, now)
	if got := f.jobs["job-1"]; !got.Enabled {
		t.Fatal("source disabled before the grace period")
	}
	m.reconcileHistorySources(t.Context(), f, now.Add(2*time.Minute))
	if got := f.jobs["job-1"]; !got.Enabled {
		t.Fatal("early repeat disabled the source")
	}
	m.reconcileHistorySources(t.Context(), f, now.Add(removedSourceGrace+time.Minute))
	if got := f.jobs["job-1"]; got.Enabled || !got.ReconcileSuspended {
		t.Fatalf("removed source was not suspended after grace: %+v", got)
	}
}

func TestHistoryCoverageStatusReportsGapsWithoutProbePayloads(t *testing.T) {
	now := time.Date(2026, 12, 18, 6, 0, 0, 0, time.UTC)
	f := newReconcileFixture(
		w.JobSnapshot{JobKey: "missing-source", State: w.StateUnavailable},
		w.JobSnapshot{JobKey: "dup-source", State: w.StateFailed},
		w.JobSnapshot{JobKey: "ok-source", State: w.StateRunning},
	)
	for _, id := range []string{"dup-a", "dup-b"} {
		f.jobs[id] = w.Job{ID: w.JobID(id), SupervisorID: "bg", ManagementMode: "managed",
			Enabled: true, ProbeSpec: w.ProbeSpec{Source: "dup-source"}, ObservedState: w.StateFailed}
	}
	f.jobs["ok"] = w.Job{ID: "ok", SupervisorID: "bg", ManagementMode: "adopted", Enabled: true,
		ProbeSpec: w.ProbeSpec{Source: "ok-source"}, ObservedState: w.StateRunning}
	f.jobs["orphan"] = w.Job{ID: "orphan", SupervisorID: "gone", ManagementMode: "managed",
		Enabled: false, ReconcileSuspended: true, ProbeSpec: w.ProbeSpec{Source: "removed-source"},
		ObservedState: w.StatePaused, UpdatedAt: now}
	m := reconcileModule(f)
	report, err := m.historyCoverage(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if report.Desired != 3 || report.Registered != 4 || report.Missing != 1 ||
		len(report.DuplicateJobs) != 2 || len(report.OrphanedJobs) != 1 || len(report.Unroutable) != 1 ||
		report.Disabled != 1 || report.Suspended != 1 || report.Management["managed"] != 3 {
		t.Fatalf("unexpected coverage: %+v", report)
	}

	f.caller = w.Caller{Session: "main", Main: true, Trusted: true}
	raw, err := m.call(t.Context(), "bgjob_status", []byte(`{"job_id":"coverage"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(raw, `"missing":1`) ||
		!strings.Contains(raw, `"orphaned_jobs":["orphan"]`) ||
		!strings.Contains(raw, `"unroutable":["orphan"]`) {
		t.Fatalf("status JSON lacks coverage facts: %s", raw)
	}
	f.caller = w.Caller{Session: "lead", Leader: true, Trusted: true}
	if _, err := m.call(t.Context(), "bgjob_status", []byte(`{"job_id":"coverage"}`)); !errors.Is(err, errDenied) {
		t.Fatalf("non-main coverage access: %v", err)
	}
}

func TestJobUpdateOwnsEnabledAndResetsChangedOwnerReminder(t *testing.T) {
	now := time.Date(2026, 12, 18, 6, 0, 0, 0, time.UTC)
	j := w.Job{Title: "Synthetic", Enabled: false, ReconcileSuspended: true, SupervisorID: "old",
		IncidentOpenedAt: &now, NotifyCount: 3, LastNotifiedAt: &now, PollIntervalSec: 60,
		StepTimeoutSec: 900, MaxRestSec: 86400, EscalateAfterSec: 1800}
	disabled := false
	if err := (options{Enabled: &disabled}).apply(&j); err != nil {
		t.Fatal(err)
	}
	if j.Enabled || j.ReconcileSuspended {
		t.Fatalf("explicit disabled edit did not take ownership: %+v", j)
	}
	owner := "new"
	if err := (options{SupervisorID: &owner}).apply(&j); err != nil {
		t.Fatal(err)
	}
	if j.OwnerBinding != "new" || j.SupervisorID != "new" || j.NotifyCount != 0 || j.LastNotifiedAt != nil {
		t.Fatalf("owner change did not reset only the reminder backoff: %+v", j)
	}
	if j.IncidentOpenedAt != &now || j.IncidentSeq != 0 {
		t.Fatal("owner edit must preserve the incident")
	}
}

func TestReconcileRetriesFailedReadAndForcedWakeBypassesThrottle(t *testing.T) {
	now := time.Date(2026, 12, 18, 6, 0, 0, 0, time.UTC)
	f := newReconcileFixture(w.JobSnapshot{JobKey: "source-a", State: w.StateRunning})
	f.readError = errors.New("temporary read failure")
	m := reconcileModule(f)
	m.reconcileHistorySources(t.Context(), f, now)
	if m.reconcileLast != (time.Time{}) {
		t.Fatal("failed read advanced the throttle")
	}
	f.readError = nil
	m.reconcileHistorySources(t.Context(), f, now.Add(time.Second))
	if len(f.jobs) != 1 || m.reconcileLast.IsZero() {
		t.Fatal("retry did not converge after a failed read")
	}
	reads := f.reads
	m.reconcileHistorySources(t.Context(), f, now.Add(2*time.Second))
	if f.reads != reads {
		t.Fatal("ordinary repeat was throttled")
	}
	m.reconcileHistorySources(t.Context(), f, now.Add(3*time.Second), true)
	if f.reads == reads {
		t.Fatal("forced source wake did not bypass the throttle")
	}
}

func TestReconcileGlobalStopDoesNotCountOrphans(t *testing.T) {
	now := time.Date(2026, 12, 18, 6, 0, 0, 0, time.UTC)
	f := newReconcileFixture(w.JobSnapshot{State: w.StateUnavailable, Expected: true, ReasonCode: "intentional_stop"})
	f.jobs["manual"] = w.Job{ID: "manual", SupervisorID: "bg", ManagementMode: "manual", Enabled: true,
		ProbeSpec: w.ProbeSpec{Source: "removed"}, ObservedState: w.StateFailed}
	m := reconcileModule(f)
	m.reconcileHistorySources(t.Context(), f, now)
	if !strings.Contains(m.lastCoverage, "orphaned=0") {
		t.Fatalf("global stop counted an orphan: %q", m.lastCoverage)
	}
}

func TestHistoryCoverageOmitsCompletedFromActionableLists(t *testing.T) {
	now := time.Date(2026, 12, 18, 6, 0, 0, 0, time.UTC)
	f := newReconcileFixture()
	f.jobs["done"] = w.Job{ID: "done", SupervisorID: "gone", ManagementMode: "managed", Enabled: false,
		ProbeSpec: w.ProbeSpec{Source: "removed"}, ObservedState: w.StateCompleted, UpdatedAt: now}
	m := reconcileModule(f)
	r, err := m.historyCoverage(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.OrphanedJobs) != 0 || len(r.Unroutable) != 0 {
		t.Fatalf("completed row became actionable: %+v", r)
	}
}

func TestReconcileMatchesSourceByCanonicalDedupKey(t *testing.T) {
	now := time.Date(2026, 12, 18, 6, 0, 0, 0, time.UTC)
	source := " source|a% "
	f := newReconcileFixture(w.JobSnapshot{JobKey: source, State: w.StateRunning})
	f.jobs["existing"] = w.Job{ID: "existing", SupervisorID: "bg", ManagementMode: "managed", Enabled: true,
		DedupKey: historyIdentity(source), ProbeSpec: w.ProbeSpec{Source: source}, ObservedState: w.StateRunning}
	m := reconcileModule(f)
	m.reconcileHistorySources(t.Context(), f, now)
	if len(f.jobs) != 1 || f.saves != 0 {
		t.Fatalf("canonical identity did not adopt the existing row: jobs=%d saves=%d", len(f.jobs), f.saves)
	}
}

func equalTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

const day = 24 * time.Hour
