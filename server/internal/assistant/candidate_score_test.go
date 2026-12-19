//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/db"
)

// fakeRoutingStore answers ModelRoutingSamples for candidateTierStats.
type fakeRoutingStore struct {
	Store
	samples []db.ModelRoutingSample
	err     error
	asked   string
	since   time.Time
}

func (f *fakeRoutingStore) ModelRoutingSamples(_ context.Context, tier string, since, _ time.Time, _ int) ([]db.ModelRoutingSample, error) {
	f.asked, f.since = tier, since
	return f.samples, f.err
}

func TestCandidateTierStatsReadsFourteenDays(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	store := &fakeRoutingStore{samples: []db.ModelRoutingSample{{Tier: "dev", Launcher: "a", Model: "m", ActualMinutes: 12, FirstPass: true}}}
	s := withKnowledge(&Service{logf: func(string, ...any) {}})
	s.setStore(func() Store { return store })
	got := s.models().CandidateTierStats(context.Background(), "dev", now)
	if store.asked != "dev" || !store.since.Equal(now.AddDate(0, 0, -14)) {
		t.Fatalf("asked %q since %v", store.asked, store.since)
	}
	if got.By[models.CandidateStatsKey{Launcher: "a", Model: "m"}].N != 1 || got.Prior.MinutesP50 != 12 {
		t.Fatalf("stats = %+v", got)
	}
	store.err = errors.New("down")
	if got := s.models().CandidateTierStats(context.Background(), "dev", now); got.Prior.N != 0 {
		t.Fatalf("a failed read is no data, got %+v", got)
	}
	emptySvc := withKnowledge(&Service{})
	emptySvc.setStore(func() Store { return nil })
	if got := emptySvc.models().CandidateTierStats(context.Background(), "dev", now); got.Prior.N != 0 {
		t.Fatalf("no store is no data, got %+v", got)
	}
}
