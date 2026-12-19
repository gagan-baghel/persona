package onboarding

import (
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// stepIDs intentionally match readiness without importing or modifying it. Hub setup's terminal step names are a
// separate installation protocol and never enter this owner-facing sequence.
var stepIDs = []assistantwire.OnboardingStepID{
	assistantwire.OnboardingStepComputer,
	assistantwire.OnboardingStepClaude,
	assistantwire.OnboardingStepModel,
	assistantwire.OnboardingStepFirstMessage,
}

func newSteps() []assistantwire.OnboardingStep {
	steps := make([]assistantwire.OnboardingStep, 0, len(stepIDs))
	for _, id := range stepIDs {
		steps = append(steps, assistantwire.OnboardingStep{ID: id, Status: assistantwire.OnboardingStepPending})
	}
	return steps
}

func (rec stateRecord) step(id assistantwire.OnboardingStepID) (assistantwire.OnboardingStep, bool) {
	for _, step := range rec.Steps {
		if step.ID == id {
			return step, true
		}
	}
	return assistantwire.OnboardingStep{}, false
}

func (rec stateRecord) nextStep() assistantwire.OnboardingStepID {
	for _, step := range rec.Steps {
		if step.Status == assistantwire.OnboardingStepPending {
			return step.ID
		}
	}
	return ""
}

func (rec stateRecord) receipt(id assistantwire.OnboardingReceiptID) (assistantwire.OnboardingReceipt, bool) {
	for _, receipt := range rec.Receipts {
		if receipt.ID == id {
			return receipt, true
		}
	}
	return assistantwire.OnboardingReceipt{}, false
}

func (rec stateRecord) stepReceipt(id assistantwire.OnboardingStepID) (assistantwire.OnboardingReceipt, bool) {
	for _, receipt := range rec.Receipts {
		if receipt.StepID == id {
			return receipt, true
		}
	}
	return assistantwire.OnboardingReceipt{}, false
}

func receiptMatches(receipt assistantwire.OnboardingReceipt, device assistantwire.OnboardingDeviceID,
	action assistantwire.OnboardingAction, step assistantwire.OnboardingStepID) bool {
	return receipt.DeviceID == device && receipt.Action == action && receipt.StepID == step
}

// settle returns changed false for both an exact receipt retry and a repeated disposition with a fresh receipt. In
// either case the original receipt is returned, no write is requested, and NextStepID stays past the settled step.
func (rec *stateRecord) settle(device assistantwire.OnboardingDeviceID, receiptID assistantwire.OnboardingReceiptID,
	stepID assistantwire.OnboardingStepID, action assistantwire.OnboardingAction, now time.Time,
) (receipt assistantwire.OnboardingReceipt, duplicate, changed bool, err error) {
	if previous, ok := rec.receipt(receiptID); ok {
		if !receiptMatches(previous, device, action, stepID) {
			return receipt, false, false, ErrReceiptConflict
		}
		return previous, true, false, nil
	}
	current, ok := rec.step(stepID)
	if !ok {
		return receipt, false, false, ErrUnknownStep
	}
	if current.Status != assistantwire.OnboardingStepPending {
		previous, found := rec.stepReceipt(stepID)
		if found && previous.Action == action {
			return previous, true, false, nil
		}
		return receipt, false, false, ErrStepSettled
	}
	if rec.nextStep() != stepID {
		return receipt, false, false, ErrStepOrder
	}

	switch action {
	case assistantwire.OnboardingActionComplete:
		current.Status = assistantwire.OnboardingStepCompleted
	case assistantwire.OnboardingActionSkip:
		current.Status = assistantwire.OnboardingStepSkipped
	default:
		return receipt, false, false, ErrUnknownStep
	}
	current.UpdatedAt = now
	for i := range rec.Steps {
		if rec.Steps[i].ID == stepID {
			rec.Steps[i] = current
			break
		}
	}
	receipt = assistantwire.OnboardingReceipt{
		ID: receiptID, DeviceID: device, Action: action, StepID: stepID, CreatedAt: now,
	}
	rec.Receipts = append(rec.Receipts, receipt)
	rec.UpdatedAt = now
	return receipt, false, true, nil
}
