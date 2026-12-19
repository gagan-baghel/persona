package assistant

import (
	"reflect"
	"slices"
	"strings"
)

// The owner's own kinds of step a planned task can declare (PlanTask.OwnerStep): what keeps a plan waiting for the
// owner's Start when its supervisor releases it. Kinds 4, 3 and 5 of the six the owner decides (card_layers.go).
const (
	ownerStepMoney        = "money"
	ownerStepOutward      = "outward"
	ownerStepIrreversible = "irreversible"
)

func validOwnerStep(step string) bool {
	switch step {
	case "", ownerStepMoney, ownerStepOutward, ownerStepIrreversible:
		return true
	}
	return false
}

// planOwnerStep gives irreversible work priority in a batch, then uses the first declared owner step.
func planOwnerStep(tasks []PlanTask) string {
	step := ""
	for _, t := range tasks {
		if t.OwnerStep == ownerStepIrreversible {
			return ownerStepIrreversible
		}
		if step == "" {
			step = t.OwnerStep
		}
	}
	return step
}

// irreversibleScopeChanged checks the work and its target after applying a Start edit. It also rejects edits
// to the brief, whose scope fields a normal Start does not apply.
func irreversibleScopeChanged(before, after, edit PlanTask) bool {
	goal := strings.TrimSpace(edit.Goal)
	return before.Title != after.Title || before.Prompt != after.Prompt || before.Machine != after.Machine ||
		before.Cwd != after.Cwd || before.MachinePolicy != after.MachinePolicy || before.Permission != after.Permission ||
		!reflect.DeepEqual(before.Workspace, after.Workspace) ||
		(goal != "" && goal != before.Goal) ||
		(edit.DoneWhen != nil && !slices.Equal(before.DoneWhen, edit.DoneWhen)) ||
		(edit.OutOfBounds != nil && !slices.Equal(before.OutOfBounds, edit.OutOfBounds))
}

// planCardSource is the card ledger's source for a plan waiting for Start: the owner step it waits for, or the plain
// plan card (none of the six) when it waits for something else.
func planCardSource(step string) string {
	switch step {
	case ownerStepMoney:
		return cardPlanMoney
	case ownerStepOutward:
		return cardPlanOutward
	case ownerStepIrreversible:
		return cardPlanIrreversible
	}
	return cardPlanWaiting
}
