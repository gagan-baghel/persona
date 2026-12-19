package reworkescalation

import (
	"context"
	"errors"
	"testing"
)

type fakeHost struct {
	dispatchTier   string
	dispatchModel  string
	dispatchEffort string
	candidate      int
	of             int
	levels         []string
	dispatchOK     bool
	contCalls      []contCall
	events         []map[string]any
	ownerCalls     []string
	contErr        error
	ownerErr       error
}

type contCall struct {
	todo, action, model, effort, tier, prompt string
	nextIndex, round                          int
}

func (h *fakeHost) ReworkDispatch(context.Context, string) (string, string, string, string, int, int, []string, bool) {
	return h.dispatchTier, "launcher", h.dispatchModel, h.dispatchEffort, h.candidate, h.of, h.levels, h.dispatchOK
}
func (h *fakeHost) ReworkContinuation(_ context.Context, todo, machine, launcher, model, effort, tier, prompt, action string, nextIndex, round int) (string, string, error) {
	h.contCalls = append(h.contCalls, contCall{todo: todo, action: action, model: model, effort: effort, tier: tier, prompt: prompt, nextIndex: nextIndex, round: round})
	if nextIndex == 1 {
		return "next-model", "high", h.contErr
	}
	return model, effort, h.contErr
}
func (h *fakeHost) ReworkEmit(_ context.Context, detail map[string]any) {
	h.events = append(h.events, detail)
}
func (h *fakeHost) ReworkHandToOwner(_ context.Context, todoID, _ string) error {
	h.ownerCalls = append(h.ownerCalls, todoID)
	return h.ownerErr
}

func execEnabledCfg() Config {
	c := DefaultConfig()
	c.enabled = true
	return c
}

func TestExecuteOffAndRetryDoNothing(t *testing.T) {
	h := &fakeHost{dispatchOK: true, of: 2}
	in := PlanInput("dev", "repeated_error", false, []string{"rework"}, []string{"repeated_error"}, "max", nil, 0, 2)
	action, executed, err := Execute(context.Background(), h, DefaultConfig(), in, "t1", "mac", "feedback")
	if err != nil || executed || action != ActionStay {
		t.Fatalf("off: action=%q executed=%v err=%v", action, executed, err)
	}
	cfg := execEnabledCfg()
	// One counted round -> retry, the ordinary send handles it.
	action, executed, err = Execute(context.Background(), h, cfg, in, "t1", "mac", "fb")
	if err != nil || executed || action != ActionRetry {
		t.Fatalf("retry: action=%q executed=%v err=%v", action, executed, err)
	}
	if len(h.contCalls) != 0 {
		t.Fatalf("retry must not start a continuation: %+v", h.contCalls)
	}
}

func TestExecuteSecondReworkStartsNextCandidate(t *testing.T) {
	h := &fakeHost{dispatchTier: "dev", dispatchModel: "seed", dispatchEffort: "max", candidate: 0, of: 2, dispatchOK: true}
	cfg := execEnabledCfg()
	in := PlanInput("dev", "low_roi_edge", false,
		[]string{"rework", "rework"}, []string{"repeated_error", "low_roi_edge"}, "max", nil, 0, 2)
	action, executed, err := Execute(context.Background(), h, cfg, in, "t1", "mac", "fix it")
	if err != nil || !executed || action != ActionNext {
		t.Fatalf("next: action=%q executed=%v err=%v", action, executed, err)
	}
	if len(h.contCalls) != 1 || h.contCalls[0].nextIndex != 1 || h.contCalls[0].action != ActionNext {
		t.Fatalf("continuation = %+v", h.contCalls)
	}
	if len(h.events) != 1 || h.events[0]["action"] != ActionNext || h.events[0]["to_model"] != "next-model" || h.events[0]["to_effort"] != "high" {
		t.Fatalf("event = %+v", h.events)
	}
}

func TestExecuteEffortUpUsesNewEffort(t *testing.T) {
	h := &fakeHost{dispatchTier: "core", dispatchModel: "opus", dispatchEffort: "medium", candidate: 0, of: 1,
		levels: []string{"low", "medium", "high", "max"}, dispatchOK: true}
	cfg := execEnabledCfg()
	cfg.ladders["core"] = []string{ActionEffortUp}
	in := PlanInput("core", "repeated_error", false, []string{"rework"}, []string{"repeated_error"}, "medium", h.levels, 0, 1)
	action, executed, err := Execute(context.Background(), h, cfg, in, "t1", "mac", "fb")
	if err != nil || !executed || action != ActionEffortUp {
		t.Fatalf("effort: action=%q executed=%v err=%v", action, executed, err)
	}
	if h.contCalls[0].effort != "high" {
		t.Fatalf("effort = %q, want high", h.contCalls[0].effort)
	}
}

func TestExecuteContinuationErrorFallsBack(t *testing.T) {
	h := &fakeHost{dispatchModel: "seed", candidate: 0, of: 2, dispatchOK: true, contErr: errors.New("unresolved approval")}
	cfg := execEnabledCfg()
	in := PlanInput("dev", "low_roi_edge", false,
		[]string{"rework", "rework"}, []string{"repeated_error", "low_roi_edge"}, "max", nil, 0, 2)
	_, executed, err := Execute(context.Background(), h, cfg, in, "t1", "mac", "fb")
	if err == nil || executed || len(h.events) != 0 {
		t.Fatalf("expected error and not-executed fallback, got executed=%v err=%v", executed, err)
	}
}

func TestExecuteTopOwner(t *testing.T) {
	h := &fakeHost{dispatchOK: true}
	cfg := execEnabledCfg()
	cfg.topAction = TopOwner
	cfg.ladders["dev"] = []string{ActionNext}
	// Two rounds but only one candidate: planner maps next-at-top to owner when configured.
	in := PlanInput("dev", "low_roi_edge", false,
		[]string{"rework", "rework"}, []string{"repeated_error", "low_roi_edge"}, "max", nil, 1, 1)
	action, executed, err := Execute(context.Background(), h, cfg, in, "t1", "mac", "fb")
	if err != nil || !executed || action != TopOwner || len(h.ownerCalls) != 1 {
		t.Fatalf("owner: action=%q executed=%v owners=%v err=%v", action, executed, h.ownerCalls, err)
	}
}
