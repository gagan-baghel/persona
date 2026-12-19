package reconcile

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

func TestPRProbeRequiresCompleteMergedUnion(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	t.Run("cached merged PR", func(t *testing.T) {
		h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
		h.snapshot.PR = []PRFact{{URL: "https://forge.example/pr/1", Merged: true, ObservedAt: now.Add(-time.Minute)}}
		if err := h.reconciler.Reconcile(context.Background(), h.store.todos["todo_1"], ModeRepair, false); err != nil {
			t.Fatal(err)
		}
		p := h.store.proposal(t)
		if p.EvidenceKind != KindPRMerged || p.ProofRef != "https://forge.example/pr/1" || len(h.closes) != 0 {
			t.Fatalf("proposal=%+v closes=%d", p, len(h.closes))
		}
	})
	t.Run("persisted follow-up only after cold start", func(t *testing.T) {
		h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
		h.store.observations["todo_1"] = []db.TodoPRMergeObservation{{TodoID: "todo_1", URL: "https://forge.example/pr/2",
			State: "merged", ObservedAt: timePointer(now.Add(-time.Minute))}}
		if err := h.reconciler.Reconcile(context.Background(), h.store.todos["todo_1"], ModeRepair, false); err != nil {
			t.Fatal(err)
		}
		if got := h.store.proposal(t).EvidenceKind; got != KindPRMerged {
			t.Fatalf("kind=%q", got)
		}
	})
	t.Run("union has two merged PRs", func(t *testing.T) {
		h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
		h.snapshot.PR = []PRFact{{URL: "https://forge.example/pr/1", Merged: true, ObservedAt: now}}
		h.store.observations["todo_1"] = []db.TodoPRMergeObservation{{TodoID: "todo_1", URL: "https://forge.example/pr/2",
			State: "merged", ObservedAt: timePointer(now)}}
		if err := h.reconciler.Reconcile(context.Background(), h.store.todos["todo_1"], ModeRepair, false); err != nil {
			t.Fatal(err)
		}
		if p := h.store.proposal(t); p.ExternalRef != "https://forge.example/pr/1,https://forge.example/pr/2" {
			t.Fatalf("incomplete union: %+v", p)
		}
	})
	t.Run("open persisted PR blocks merged memory PR", func(t *testing.T) {
		h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
		h.snapshot.PR = []PRFact{{URL: "https://forge.example/pr/1", Merged: true, ObservedAt: now}}
		h.store.observations["todo_1"] = []db.TodoPRMergeObservation{{TodoID: "todo_1", URL: "https://forge.example/pr/2",
			State: "open", ObservedAt: timePointer(now)}}
		if err := h.reconciler.Reconcile(context.Background(), h.store.todos["todo_1"], ModeAuto, true); err != nil {
			t.Fatal(err)
		}
		h.assertNoAction(t)
	})
	t.Run("duplicates dedup before all merged", func(t *testing.T) {
		h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
		fact := PRFact{URL: "https://forge.example/pr/1/", Merged: true, ObservedAt: now}
		h.snapshot.PR = []PRFact{fact, fact}
		if err := h.reconciler.Reconcile(context.Background(), h.store.todos["todo_1"], ModeRepair, false); err != nil {
			t.Fatal(err)
		}
		if p := h.store.proposal(t); p.Summary != "All 1 associated PR(s) are merged in cached forge state" {
			t.Fatalf("not deduplicated: %+v", p)
		}
	})
	t.Run("merged PR status survives its bare PR URL placeholder", func(t *testing.T) {
		h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
		h.snapshot.PR = []PRFact{{URL: "https://forge.example/pr/1", State: "merged", Merged: true, ObservedAt: now},
			{URL: "https://forge.example/pr/1"}}
		if err := h.reconciler.Reconcile(context.Background(), h.store.todos["todo_1"], ModeRepair, false); err != nil {
			t.Fatal(err)
		}
		if got := h.store.proposal(t).EvidenceKind; got != KindPRMerged {
			t.Fatalf("kind=%q, want pr_merged", got)
		}
	})
	t.Run("bare PR URL is completed by persisted follow-up", func(t *testing.T) {
		h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
		h.snapshot.PR = []PRFact{{URL: "https://forge.example/pr/1"}}
		h.store.observations["todo_1"] = []db.TodoPRMergeObservation{{TodoID: "todo_1", URL: "https://forge.example/pr/1",
			State: "merged", ObservedAt: timePointer(now)}}
		if err := h.reconciler.Reconcile(context.Background(), h.store.todos["todo_1"], ModeRepair, false); err != nil {
			t.Fatal(err)
		}
		if got := h.store.proposal(t).EvidenceKind; got != KindPRMerged {
			t.Fatalf("kind=%q, want pr_merged", got)
		}
	})
	t.Run("second unobserved bare PR keeps complete set inconclusive", func(t *testing.T) {
		h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
		h.snapshot.PR = []PRFact{{URL: "https://forge.example/pr/1", Merged: true, ObservedAt: now},
			{URL: "https://forge.example/pr/1"}, {URL: "https://forge.example/pr/2"}}
		if err := h.reconciler.Reconcile(context.Background(), h.store.todos["todo_1"], ModeAuto, true); err != nil {
			t.Fatal(err)
		}
		h.assertNoAction(t)
	})
	t.Run("nonempty open state without timestamp still poisons merged evidence", func(t *testing.T) {
		h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
		h.snapshot.PR = []PRFact{{URL: "https://forge.example/pr/1", Merged: true, ObservedAt: now},
			{URL: "https://forge.example/pr/1", State: "open"}}
		if err := h.reconciler.Reconcile(context.Background(), h.store.todos["todo_1"], ModeAuto, true); err != nil {
			t.Fatal(err)
		}
		h.assertNoAction(t)
	})
	for _, tc := range []struct {
		name     string
		snapshot Snapshot
		err      error
	}{
		{name: "pending", snapshot: Snapshot{PR: []PRFact{{URL: "https://forge.example/pr/1", State: "pending", ObservedAt: now}}}},
		{name: "unknown", snapshot: Snapshot{PR: []PRFact{{URL: "https://forge.example/pr/1", State: "unknown"}}}},
		{name: "open", snapshot: Snapshot{PR: []PRFact{{URL: "https://forge.example/pr/1", State: "open", ObservedAt: now}}}},
		{name: "snapshot error", err: errors.New("todo snapshot unavailable")},
		{name: "newer open wins over older merged", snapshot: Snapshot{PR: []PRFact{
			{URL: "https://forge.example/pr/1", Merged: true, ObservedAt: now.Add(-time.Minute)},
			{URL: "https://forge.example/pr/1", State: "open", ObservedAt: now},
		}}},
		{name: "same time conflict stays open", snapshot: Snapshot{PR: []PRFact{
			{URL: "https://forge.example/pr/1", Merged: true, ObservedAt: now},
			{URL: "https://forge.example/pr/1", State: "open", ObservedAt: now},
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
			h.snapshot, h.snapshotErr = tc.snapshot, tc.err
			if err := h.reconciler.Reconcile(context.Background(), h.store.todos["todo_1"], ModeAuto, true); err != nil {
				t.Fatal(err)
			}
			h.assertNoAction(t)
		})
	}
	t.Run("newer merged supersedes older open", func(t *testing.T) {
		h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
		h.snapshot.PR = []PRFact{{URL: "https://forge.example/pr/1", State: "open", ObservedAt: now.Add(-time.Minute)},
			{URL: "https://forge.example/pr/1", Merged: true, ObservedAt: now}}
		if err := h.reconciler.Reconcile(context.Background(), h.store.todos["todo_1"], ModeRepair, false); err != nil {
			t.Fatal(err)
		}
		if len(h.store.proposals) != 1 {
			t.Fatal("newer merged observation was not used")
		}
	})
}

func TestPRCloseRequiresNoActiveBlockersOrOpenChildren(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		snapshot   Snapshot
		blockerErr error
		blockers   []db.TodoBlockerRow
	}{
		{name: "active blocker", blockers: []db.TodoBlockerRow{{ID: "active", State: db.TodoBlockerStateActive}}},
		{name: "unknown blocker", blockers: []db.TodoBlockerRow{{ID: "unknown", State: "unknown"}}},
		{name: "unfinished child", snapshot: Snapshot{OpenChildren: true}},
		{name: "blocker read failure", blockerErr: errors.New("blockers unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
			h.snapshot = tc.snapshot
			h.snapshot.PR = []PRFact{{URL: "https://forge.example/pr/1", Merged: true, ObservedAt: now}}
			h.store.blockerErr, h.store.blockers["todo_1"] = tc.blockerErr, tc.blockers
			if err := h.reconciler.Reconcile(context.Background(), h.store.todos["todo_1"], ModeAuto, true); err != nil {
				t.Fatal(err)
			}
			h.assertNoAction(t)
		})
	}
}

