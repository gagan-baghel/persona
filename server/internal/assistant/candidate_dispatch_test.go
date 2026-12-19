//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
)

func TestFailedStartCounts(t *testing.T) {
	if !failedStart(errors.New("the example start failed")) || failedStart(nil) ||
		failedStart(&gatewayQuotaWaitError{}) || failedStart(errGatewayTaskHandled) {
		t.Fatal("failedStart")
	}
}

// candidateRetryHub is restartHub with tier deep listing two candidates of box's launchers: first (model-one, high)
// then second (model-two, low).
func candidateRetryHub(t *testing.T) (*Service, *fakeHub) {
	t.Helper()
	s, f := restartHub(t)
	saveTier(t, s, "deep", models.ModelTier{Launcher: "first", Model: "model-one", Effort: "high", Candidates: []models.TierCandidate{
		{Launcher: "first", Model: "model-one", Effort: "high"}, {Launcher: "second", Model: "model-two", Effort: "low"}}})
	return s, f
}

// continueOn plans a continuation of todo with extra and starts it, answering what its session.start carried.
func continueOn(t *testing.T, s *Service, f *fakeHub, todo string, extra map[string]any) [3]string {
	t.Helper()
	args := map[string]any{"continues": todo, "continues_why": "the first agent stopped"}
	for k, v := range extra {
		args[k] = v
	}
	before := len(startsOf(f))
	id := planRestartTask(t, s, args)
	if _, err := s.startPlan(context.Background(), id, nil, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the continuation's start", func() bool { return len(startsOf(f)) > before && s.taskStarting.Load() == 0 })
	return launchOf(startsOf(f)[before])
}

// A continuation keeps the candidate its previous Agent ran on although the tier's order changed; one that names a
// launcher or another tier runs on that; once the tier (another profile) no longer lists the candidate it re-picks
// among what the tier lists now (#14701, reversing #12618).
func TestContinuationKeepsTheCandidate(t *testing.T) {
	s, f := candidateRetryHub(t)
	todo, first := startRestartPlan(t, s, f, planRestartTask(t, s, map[string]any{"tier": "deep"}), nil)
	if got := launchOf(first); got != [3]string{"first", "model-one", "high"} {
		t.Fatalf("first start %v", got)
	}
	saveTier(t, s, "deep", models.ModelTier{Launcher: "second", Model: "model-two", Effort: "low", Candidates: []models.TierCandidate{
		{Launcher: "second", Model: "model-two", Effort: "low"}, {Launcher: "first", Model: "model-one", Effort: "high"}}})
	if got := continueOn(t, s, f, todo, nil); got != [3]string{"first", "model-one", "high"} {
		t.Fatalf("continuation started %v, want the kept candidate [first model-one high]", got)
	}
	rows := s.store().(restartHistoryStore).memStore.ModelRoutings()
	if last := rows[len(rows)-1]; last.Reason != models.DispatchKept || last.Launcher != "first" || last.TodoID != todo {
		t.Fatalf("the continuation's model_routing row: %+v", last)
	}
	if got := continueOn(t, s, f, todo, map[string]any{"launcher": "other"}); got[0] != "other" {
		t.Fatalf("a continuation naming a launcher started %v", got)
	}
	// The previous Agent ran on other (no tier): nothing to keep, the tier is not adopted.
	if got := continueOn(t, s, f, todo, nil); got != [3]string{"first", "model-one", "high"} {
		t.Fatalf("after an Agent off the tier the continuation started %v, want the latest tier dispatch kept", got)
	}
	saveTier(t, s, "deep", models.ModelTier{Launcher: "other", Model: "model-zero", Candidates: []models.TierCandidate{
		{Launcher: "other", Model: "model-zero"}, {Launcher: "second", Model: "model-two", Effort: "low"}}})
	// Default pace prefers non-Codex ("second") over Codex ("other") when re-picking for a non-ops tier.
	if got := continueOn(t, s, f, todo, nil); got != [3]string{"second", "model-two", "low"} {
		t.Fatalf("continuation started %v, want non-Codex re-pick [second model-two low]", got)
	}
	// An explicit ordered policy preserves declared order even when the first candidate is Codex.
	saveTier(t, s, "deep", models.ModelTier{Launcher: "other", Model: "model-zero", CandidatePolicy: models.CandidatePolicyOrdered, Candidates: []models.TierCandidate{
		{Launcher: "other", Model: "model-zero"}, {Launcher: "third", Model: "model-three"}}})
	if got := continueOn(t, s, f, todo, nil); got[0] != "other" || got[1] != "model-zero" {
		t.Fatalf("ordered continuation started %v, want declared first candidate [other model-zero]", got)
	}
}

// A failed start keeps its dispatch with the candidate's failed starts counted, for the next try's re-pick rule.
func TestFailedStartCountsOnTheDispatch(t *testing.T) {
	s, f := candidateRetryHub(t)
	todo, _ := startRestartPlan(t, s, f, planRestartTask(t, s, map[string]any{"tier": "deep"}), errors.New("the example start failed"))
	_, p, i, err := s.remedyOf(context.Background(), todo)
	if err != nil {
		t.Fatal(err)
	}
	if d := p.Tasks[i].Dispatch; d == nil || d.Tier != "deep" || d.Launcher != "first" || d.Failed != 1 {
		t.Fatalf("the failed start's dispatch: %+v", d)
	}
}

// An explicit launcher or model of the retry wins over the kept candidate, field by field (#12032, #2661 kept).
func TestTaskRetryExplicitFieldsWinOverTheKeptCandidate(t *testing.T) {
	s, f := candidateRetryHub(t)
	todo, _ := startRestartPlan(t, s, f, planRestartTask(t, s, map[string]any{"tier": "deep"}), errors.New("the example start failed"))
	if got := launchOf(retryRestart(t, s, f, todo, map[string]any{"launcher": "other", "model": "model-three"})); got != [3]string{"other", "model-three", ""} {
		t.Fatalf("task_retry started %v, want the caller's [other model-three]", got)
	}
}
