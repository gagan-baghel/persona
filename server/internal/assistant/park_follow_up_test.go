//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
)

func TestParkContactRedFlagProducesSupervisorSignal(t *testing.T) {
	s, _, task := newSupervisedService(t)
	holdDigest(s)
	now := time.Now()
	a := mergePark(externalPRSource)
	e := a["evidence"].(map[string]any)
	e["contact"].(map[string]any)["sent_at"] = now.Add(-73 * time.Hour).Format(time.RFC3339)
	if _, err := reviewErr(s, task.ID, a); err != nil {
		t.Fatal(err)
	}
	got := todoNow(s, task.ID)
	sigs := watchSignals(got, nil, now)
	if len(sigs) != 1 || sigs[0].Kind != "park_contact_due" {
		t.Fatalf("the red contact label should have a supervisor signal before the deadline: %v", sigs)
	}
	if sigs := watchSignals(got, nil, now.Add(-2*time.Hour)); len(sigs) != 0 {
		t.Fatalf("the contact was not due: %v", sigs)
	}
	if _, ok := s.digestEntry(context.Background(), sigs[0], ""); !ok {
		t.Fatal("the minute watch produced an undeliverable follow-up")
	}
}

func TestParkReadyPRUsesCurrentHeadAndFreshFacts(t *testing.T) {
	s, _, task := newSupervisedService(t)
	holdDigest(s)
	ctx := context.Background()
	s.setTaskStage(ctx, task.ID, "review", externalPRSource) // its own PR: a PR it only waits on is not its to chase
	if _, err := reviewErr(s, task.ID, externalPRParkArgs(externalPRSource)); err != nil {
		t.Fatal(err)
	}
	park := todoNow(s, task.ID).Supervision.parking()
	start := park.At.Add(time.Minute)
	reviewed := false // a provider read verified that the existing approval applies to an older head
	pr := TodoPRStatus{URL: externalPRSource, State: "open", HeadOID: "a", Review: "approved", currentHeadReviewed: &reviewed}
	apply := func(at time.Time) {
		t.Helper()
		pr.CheckedAt = at
		if err := s.applyPRStatus(ctx, todoNow(s, task.ID), pr); err != nil {
			t.Fatal(err)
		}
	}
	hasSignal := func(at time.Time) bool {
		return slices.ContainsFunc(watchSignals(todoNow(s, task.ID), nil, at), func(g superviseSignal) bool {
			return g.Kind == "park_pr_review_due" && strings.Contains(g.Detail, pr.HeadOID)
		})
	}
	apply(start)
	due := start.Add(72 * time.Hour)
	if hasSignal(due) {
		t.Fatal("stale facts claimed that the PR still had no review")
	}
	apply(due)
	if !hasSignal(due) {
		t.Fatal("an older approval hid the unreviewed head")
	}
	pr.HeadOID = "b"
	apply(due.Add(time.Minute))
	if hasSignal(due.Add(time.Minute)) {
		t.Fatal("pushing a new head must start a new timer")
	}
	yes := true
	pr.currentHeadReviewed = &yes
	apply(due.Add(73 * time.Hour))
	if hasSignal(due.Add(73 * time.Hour)) {
		t.Fatal("a current-head review must clear the reminder")
	}
	pr.Draft, pr.currentHeadReviewed = true, &reviewed
	apply(due.Add(74 * time.Hour))
	if hasSignal(due.Add(74 * time.Hour)) {
		t.Fatal("a draft cannot accrue ready time")
	}
	pr.Draft = false
	apply(due.Add(75 * time.Hour))
	if hasSignal(due.Add(75 * time.Hour)) {
		t.Fatal("a new ready period must start after draft")
	}
}

func TestExhaustedParkReminderAppearsInBriefingUntilHandled(t *testing.T) {
	s, _, task := newSupervisedService(t)
	holdDigest(s)
	ctx := context.Background()
	if _, err := reviewErr(s, task.ID, externalPRParkArgs(externalPRSource)); err != nil {
		t.Fatal(err)
	}
	until := todoNow(s, task.ID).Supervision.parking().Until
	_, _, err := s.updateSupervision(ctx, task.ID, func(v *Supervision) bool {
		p := v.parking()
		p.DueAt, p.DueResends = until.Add(3*time.Hour), maxParkedDueResends
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	at := until.Add(4 * time.Hour)
	row := func() string {
		t.Helper()
		got := todoNow(s, task.ID)
		w, ok := s.briefTaskWait(ctx, got, nil, nil, nil, at, nil, nil, nil, nil)
		if !ok {
			return ""
		}
		return briefWaitLine(i18n.En, w, at, time.UTC)
	}
	if line := row(); !strings.Contains(line, "follow-up needed") || !strings.Contains(line, i18n.T(s.botLang(ctx), "assistant-briefing.park_reminder_unconfirmed")) {
		t.Fatalf("exhausted park should be visible without claiming delivery: %q", line)
	}
	p := todoNow(s, task.ID).Supervision.parking()
	s.relayDelivered(ctx, "conv1", relayMsg{Tool: superviseTool, Signals: encodeDigestSignals([]superviseSignal{
		{Todo: task.ID, Kind: sigParkedDue, Key: parkKey(p)},
	})})
	if line := row(); !strings.Contains(line, i18n.T(s.botLang(ctx), "assistant-briefing.park_reminder_delivered")) {
		t.Fatalf("confirmed delivery must be distinct from handling: %q", line)
	}
	if _, _, err := s.updateSupervision(ctx, task.ID, func(v *Supervision) bool {
		v.State = reviewPending
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if line := row(); strings.Contains(line, "follow-up needed") {
		t.Fatalf("resolved park was still in briefing: %q", line)
	}
}
