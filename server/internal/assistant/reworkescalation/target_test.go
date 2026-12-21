package reworkescalation

import "testing"

func TestResolveTargetNext(t *testing.T) {
	p := plan{Action: ActionNext}
	action, idx, effort := ResolveTarget(p, 0, 2, nil, "")
	if action != ActionNext || idx != 1 || effort != "" {
		t.Fatalf("next target = %s/%d/%q", action, idx, effort)
	}
	// Already on the last candidate: the resolver does not wrap around.
	action, idx, _ = ResolveTarget(plan{Action: ActionNext}, 1, 2, nil, "")
	if action != ActionRetry || idx != 1 {
		t.Fatalf("next past end = %s/%d, want retry/same", action, idx)
	}
}

func TestResolveTargetEffortUp(t *testing.T) {
	efforts := [][]string{{"low", "medium", "high", "max"}}
	action, idx, effort := ResolveTarget(plan{Action: ActionEffortUp}, 0, 1, efforts, "medium")
	if action != ActionEffortUp || idx != 0 || effort != "high" {
		t.Fatalf("effort target = %s/%d/%q", action, idx, effort)
	}
}

func TestResolveTargetEffortLessModelStays(t *testing.T) {
	// seed advertises no levels: the planner may still hand effort+ with no resolved effort; stay.
	action, idx, effort := ResolveTarget(plan{Action: ActionEffortUp}, 0, 2, [][]string{}, "max")
	if action != ActionStay || idx != 0 || effort != "" {
		t.Fatalf("effort-less target = %s/%d/%q", action, idx, effort)
	}
}

func TestResolveTargetOwnerAndRetry(t *testing.T) {
	if a, _, _ := ResolveTarget(plan{Action: TopOwner}, 1, 3, nil, ""); a != TopOwner {
		t.Fatalf("owner = %q", a)
	}
	if a, idx, _ := ResolveTarget(plan{Action: ActionRetry}, 2, 3, nil, "high"); a != ActionRetry || idx != 2 {
		t.Fatalf("retry = %s/%d", a, idx)
	}
}
