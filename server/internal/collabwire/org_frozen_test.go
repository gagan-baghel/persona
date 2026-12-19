package collabwire_test

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/collabwire"
)

// The organization / OKR graph is experimental and frozen (doc.go): adding a node kind, an edge kind or a group
// relation is a design change that needs its own issue, not a quiet schema edit.
func TestOrgGraphKindsFrozen(t *testing.T) {
	wantNodes := []collabwire.OrgNodeKind{
		collabwire.OrgNodeKindOrganization, collabwire.OrgNodeKindDepartment, collabwire.OrgNodeKindDirection,
		collabwire.OrgNodeKindTeam, collabwire.OrgNodeKindPosition,
	}
	if !slices.Equal(collabwire.OrgNodeKinds, wantNodes) {
		t.Errorf("OrgNodeKinds = %v, want the frozen %v", collabwire.OrgNodeKinds, wantNodes)
	}
	wantEdges := []collabwire.OrgEdgeKind{collabwire.OrgEdgeKindReporting, collabwire.OrgEdgeKindDottedCollab}
	if !slices.Equal(collabwire.OrgEdgeKinds, wantEdges) {
		t.Errorf("OrgEdgeKinds = %v, want the frozen %v", collabwire.OrgEdgeKinds, wantEdges)
	}
	wantRelations := []collabwire.GroupOrgRelation{
		collabwire.GroupOrgRelationDiscusses, collabwire.GroupOrgRelationReviews, collabwire.GroupOrgRelationEscalatesTo,
	}
	if !slices.Equal(collabwire.GroupOrgRelations, wantRelations) {
		t.Errorf("GroupOrgRelations = %v, want the frozen %v", collabwire.GroupOrgRelations, wantRelations)
	}
}

func TestNormalizedReviewPanelLimits(t *testing.T) {
	l := collabwire.NormalizedReviewPanelLimits(collabwire.ReviewPanelLimits{MaxAttempts: 9, MaxTotalTokens: -5}, 3)
	if l.MaxAttempts != collabwire.ReviewPanelMaxAttemptsCap {
		t.Errorf("MaxAttempts = %d, want cap %d", l.MaxAttempts, collabwire.ReviewPanelMaxAttemptsCap)
	}
	if l.MaxTotalTokens != 0 || l.MinQuorum != 2 || l.ReviewerTimeoutMs != collabwire.DefaultReviewPanelReviewerTimeoutMs ||
		l.DivergenceSpread != collabwire.DefaultReviewPanelDivergenceSpread {
		t.Errorf("defaults not applied: %+v", l)
	}
	if l.PanelTimeoutMs < l.ReviewerTimeoutMs*int64(l.MaxAttempts) {
		t.Errorf("PanelTimeoutMs %d leaves no room for %d attempts of %d ms", l.PanelTimeoutMs, l.MaxAttempts, l.ReviewerTimeoutMs)
	}
	if got := collabwire.NormalizedReviewPanelLimits(collabwire.ReviewPanelLimits{}, 2).MinQuorum; got != 1 {
		t.Errorf("two-seat quorum = %d, want 1 (one failure degrades, never blocks)", got)
	}
	if got := collabwire.NormalizedReviewPanelLimits(collabwire.ReviewPanelLimits{MinQuorum: 7}, 3).MinQuorum; got != 3 {
		t.Errorf("quorum above the seat count = %d, want clamped to 3", got)
	}
}

func TestReviewerErrorCodesClosed(t *testing.T) {
	want := []collabwire.ReviewerErrorCode{
		collabwire.ReviewerErrorBudgetExhausted, collabwire.ReviewerErrorTimeout,
		collabwire.ReviewerErrorInvalidOpinion, collabwire.ReviewerErrorFailed,
	}
	if !slices.Equal(collabwire.ReviewerErrorCodes, want) {
		t.Fatalf("ReviewerErrorCodes = %v, want %v", collabwire.ReviewerErrorCodes, want)
	}
	for _, c := range want {
		if !c.Valid() {
			t.Errorf("%q is not Valid", c)
		}
	}
	if collabwire.ReviewerErrorCode("boom").Valid() {
		t.Error("an unknown code is Valid")
	}
}