func TestSatisfiedDependencyIsOnlyAWakeSignal(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	// B depends on A. Even when A is done and B's persisted todo_done edge is satisfied, B has not started or completed.
	h := newHarness(db.TodoRow{ID: "todo_B", CreatedAt: now.Add(-time.Hour)}, now)
	h.store.todos["todo_A"] = db.TodoRow{ID: "todo_A", CreatedAt: now.Add(-2 * time.Hour), DoneAt: &now}
	h.store.blockers["todo_B"] = []db.TodoBlockerRow{{ID: "depends_A", TargetRef: "todo_A", State: db.TodoBlockerStateSatisfied,
		ResolvedAt: timePointer(now)}}
	if err := h.reconciler.Reconcile(context.Background(), h.store.todos["todo_B"], ModeAuto, true); err != nil {
		t.Fatal(err)
	}
	if len(h.store.proposals) != 0 || len(h.closes) != 0 || h.store.todos["todo_B"].DoneAt != nil {
		t.Fatalf("dependency wake became B completion: proposals=%d closes=%+v", len(h.store.proposals), h.closes)
	}
	// Direct injection cannot resurrect the removed close evidence kind.
	legacy := Evidence{Grade: GradeA, Kind: Kind("blocker_resolved"), Source: "todo_blockers", ExternalRef: "depends_A",
		Summary: "dependency resolved", ObservedAt: now}
	proposal, err := h.reconciler.apply(context.Background(), h.store.todos["todo_B"], legacy, ModeAuto, true, false)
	if err != nil || proposal != nil || len(h.closes) != 0 {
		t.Fatalf("legacy blocker evidence acted: proposal=%+v err=%v", proposal, err)
	}
}

