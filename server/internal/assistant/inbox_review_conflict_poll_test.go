//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
)

func TestReviewConflictLinkedForkRespectsObservationFreshness(t *testing.T) {
	const url = "https://github.com/contributor/project/pull/1"
	s, _, _, task := newLinkedDeliveryTask(t, repository.TaskLink{
		Kind: "pull_request", CanonicalURL: url, Role: repository.LinkRoleDelivery,
	})
	forge := &prsForge{byNumber: map[int]TodoPRStatus{1: {
		State: "open", HeadOID: "same-head", BaseOID: "base-before",
	}}}
	s.deploy.forge = forge
	now := time.Now()
	s.sweepPRStatuses(context.Background(), now)
	if forge.calls[1] != 1 {
		t.Fatalf("linked full fork URL was not observed: %v", forge.calls)
	}
	forge.byNumber[1] = TodoPRStatus{State: "open", HeadOID: "same-head", BaseOID: "base-after", Conflicts: true}
	for i := 1; i <= 3; i++ {
		s.sweepPRStatuses(context.Background(), now.Add(time.Duration(i)*time.Minute))
	}
	if forge.calls[1] != 1 {
		t.Fatalf("three minute ticks unexpectedly refreshed the forge: %v", forge.calls)
	}
	s.sweepPRStatuses(context.Background(), now.Add(deployRecheck))
	got := todoNow(s, task.ID)
	facts := prFacts(got, url)
	if forge.calls[1] != 2 || facts == nil || !facts.Conflicts || facts.BaseOID != "base-after" {
		t.Fatalf("fork conflict not observed after freshness expired: calls=%v facts=%+v", forge.calls, facts)
	}
}
