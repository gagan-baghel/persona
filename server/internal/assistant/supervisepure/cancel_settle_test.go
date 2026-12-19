package supervisepure

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestCancelledTaskReason(t *testing.T) {
	if got := CancelledTaskReason("todo_1", "  superseded\nby new plan  "); got != "Task todo_1 was cancelled: superseded by new plan" {
		t.Fatalf("with id and note = %q", got)
	}
	if got := CancelledTaskReason("todo_1", ""); got != "Task todo_1 was cancelled." {
		t.Fatalf("with id only = %q", got)
	}
	if got := CancelledTaskReason("", "no longer needed"); got != "Task was cancelled: no longer needed" {
		t.Fatalf("with note only = %q", got)
	}
	if got := CancelledTaskReason("", "   "); got != "Task was cancelled." {
		t.Fatalf("empty = %q", got)
	}
}

func TestCancelledTaskCardResolution(t *testing.T) {
	reason := "Task todo_1 was cancelled: no longer needed"

	perm, ok := CancelledTaskCardResolution(proto.IxPermission, reason)
	if !ok || perm.Allow == nil || *perm.Allow || perm.AnsweredBy != proto.AnsweredByAssistant || perm.Reason != reason || perm.Message != reason || perm.Remembered {
		t.Fatalf("permission resolution = %+v, ok=%v", perm, ok)
	}

	plan, ok := CancelledTaskCardResolution(proto.IxPlan, reason)
	if !ok || plan.Approve == nil || *plan.Approve || plan.AnsweredBy != proto.AnsweredByAssistant || plan.Reason != reason || plan.Feedback != reason {
		t.Fatalf("plan resolution = %+v, ok=%v", plan, ok)
	}

	screen, ok := CancelledTaskCardResolution(proto.IxScreen, reason)
	if !ok || !screen.Dismiss || screen.Cancel || screen.AnsweredBy != proto.AnsweredByAssistant || screen.Reason != reason {
		t.Fatalf("screen resolution = %+v, ok=%v", screen, ok)
	}

	question, ok := CancelledTaskCardResolution(proto.IxQuestion, reason)
	if !ok || !question.Dismiss || question.Cancel || question.AnsweredBy != proto.AnsweredByAssistant || question.Reason != reason {
		t.Fatalf("question resolution = %+v, ok=%v", question, ok)
	}

	elicitation, ok := CancelledTaskCardResolution(proto.IxElicitation, reason)
	if !ok || !elicitation.Dismiss || elicitation.Action != "cancel" || elicitation.Reason != reason {
		t.Fatalf("elicitation resolution = %+v, ok=%v", elicitation, ok)
	}

	if _, ok := CancelledTaskCardResolution("unknown_kind", reason); ok {
		t.Fatal("unsupported kind must not resolve")
	}
}

func TestExclusiveCancelledAgentsFiltersProtectedAndShared(t *testing.T) {
	candidates := [][2]string{
		{"box", "worker-1"},
		{"box", "worker-1"}, // duplicate
		{"box", "shared-1"},
		{"server", "main-conv"},
		{"server", "dir-lead"},
		{"", "no-machine"},
		{"box", ""},
		{"box", "worker-2"},
	}
	protected := map[string]bool{"main-conv": true, "dir-lead": true}
	shared := map[[2]string]bool{{"box", "shared-1"}: true}

	got := ExclusiveCancelledAgents(candidates, protected, shared)
	want := [][2]string{{"box", "worker-1"}, {"box", "worker-2"}}
	if !slices.Equal(got, want) {
		t.Fatalf("ExclusiveCancelledAgents = %v, want %v", got, want)
	}
}

