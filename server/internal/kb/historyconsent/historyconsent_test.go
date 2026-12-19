package historyconsent_test

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
	"github.com/nwverse/persona/server/internal/kb/historyconsent"
	"github.com/nwverse/persona/server/internal/kb/historyconsent/historyconsentadapt"
)

func mustOK[T any](t *testing.T, o outcome.Of[T, historyconsent.Fail]) T {
	t.Helper()
	v, f := outcome.Unpack(o)
	if f != nil {
		t.Fatalf("unexpected domain failure: %v", f)
	}
	return v
}

func testRead(t *testing.T, read, whole bool, days int) historyconsent.Read {
	t.Helper()
	present := mustOK(t, historyconsent.ParseFlag(read))
	isWhole := mustOK(t, historyconsent.ParseFlag(whole))
	horizon := mustOK(t, historyconsent.ParseDays(days))
	readOut := historyconsent.NewReadBuilder().Present(present).Whole(isWhole).Days(horizon).Build()
	return mustOK(t, readOut)
}

// The widening rule is the consent fingerprint's comparison: a read that adds scope or horizon outgrows the approval.
func TestReadWider(t *testing.T) {
	whole365 := testRead(t, true, true, 365)
	personal := testRead(t, true, false, 90)
	var zero historyconsent.Read
	cases := []struct {
		name string
		p, q historyconsent.Read
		want bool
	}{
		{"zero never widens", zero, whole365, false},
		{"unread q is widened by any read", whole365, zero, true},
		{"whole over personal", whole365, personal, true},
		{"same whole horizon", whole365, whole365, false},
		{"further back widens whole", testRead(t, true, true, 400), whole365, true},
		{"shorter horizon does not widen", testRead(t, true, true, 30), whole365, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.p.Wider(tc.q); got != tc.want {
				t.Fatalf("Wider=%v, want %v", got, tc.want)
			}
		})
	}
}

// The plan decider runs the regenerate → approve → widen → revoke lifecycle with the entity's own rules.
func TestPlanConsentLifecycle(t *testing.T) {
	source := mustOK(t, historyconsent.ParseSourceID("chat"))
	chatID := mustOK(t, historyconsent.ParseChatID("d1"))
	chatOut := historyconsent.NewPlanChatBuilder(chatID).
		Name(mustOK(t, historyconsent.ParseChatName("Direct"))).
		Kind(mustOK(t, historyconsent.ParseChatKind("dm"))).
		Estimate(mustOK(t, historyconsent.ParseCount(12))).Build()
	chat := mustOK(t, chatOut)
	at := instant.At(time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC))
	decided := mustOK(t, historyconsent.Decide(historyconsent.NewPlan(source),
		historyconsent.NewRegenerateCommand([]historyconsent.PlanChat{chat}, at)))
	var regenerated historyconsent.Plan
	decided.Accept(decidedCapture{plan: &regenerated})
	if regenerated.IsApproved() {
		t.Fatal("a regenerated plan is not approved")
	}

	whole := testRead(t, true, true, 365)
	var noRead historyconsent.Read
	reads := historyconsent.NewCurrentReads(
		[]historyconsent.ChatRead{historyconsent.NewChatRead(chatID, whole)}, noRead)
	approved := mustOK(t, historyconsent.Decide(regenerated, historyconsent.NewApproveCommand(reads, at)))
	var approvedPlan historyconsent.Plan
	approved.Accept(decidedCapture{plan: &approvedPlan})
	if !approvedPlan.IsApproved() {
		t.Fatal("approve did not record the approval")
	}

	same := historyconsentadapt.WideningView(approvedPlan, reads)
	if same.Changed || same.Count != 0 {
		t.Fatalf("same reads must not widen: %+v", same)
	}

	wider := historyconsent.NewCurrentReads(
		[]historyconsent.ChatRead{historyconsent.NewChatRead(chatID, testRead(t, true, true, 400))}, noRead)
	widerView := historyconsentadapt.WideningView(approvedPlan, wider)
	if !widerView.Changed || widerView.Count != 1 {
		t.Fatalf("wider read must widen one chat: %+v", widerView)
	}

	revoked := mustOK(t, historyconsent.Decide(approvedPlan, historyconsent.CommandRevoke()))
	var revokedPlan historyconsent.Plan
	revoked.Accept(decidedCapture{plan: &revokedPlan})
	if revokedPlan.IsApproved() {
		t.Fatal("revoke did not take the approval back")
	}
}

type decidedCapture struct{ plan *historyconsent.Plan }

func (c decidedCapture) VisitDecidedPlan(p historyconsent.Plan) { *c.plan = p }
func (c decidedCapture) VisitEvent(historyconsent.Event)        {}
