package cardpolicy

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestPlanStartViewOffersRememberOnlyForEligibleTasks(t *testing.T) {
	outbound := false
	tasks := []PlanStartTask{
		{confirmOutbound: &outbound},
		{confirmOutbound: &outbound, readonly: true},
		{confirmOutbound: &outbound, skipped: true, ownerStep: true},
		{confirmOutbound: &outbound},
	}
	overlaps := []assistantwire.PlanTaskOverlap{{TaskIndex: 3, Certainty: assistantwire.PlanOverlapCertaintyConfirmed}}
	start := PlanStartView(tasks, overlaps, false)
	if start.Reason != assistantwire.PlanStartReasonStartAuthorization || !slices.Equal(start.Remember, []int{0}) {
		t.Fatalf("wrong reusable starts: %+v", start)
	}
	tasks[2].skipped = false
	start = PlanStartView(tasks, overlaps, false)
	if start.Reason != assistantwire.PlanStartReasonOwnerStep || len(start.Remember) != 0 {
		t.Fatalf("a plan waiting for the owner offered a reusable start: %+v", start)
	}
}