func TestMachineRecoveryNeverProducesCloseEvidence(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	row := db.TodoRow{ID: "todo_watch", CreatedAt: now.Add(-time.Hour), WaitingKind: db.WaitingKindExternal, WaitingOn: "machine_offline",
		Responsible: &db.TodoResponsible{Kind: db.ResponsibleSession, MachineID: "machine-a"}}
	h := newHarness(row, now)
	if err := h.reconciler.Reconcile(context.Background(), row, ModeAuto, true); err != nil {
		t.Fatal(err)
	}
	h.assertNoAction(t)
	legacy := Evidence{Grade: GradeA, Kind: Kind("machine_online"), Source: "machines", ExternalRef: "machine-a",
		Summary: "machine can resume work", ObservedAt: now}
	proposal, err := h.reconciler.apply(context.Background(), row, legacy, ModeAuto, true, false)
	if err != nil || proposal != nil || len(h.closes) != 0 {
		t.Fatalf("machine recovery acted as completion: proposal=%+v err=%v", proposal, err)
	}
}

func TestRecipientInvalidIsStickyObservationOnly(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		mode string
		code int
		want bool
	}{
		{name: "inactive repair", mode: ModeRepair, code: 311176, want: true},
		{name: "unreachable auto", mode: ModeAuto, code: 230006, want: true},
		{name: "recipient refused", mode: ModeRepair, code: 230013, want: true},
		{name: "observe", mode: ModeObserve, code: 311176},
		{name: "off", mode: ModeOff, code: 311176},
		{name: "rate limited", mode: ModeRepair, code: 429},
		{name: "server error", mode: ModeRepair, code: 503},
		{name: "chat refusal", mode: ModeRepair, code: 230002},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-time.Hour)}, now)
			if err := h.reconciler.RecipientInvalid(context.Background(), "todo_1", tc.mode, tc.code); err != nil {
				t.Fatal(err)
			}
			row := h.store.todos["todo_1"]
			if row.DoneAt != nil || len(h.closes) != 0 || len(h.store.proposals) != 0 {
				t.Fatalf("recipient report changed completion: row=%+v closes=%d", row, len(h.closes))
			}
			if tc.want && (row.LifecycleState != db.ItemLifecycleRecipientInvalid || len(h.store.recipientMark) != 1) {
				t.Fatalf("row=%+v marks=%v", row, h.store.recipientMark)
			}
			if !tc.want && (row.LifecycleState != "" || len(h.store.recipientMark) != 0) {
				t.Fatalf("unexpected recipient state: row=%+v marks=%v", row, h.store.recipientMark)
			}
		})
	}
}

