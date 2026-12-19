//go:build !assistant_shard || assistant_task

package assistant

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
)

// A learned estimate sets when a started task is first checked: the median of the most specific cohort with enough
// accepted samples (repository and machine, then machine, then comparable work anywhere), so one outlier in a broader
// cohort does not take over; too few samples keep the default; at most estimateSampleLimit of the newest samples count,
// and the estimate never goes past a day.
func TestCalibratedEstimateUsesTheMostSpecificSupportedMedian(t *testing.T) {
	key := db.TaskEstimateCohort{Kind: "code", Machine: "box", Repository: "/fixture/repository"}
	sample := func(machine, repository string, minutes int) db.TaskEstimateSample {
		return db.TaskEstimateSample{Machine: machine, Repository: repository, ActualMinutes: minutes}
	}
	sameRepo := []db.TaskEstimateSample{
		sample("box", key.Repository, 8), sample("box", key.Repository, 14),
		sample("box", key.Repository, 700), sample("box", key.Repository, 10),
		sample("box", key.Repository, 12),
	}
	for _, test := range []struct {
		name    string
		samples []db.TaskEstimateSample
		want    TaskEstimateEvidence
		learned bool
	}{
		{"repository before broad outliers", append(slices.Clone(sameRepo), sample("other", key.Repository, 1000)),
			TaskEstimateEvidence{Minutes: 12, SampleCount: 5, Cohort: estimateRepoMachine}, true},
		{"machine without sufficient repository samples", append(slices.Clone(sameRepo[:4]), sample("box", "/other", 16)),
			TaskEstimateEvidence{Minutes: 14, SampleCount: 5, Cohort: estimateMachine}, true},
		{"same local paths on other machines stay broader", []db.TaskEstimateSample{
			sample("box", key.Repository, 2), sample("other", key.Repository, 6), sample("other", key.Repository, 8),
			sample("other", key.Repository, 9), sample("other", key.Repository, 19), sample("other", key.Repository, 21),
		}, TaskEstimateEvidence{Minutes: 9, SampleCount: 6, Cohort: estimateComparable}, true},
		{"few samples keep the default", sameRepo[:4],
			TaskEstimateEvidence{Minutes: 60, SampleCount: 4, Cohort: estimateDefault}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, learned := chooseTaskEstimate(key, test.samples)
			if got != test.want || learned != test.learned {
				t.Fatalf("got %+v learned=%t, want %+v learned=%t", got, learned, test.want, test.learned)
			}
		})
	}
	capped := make([]db.TaskEstimateSample, estimateSampleLimit+15)
	for i := range capped {
		capped[i] = sample("box", key.Repository, 3000)
		if i >= estimateSampleLimit {
			capped[i].ActualMinutes = 1
		}
	}
	got, learned := chooseTaskEstimate(key, capped)
	if !learned || got.Minutes != 24*60 || got.SampleCount != estimateSampleLimit {
		t.Fatalf("bounded median = %+v (%t)", got, learned)
	}
}
