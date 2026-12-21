package settings

import (
	"fmt"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// MenuOperation is keep (the zero value), set or reset.
type MenuOperation struct{ kind uint8 }

const (
	menuKeep uint8 = iota
	menuSet
	menuReset
)

// MenuIntent leaves the choice alone by default. A nil expectation permits any
// saved choice. An expectation of LabUnset requires no saved choice.
type MenuIntent struct {
	operation MenuOperation
	value     bool
	expected  *assistantwire.LabChoice
}

func SetMenu(value bool, expected *assistantwire.LabChoice) MenuIntent {
	return MenuIntent{operation: MenuOperation{menuSet}, value: value, expected: expected}
}

func ResetMenu(expected *assistantwire.LabChoice) MenuIntent {
	return MenuIntent{operation: MenuOperation{menuReset}, expected: expected}
}

// A profile patch can clear the menu only with an explicit null and a last
// read. Older clients can send either part on its own without editing the menu.
func menuPatchIntent(choice assistantwire.LabChoice, explicitNull bool, expected *assistantwire.LabChoice) MenuIntent {
	if choice != assistantwire.LabUnset {
		return SetMenu(choice == assistantwire.LabOn, expected)
	}
	if explicitNull && expected != nil {
		return ResetMenu(expected)
	}
	return MenuIntent{}
}

// MenuSource explains why the menu is enabled or disabled.
type MenuSource struct{ explicit bool }

func BuiltInDefault() MenuSource { return MenuSource{} }
func ExplicitChoice() MenuSource { return MenuSource{explicit: true} }

// MenuState keeps the saved choice even when its effect matches the default.
type MenuState struct{ saved assistantwire.LabChoice }

func ResolveMenu(saved assistantwire.LabChoice) MenuState { return MenuState{saved: saved} }

func (s MenuState) Saved() assistantwire.LabChoice { return s.saved }
func (s MenuState) Effective() bool                { return s.saved == assistantwire.LabOn }
func (s MenuState) Explanation() MenuSource {
	if s.saved == assistantwire.LabUnset {
		return BuiltInDefault()
	}
	return ExplicitChoice()
}

// MenuPlan captures the transition checked against the saved choice.
type MenuPlan struct{ before, after MenuState }

// PlanMenu checks the last read even when the requested value already matches.
func PlanMenu(current assistantwire.LabChoice, intent MenuIntent) (MenuPlan, error) {
	before := ResolveMenu(current)
	var next assistantwire.LabChoice
	switch intent.operation.kind {
	case menuKeep:
		return MenuPlan{before, before}, nil
	case menuSet:
		next = assistantwire.LabChoiceOf(&intent.value)
	case menuReset:
		next = assistantwire.LabUnset
	}
	if intent.expected != nil && *intent.expected != current {
		return MenuPlan{}, fmt.Errorf("%w: main_context_menu setting changed", ErrLabsConflict)
	}
	return MenuPlan{before, ResolveMenu(next)}, nil
}

// Apply updates only the menu in the profile being edited.
func (p MenuPlan) Apply(dst *assistantwire.UILabs) {
	if p.before != p.after {
		dst.MainContextMenu = p.after.Saved()
	}
}

// MenuChanges distinguishes a change of preference from a change on screen.
type MenuChanges struct{ saved, effective, explanation bool }

func (c MenuChanges) SavedChanged() bool       { return c.saved }
func (c MenuChanges) EffectiveChanged() bool   { return c.effective }
func (c MenuChanges) ExplanationChanged() bool { return c.explanation }

func (p MenuPlan) Changes() MenuChanges {
	return MenuChanges{
		saved:       p.before.Saved() != p.after.Saved(),
		effective:   p.before.Effective() != p.after.Effective(),
		explanation: p.before.Explanation() != p.after.Explanation(),
	}
}
