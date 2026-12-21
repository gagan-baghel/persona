package assistantwire

import "time"

// Routes for the opt-in, owner-scoped onboarding state machine.
const (
	RouteAssistantOnboarding         = "/api/v1/assistant/onboarding"
	RouteAssistantOnboardingStart    = "/api/v1/assistant/onboarding/start"
	RouteAssistantOnboardingComplete = "/api/v1/assistant/onboarding/complete"
	RouteAssistantOnboardingSkip     = "/api/v1/assistant/onboarding/skip"
)

func init() {
	Routes = append(Routes,
		"GET "+RouteAssistantOnboarding,
		"POST "+RouteAssistantOnboardingStart,
		"POST "+RouteAssistantOnboardingComplete,
		"POST "+RouteAssistantOnboardingSkip,
	)
}

// OnboardingOwnerID is the authenticated owner whose progress is stored.
type OnboardingOwnerID string

// OnboardingDeviceID identifies the device that submitted a receipt. Progress is not tied to it.
type OnboardingDeviceID string

// OnboardingReceiptID is a client-chosen idempotency key, unique within one owner's onboarding record.
type OnboardingReceiptID string

// OnboardingStepID uses the existing main-conversation readiness step identifiers.
type OnboardingStepID string

const (
	OnboardingStepComputer     OnboardingStepID = "computer"
	OnboardingStepClaude       OnboardingStepID = "claude"
	OnboardingStepModel        OnboardingStepID = "model"
	OnboardingStepFirstMessage OnboardingStepID = "first_message"
)

// Valid reports whether id is one of the four ordered onboarding steps.
func (id OnboardingStepID) Valid() bool {
	switch id {
	case OnboardingStepComputer, OnboardingStepClaude, OnboardingStepModel, OnboardingStepFirstMessage:
		return true
	}
	return false
}

// OnboardingStepStatus is the durable disposition of one step. Unknown values remain invalid when decoded.
type OnboardingStepStatus string

const (
	OnboardingStepPending   OnboardingStepStatus = "pending"
	OnboardingStepCompleted OnboardingStepStatus = "completed"
	OnboardingStepSkipped   OnboardingStepStatus = "skipped"
)

// Valid reports whether status is a known step disposition.
func (status OnboardingStepStatus) Valid() bool {
	switch status {
	case OnboardingStepPending, OnboardingStepCompleted, OnboardingStepSkipped:
		return true
	}
	return false
}

// OnboardingStatus is the server-computed lifecycle an onboarding client renders.
type OnboardingStatus string

const (
	OnboardingNotStarted OnboardingStatus = "not_started"
	OnboardingInProgress OnboardingStatus = "in_progress"
	OnboardingComplete   OnboardingStatus = "complete"
)

// Valid reports whether status is a known onboarding lifecycle.
func (status OnboardingStatus) Valid() bool {
	switch status {
	case OnboardingNotStarted, OnboardingInProgress, OnboardingComplete:
		return true
	}
	return false
}

// OnboardingAction is a mutation accepted by the state machine.
type OnboardingAction string

const (
	OnboardingActionStart    OnboardingAction = "start"
	OnboardingActionComplete OnboardingAction = "complete"
	OnboardingActionSkip     OnboardingAction = "skip"
)

// Valid reports whether action is a known onboarding mutation.
func (action OnboardingAction) Valid() bool {
	switch action {
	case OnboardingActionStart, OnboardingActionComplete, OnboardingActionSkip:
		return true
	}
	return false
}

// OnboardingStartRequest begins an owner's resumable onboarding. ReceiptID makes a retried start safe.
type OnboardingStartRequest struct {
	DeviceID  OnboardingDeviceID  `json:"device_id"`
	ReceiptID OnboardingReceiptID `json:"receipt_id"`
}

// OnboardingStepRequest settles the owner's next pending step. Repeating it returns the original receipt.
type OnboardingStepRequest struct {
	DeviceID  OnboardingDeviceID  `json:"device_id"`
	ReceiptID OnboardingReceiptID `json:"receipt_id"`
	StepID    OnboardingStepID    `json:"step_id"`
}

// OnboardingStep is one ordered step's durable disposition.
type OnboardingStep struct {
	ID        OnboardingStepID     `json:"id"`
	Status    OnboardingStepStatus `json:"status"`
	UpdatedAt time.Time            `json:"updated_at,omitzero"`
}

// OnboardingReceipt proves that one mutation was accepted. A duplicate response carries the original unchanged.
type OnboardingReceipt struct {
	ID        OnboardingReceiptID `json:"id"`
	DeviceID  OnboardingDeviceID  `json:"device_id"`
	Action    OnboardingAction    `json:"action"`
	StepID    OnboardingStepID    `json:"step_id,omitempty"`
	CreatedAt time.Time           `json:"created_at"`
}

// OnboardingState is the authoritative cross-device view. NextStepID is empty once every step is settled.
type OnboardingState struct {
	Version     int                 `json:"version"`
	Enabled     bool                `json:"enabled"`
	OwnerID     OnboardingOwnerID   `json:"owner_id"`
	Status      OnboardingStatus    `json:"status"`
	NextStepID  OnboardingStepID    `json:"next_step_id,omitempty"`
	Steps       []OnboardingStep    `json:"steps"`
	Receipts    []OnboardingReceipt `json:"receipts"`
	StartedAt   time.Time           `json:"started_at,omitzero"`
	UpdatedAt   time.Time           `json:"updated_at,omitzero"`
	CompletedAt time.Time           `json:"completed_at,omitzero"`
}

// OnboardingReply returns the latest state after any operation. Resume has no receipt.
type OnboardingReply struct {
	State     OnboardingState    `json:"state"`
	Receipt   *OnboardingReceipt `json:"receipt,omitempty"`
	Duplicate bool               `json:"duplicate"`
}
