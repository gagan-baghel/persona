package toolfold

import (
	"slices"
	"testing"
)

func TestPinOverridesAfterCoreAndBeforeSensitivity(t *testing.T) {
	names := []string{"task_list", "inbox_move", "secret_run", "extension_high", "ask_user"}
	plan := Decide(NewInput(SceneMain, names,
		WithFolding(true), WithTaskKernel(true),
		WithPinOverrides([]string{"inbox_move", "secret_run", "extension_high", "unavailable"}, []string{"task_list"}),
		WithSensitivity(func(name string) Sensitivity {
			if name == "extension_high" {
				return SensitivityHigh
			}
			return SensitivityNormal
		})))
	if want := []string{"inbox_move", "ask_user"}; !slices.Equal(plan.EagerNames(), want) {
		t.Fatalf("eager = %v, want %v", plan.EagerNames(), want)
	}
	if want := []string{"task_list", "secret_run", "extension_high"}; !plan.Fold() || !slices.Equal(plan.FoldedNames(), want) {
		t.Fatalf("folding = %v, folded = %v, want %v", plan.Fold(), plan.FoldedNames(), want)
	}
	for i := range names {
		if plan.PinnedAt(i) != (names[i] == "inbox_move") {
			t.Errorf("incorrect explicit pin mark for %s", names[i])
		}
	}
}

func TestPinOverridesOnSmallLists(t *testing.T) {
	names := []string{"ask_user", "inbox_move"}
	plan := Decide(NewInput(SceneOrdinary, names, WithFolding(true), WithSizes(sizesMap(names, 100)),
		WithPinOverrides(nil, []string{"ask_user"})))
	if !plan.Fold() || !slices.Equal(plan.FoldedNames(), []string{"ask_user"}) || !slices.Equal(plan.EagerNames(), []string{"inbox_move"}) {
		t.Fatalf("folding = %v, eager = %v, folded = %v", plan.Fold(), plan.EagerNames(), plan.FoldedNames())
	}

	names = append(names, "secret_run")
	plan = Decide(NewInput(SceneMain, names, WithFolding(true), WithSizes(sizesMap(names, 100)),
		WithPinOverrides([]string{"secret_run"}, nil)))
	if !plan.Fold() || !slices.Equal(plan.FoldedNames(), []string{"secret_run"}) {
		t.Fatalf("a small catalog advertised a high-sensitivity tool eagerly: %v", plan.EagerNames())
	}
}