func TestWorkerInterruptEligible(t *testing.T) {
	cases := []struct {
		name        string
		sess        proto.Session
		found       bool
		settledCard bool
		want        bool
	}{
		{"working worker", proto.Session{SessionID: "w1", Status: proto.StatusWorking}, true, false, true},
		{"blocked worker", proto.Session{SessionID: "w1", Status: proto.StatusBlocked}, true, false, true},
		{"pending interaction count", proto.Session{SessionID: "w1", Status: proto.StatusIdle, PendingInteractions: 1}, true, false, true},
		{"settled card unblocks active turn", proto.Session{SessionID: "w1", Status: proto.StatusUnknown}, true, true, true},
		{"settled card offline session skipped", proto.Session{SessionID: "w1", Status: proto.StatusOffline}, true, true, false},
		{"settled card interrupted session skipped", proto.Session{SessionID: "w1", Status: proto.StatusInterrupted}, true, true, false},
		{"idle worker not interrupted", proto.Session{SessionID: "w1", Status: proto.StatusIdle}, true, false, false},
		{"done worker not interrupted", proto.Session{SessionID: "w1", Status: proto.StatusDone}, true, false, false},
		{"assistant conversation never interrupted", proto.Session{SessionID: "conv1", Status: proto.StatusWorking, Assistant: true}, true, true, false},
		{"archived session never interrupted", proto.Session{SessionID: "w1", Status: proto.StatusWorking, Archived: true}, true, true, false},
		{"missing session never interrupted", proto.Session{}, false, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := WorkerInterruptEligible(tc.sess, tc.found, tc.settledCard); got != tc.want {
				t.Fatalf("WorkerInterruptEligible = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestShouldSettleCancelledCard(t *testing.T) {
	exclusive := map[[2]string]bool{{"box", "w1"}: true}

	if !ShouldSettleCancelledCard("t1", exclusive, "box", "shared", proto.IxPermission, "t1", "", false, false, true, false) {
		t.Fatal("card explicitly routed for cancelled todo must settle even if worker is shared")
	}
	if !ShouldSettleCancelledCard("t1", exclusive, "box", "shared", proto.IxPermission, "", "t1", false, false, true, false) {
		t.Fatal("chain card explicitly bound via work to cancelled todo must settle")
	}
	if ShouldSettleCancelledCard("t1", exclusive, "box", "w1", proto.IxPermission, "t2", "", false, false, true, false) {
		t.Fatal("card routed for a different todo must not settle")
	}
	if ShouldSettleCancelledCard("t1", exclusive, "box", "w1", proto.IxPermission, "t1", "", true, false, true, false) {
		t.Fatal("claimed card must not settle")
	}
	if ShouldSettleCancelledCard("t1", exclusive, "box", "w1", proto.IxPermission, "t1", "", false, true, true, false) {
		t.Fatal("private card must not settle")
	}
	if !ShouldSettleCancelledCard("t1", exclusive, "box", "w1", proto.IxPermission, "", "", false, false, false, false) {
		t.Fatal("unrouted untolded permission from exclusive worker must settle")
	}
	if ShouldSettleCancelledCard("t1", exclusive, "box", "w1", proto.IxPermission, "", "", false, false, false, true) {
		t.Fatal("owner-told unrouted permission must not be auto-settled as supervision card")
	}
	if ShouldSettleCancelledCard("t1", exclusive, "box", "w1", proto.IxQuestion, "", "", false, false, false, false) {
		t.Fatal("unrouted question must not settle")
	}
	if !ShouldSettleCancelledCard("t1", exclusive, "box", "w1", proto.IxQuestion, "", "", false, false, true, false) {
		t.Fatal("routed question from exclusive worker must settle")
	}
	if ShouldSettleCancelledCard("t1", exclusive, "box", "shared", proto.IxPermission, "", "", false, false, true, false) {
		t.Fatal("unbound card from shared worker must not settle")
	}
}

func TestRecentCancelledTaskCardEligible(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	cancelledAt := now.Add(-30 * time.Second)

	if !RecentCancelledTaskCardEligible("t1", cancelledAt, time.Time{}, now, false, false, proto.IxPermission, false) {
		t.Fatal("recent cancelled worker permission with no user message must suppress")
	}
	if !RecentCancelledTaskCardEligible("t1", cancelledAt, cancelledAt.Add(-time.Minute), now, false, false, proto.IxPlan, false) {
		t.Fatal("user message before cancellation must not block suppression")
	}
	if RecentCancelledTaskCardEligible("t1", cancelledAt, cancelledAt.Add(time.Second), now, false, false, proto.IxPermission, false) {
		t.Fatal("owner message after cancellation must clear suppression (#6819)")
	}
	if RecentCancelledTaskCardEligible("t1", now.Add(-CancelledCardSuppressionTTL-time.Second), time.Time{}, now, false, false, proto.IxPermission, false) {
		t.Fatal("expired cancellation window must clear suppression (#6819)")
	}
	if RecentCancelledTaskCardEligible("t1", cancelledAt, time.Time{}, now, true, false, proto.IxPermission, false) {
		t.Fatal("shared open task must block suppression")
	}
	if RecentCancelledTaskCardEligible("t1", cancelledAt, time.Time{}, now, false, true, proto.IxPermission, false) {
		t.Fatal("protected conversation must block suppression")
	}
	if RecentCancelledTaskCardEligible("t1", cancelledAt, time.Time{}, now, false, false, proto.IxPermission, true) {
		t.Fatal("private card must not suppress")
	}
	if RecentCancelledTaskCardEligible("t1", cancelledAt, time.Time{}, now, false, false, proto.IxQuestion, false) {
		t.Fatal("question card must not suppress")
	}
}

func TestSettleCancelledTaskOrdersCardSettlementBeforeInterrupt(t *testing.T) {
	var events []string
	var listCalls int
	candidates := [][2]string{
		{"box", "worker-active"},
		{"box", "worker-idle"},
		{"box", "worker-shared"},
		{"server", "main-conv"},
	}
	protected := map[string]bool{"main-conv": true}
	shared := map[[2]string]bool{{"box", "worker-shared"}: true}
	pending := []PendingCardView{
		NewPendingCardView("ix_cancel", "box", "worker-active", proto.IxPermission, "todo_1", "", false, false, true, false),
		NewPendingCardView("ix_other", "box", "worker-shared", proto.IxPermission, "todo_2", "", false, false, true, false),
		NewPendingCardView("ix_private", "box", "worker-active", proto.IxPermission, "todo_1", "", false, true, true, false),
	}

	settled, interrupted := SettleCancelledTask(
		context.Background(), "todo_1", "stop working",
		candidates, protected, shared, pending,
		func(id string, res proto.Resolution) bool {
			if res.Allow == nil || *res.Allow || !strings.Contains(res.Reason, "stop working") {
				t.Errorf("unexpected resolution for %s: %+v", id, res)
			}
			events = append(events, "resolve:"+id)
			return true
		},
		func(_ context.Context, machine string) ([]proto.Session, error) {
			listCalls++
			if machine != "box" {
				return nil, errors.New("unexpected machine")
			}
			return []proto.Session{
				{SessionID: "worker-active", Status: proto.StatusWorking},
				{SessionID: "worker-idle", Status: proto.StatusIdle},
				{SessionID: "worker-shared", Status: proto.StatusWorking},
			}, nil
		},
		func(_ context.Context, machine, session string) error {
			events = append(events, "interrupt:"+machine+"/"+session)
			return nil
		},
		nil,
	)

	if settled != 1 || interrupted != 1 || listCalls != 1 {
		t.Fatalf("settled=%d interrupted=%d listCalls=%d, want 1, 1, 1", settled, interrupted, listCalls)
	}
	want := []string{"resolve:ix_cancel", "interrupt:box/worker-active"}
	if !slices.Equal(events, want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
}
