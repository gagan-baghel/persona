package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

const (
	VisualAnswersDensityAuto     = "auto"
	VisualAnswersDensityCompact  = "compact"
	VisualAnswersDensityTextOnly = "text_only"
)

// ErrLabsConflict wraps an optimistic-lock mismatch on a Labs or visual-answers setting.
var ErrLabsConflict = errors.New("configuration conflict")

// ValidVisualAnswersDensity reports whether mode is empty (default auto) or one of auto, compact, text_only.
func ValidVisualAnswersDensity(mode string) bool {
	switch mode {
	case "", VisualAnswersDensityAuto, VisualAnswersDensityCompact, VisualAnswersDensityTextOnly:
		return true
	default:
		return false
	}
}

// VisualAnswersDensityMode returns the normalized effective visual-answers density mode.
func VisualAnswersDensityMode(mode string) string {
	switch mode {
	case VisualAnswersDensityCompact, VisualAnswersDensityTextOnly:
		return mode
	default:
		return VisualAnswersDensityAuto
	}
}

// BoolOn reports whether an optional boolean setting pointer is explicitly true.
func BoolOn(v *bool) bool {
	return v != nil && *v
}

// BoolPtrPair binds an optional boolean destination pointer to a parsed patch pointer; CopyBool makes one.
type BoolPtrPair struct {
	dst **bool
	src *bool
}

// CopyBool is the pair that ApplyOptionalBools copies src onto dst through.
func CopyBool(dst **bool, src *bool) BoolPtrPair {
	return BoolPtrPair{dst: dst, src: src}
}

// ApplyOptionalBools copies each non-nil source boolean onto its destination pointer as a fresh heap copy.
func ApplyOptionalBools(pairs ...BoolPtrPair) {
	for _, p := range pairs {
		if p.src != nil {
			b := *p.src
			*p.dst = &b
		}
	}
}

// VisualAnswersTouched reports whether a settings write modifies any visual-answers or intelligent-UI Labs field.
func VisualAnswersTouched(densityRaw json.RawMessage, intelligentUI, lane2B *bool) bool {
	return densityRaw != nil || intelligentUI != nil || lane2B != nil
}

// ValidateVisualAnswers parses visual_answers_density and checks expected_visual_answers_density.
func ValidateVisualAnswers(densityRaw json.RawMessage, expectedDensity, outDensity *string) error {
	if densityRaw != nil {
		var density string
		if err := json.Unmarshal(densityRaw, &density); err != nil || !ValidVisualAnswersDensity(density) {
			return errors.New("visual_answers_density must be auto, compact or text_only")
		}
		if density == "" {
			density = VisualAnswersDensityAuto
		}
		*outDensity = density
	}
	if expectedDensity != nil && !ValidVisualAnswersDensity(*expectedDensity) {
		return errors.New("expected_visual_answers_density must be auto, compact or text_only")
	}
	return nil
}

// boolLock is one optional boolean setting's write/expected/current values for optimistic-lock checking (BoolLock).
type boolLock struct {
	name              string
	written, expected *bool
	current           bool
}

// BoolLock is one optional boolean setting for CheckLabsConflicts: its name, the written and expected values (nil:
// not sent) and the value now in force.
func BoolLock(name string, written, expected *bool, current bool) boolLock {
	return boolLock{name: name, written: written, expected: expected, current: current}
}

// CheckLabsConflicts checks optimistic-lock expectations across boolean Labs settings and visual_answers_density.
func CheckLabsConflicts(densityRaw json.RawMessage, expectedDensity *string, currentDensity string, bools ...boolLock) error {
	for _, b := range bools {
		if b.written != nil && b.expected != nil && *b.expected != b.current {
			return fmt.Errorf("%w: %s setting changed", ErrLabsConflict, b.name)
		}
	}
	if densityRaw != nil && expectedDensity != nil {
		if VisualAnswersDensityMode(*expectedDensity) != VisualAnswersDensityMode(currentDensity) {
			return fmt.Errorf("%w: visual_answers_density setting changed", ErrLabsConflict)
		}
	}
	return nil
}

// ApplyVisualAnswers copies any written visual-answers fields onto the persisted settings values.
func ApplyVisualAnswers(density *string, intelligentUI, lane2B **bool, densityRaw json.RawMessage, newDensity string, newIntelligentUI, newLane2B *bool) {
	if densityRaw != nil {
		*density = newDensity
	}
	if newIntelligentUI != nil {
		*intelligentUI = newIntelligentUI
	}
	if newLane2B != nil {
		*lane2B = newLane2B
	}
}

// VisualAnswersChanged reports whether any effective visual-answers setting changed between before and after.
func VisualAnswersChanged(beforeDensity, afterDensity string, beforeUI, afterUI, beforeLane2B, afterLane2B *bool) bool {
	return VisualAnswersDensityMode(beforeDensity) != VisualAnswersDensityMode(afterDensity) ||
		BoolOn(beforeUI) != BoolOn(afterUI) ||
		BoolOn(beforeLane2B) != BoolOn(afterLane2B)
}

// optionCheck is one allowlist validation rule's verdict and the message it fails with (StringOption, OptionalString,
// IntOption).
type optionCheck struct {
	ok      bool
	message string
}

// StringOption allows value when it is empty or one of allowed.
func StringOption(value string, allowed []string, message string) optionCheck {
	return optionCheck{ok: value == "" || slices.Contains(allowed, value), message: message}
}

// OptionalString allows a value not sent (nil) or one of allowed; a sent empty string must be in allowed too.
func OptionalString(value *string, allowed []string, message string) optionCheck {
	return optionCheck{ok: value == nil || slices.Contains(allowed, *value), message: message}
}

// IntOption allows a value not sent (nil) or one of allowed.
func IntOption(value *int, allowed []int, message string) optionCheck {
	return optionCheck{ok: value == nil || slices.Contains(allowed, *value), message: message}
}

// ValidateOptions runs the allowlist checks in order and returns the first one's error.
func ValidateOptions(checks ...optionCheck) error {
	for _, c := range checks {
		if !c.ok {
			return errors.New(c.message)
		}
	}
	return nil
}
