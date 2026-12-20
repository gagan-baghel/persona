package limitwait

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// A session fetched from its node keeps the recovery time the node reported with a transient error, which a failed
// scheduled run is retried at (#34892); session lists (DecorateLimit) still drop it, and a usage limit is decorated
// the same either way.
func TestDecorateFetchedKeepsNodeRecoveryOnOtherKinds(t *testing.T) {
	updated := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	recovery := updated.Add(30 * time.Minute)

	transient := proto.Session{TurnError: "API Error: 503 service unavailable", TurnErrorKind: proto.TurnErrorTransient,
		TurnErrorResetsAt: &recovery, TurnErrorResumes: true, TurnErrorAfterWork: true, UpdatedAt: updated}
	fetched := transient
	DecorateFetched(&fetched)
	if fetched.TurnErrorKind != proto.TurnErrorTransient || fetched.TurnErrorResetsAt == nil ||
		!fetched.TurnErrorResetsAt.Equal(recovery) || !fetched.TurnErrorResumes || !fetched.TurnErrorAfterWork {
		t.Fatalf("fetched transient row lost what the node reported: %+v", fetched)
	}
	listed := transient
	DecorateLimit(&listed)
	if listed.TurnErrorResetsAt != nil || listed.TurnErrorResumes || listed.TurnErrorAfterWork {
		t.Fatalf("listed transient row kept usage-limit metadata: %+v", listed)
	}

	reset := updated.Add(2 * time.Hour)
	for name, row := range map[string]proto.Session{
		"unclassified quota text": {TurnError: "API Error: Request rejected (429) · upstream account quota usage limit has been reached; " +
			"an account becomes available again at " + reset.Format("2006-01-02 15:04") + " UTC (in 2h)", UpdatedAt: updated},
		"node usage limit": {TurnError: "You've hit your limit", TurnErrorKind: proto.TurnErrorUsageLimit,
			TurnErrorResetsAt: &reset, TurnErrorResumes: true, UpdatedAt: updated},
		"usage limit without words": {TurnErrorKind: proto.TurnErrorUsageLimit, TurnErrorResetsAt: &reset, TurnErrorResumes: true,
			UpdatedAt: updated},
	} {
		t.Run(name, func(t *testing.T) {
			got, want := row, row
			DecorateFetched(&got)
			DecorateLimit(&want)
			if got.TurnErrorKind != want.TurnErrorKind || got.TurnErrorResumes != want.TurnErrorResumes ||
				got.TurnErrorAfterWork != want.TurnErrorAfterWork || (got.TurnErrorResetsAt == nil) != (want.TurnErrorResetsAt == nil) ||
				got.TurnErrorResetsAt != nil && !got.TurnErrorResetsAt.Equal(*want.TurnErrorResetsAt) {
				t.Fatalf("DecorateFetched = %+v, DecorateLimit = %+v", got, want)
			}
		})
	}
	quota := proto.Session{TurnError: "API Error: Request rejected (429) · upstream account quota usage limit has been reached; " +
		"an account becomes available again at " + reset.Format("2006-01-02 15:04") + " UTC (in 2h)", UpdatedAt: updated}
	DecorateFetched(&quota)
	if quota.TurnErrorKind != proto.TurnErrorUsageLimit || quota.TurnErrorResetsAt == nil || !quota.TurnErrorResetsAt.Equal(reset) {
		t.Fatalf("unclassified quota text not decorated: kind=%q reset=%v", quota.TurnErrorKind, quota.TurnErrorResetsAt)
	}
}