func TestExternalAttestationRejectsUnverifiableOrWrongRound(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		mutate func(*ExternalAttestation)
	}{
		{name: "missing proof", mutate: func(in *ExternalAttestation) { in.ProofURL = "" }},
		{name: "http proof", mutate: func(in *ExternalAttestation) { in.ProofURL = "http://proof.example/run-1" }},
		{name: "proof credentials", mutate: func(in *ExternalAttestation) { in.ProofURL = "https://user:pass@proof.example/run-1" }},
		{name: "missing source", mutate: func(in *ExternalAttestation) { in.Source = "" }},
		{name: "missing external ref", mutate: func(in *ExternalAttestation) { in.ExternalRef = "" }},
		{name: "missing summary", mutate: func(in *ExternalAttestation) { in.Summary = "" }},
		{name: "zero observation", mutate: func(in *ExternalAttestation) { in.ObservedAt = time.Time{} }},
		{name: "before todo", mutate: func(in *ExternalAttestation) { in.ObservedAt = now.Add(-3 * time.Hour) }},
		{name: "future observation", mutate: func(in *ExternalAttestation) { in.ObservedAt = now.Add(time.Hour) }},
		{name: "oversized proof", mutate: func(in *ExternalAttestation) { in.ProofURL = "https://proof.example/" + strings.Repeat("a", 2050) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
			in := h.attestation("todo_1")
			tc.mutate(&in)
			proposal, err := h.reconciler.ExternalAttestation(context.Background(), ModeAuto, true, in)
			if err != nil || proposal != nil {
				t.Fatalf("proposal=%+v err=%v", proposal, err)
			}
			h.assertNoAction(t)
		})
	}
}

func TestEvidenceIdentityIgnoresSummaryAndObservationTime(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	h := newHarness(db.TodoRow{ID: "todo_1", CreatedAt: now.Add(-2 * time.Hour)}, now)
	in := h.attestation("todo_1")
	first, err := h.reconciler.ExternalAttestation(context.Background(), ModeRepair, false, in)
	if err != nil || first == nil {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	in.Summary, in.ObservedAt = "A refreshed summary of the same receipt", now
	second, err := h.reconciler.ExternalAttestation(context.Background(), ModeRepair, false, in)
	if err != nil || second == nil || second.ID != first.ID || len(h.store.proposals) != 1 {
		t.Fatalf("second=%+v err=%v proposals=%d", second, err, len(h.store.proposals))
	}
	in.ExternalRef = "run-2"
	in.ProofURL = "https://proof.example/run-2"
	third, err := h.reconciler.ExternalAttestation(context.Background(), ModeRepair, false, in)
	if err != nil || third == nil || third.ID == first.ID || len(h.store.proposals) != 2 {
		t.Fatalf("new evidence was suppressed: third=%+v err=%v proposals=%d", third, err, len(h.store.proposals))
	}
	if strings.TrimSpace(third.EvidenceFingerprint) == first.EvidenceFingerprint {
		t.Fatal("new external ref retained the old fingerprint")
	}
}

func timePointer(at time.Time) *time.Time { return &at }
