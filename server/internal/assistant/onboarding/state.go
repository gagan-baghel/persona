package onboarding

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const (
	// FeatureSetting is the explicit opt-in switch. It is deliberately not registered as an enabled default.
	FeatureSetting = "assistant.onboarding_state"
	// DefaultEnabled keeps existing installations unchanged when the switch is absent.
	DefaultEnabled = false

	stateVersion    = 1
	stateKeyPrefix  = FeatureSetting + "/"
	maxOwnerBytes   = 256
	maxDeviceBytes  = 256
	maxReceiptBytes = 128
)

var (
	ErrInvalidOwner    = errors.New("onboarding owner must be a non-empty identifier")
	ErrInvalidDevice   = errors.New("onboarding device must be a non-empty identifier")
	ErrInvalidReceipt  = errors.New("onboarding receipt must be a non-empty identifier")
	ErrUnknownStep     = errors.New("onboarding step is not in the ordered setup")
	ErrNotStarted      = errors.New("onboarding has not started")
	ErrStepOrder       = errors.New("onboarding step is not the next pending step")
	ErrStepSettled     = errors.New("onboarding step is already settled with another action")
	ErrReceiptConflict = errors.New("onboarding receipt was already used for another operation")
)

// Store is the assistant's durable Postgres settings interface. UpdateSetting holds a row lock, including on first
// write; a nil edit result commits no change. No local state file is involved.
type Store interface {
	Setting(context.Context, string, any) (bool, error)
	UpdateSetting(context.Context, string, func(json.RawMessage) (json.RawMessage, error)) (json.RawMessage, error)
}

// Service applies onboarding operations through Store. It caches no progress, so a new Service on the same durable
// Store resumes exactly where the previous process stopped.
type Service struct {
	store Store
	now   func() time.Time
}

// New returns an onboarding service. The zero or nil service has no store and therefore keeps the feature off.
func New(store Store) *Service {
	return &Service{store: store, now: time.Now}
}

type stateRecord struct {
	Version   int                               `json:"version"`
	OwnerID   assistantwire.OnboardingOwnerID   `json:"owner_id"`
	Steps     []assistantwire.OnboardingStep    `json:"steps"`
	Receipts  []assistantwire.OnboardingReceipt `json:"receipts"`
	StartedAt time.Time                         `json:"started_at"`
	UpdatedAt time.Time                         `json:"updated_at"`
}

func emptyRecord(owner assistantwire.OnboardingOwnerID) stateRecord {
	return stateRecord{Version: stateVersion, OwnerID: owner, Steps: newSteps(), Receipts: []assistantwire.OnboardingReceipt{}}
}

func startedRecord(owner assistantwire.OnboardingOwnerID, deviceID assistantwire.OnboardingDeviceID,
	receiptID assistantwire.OnboardingReceiptID, now time.Time) stateRecord {
	rec := emptyRecord(owner)
	rec.StartedAt, rec.UpdatedAt = now, now
	rec.Receipts = append(rec.Receipts, assistantwire.OnboardingReceipt{
		ID: receiptID, DeviceID: deviceID, Action: assistantwire.OnboardingActionStart, CreatedAt: now,
	})
	return rec
}

func (s *Service) enabled(ctx context.Context) (bool, error) {
	if s == nil || s.store == nil {
		return DefaultEnabled, nil
	}
	enabled := DefaultEnabled
	found, err := s.store.Setting(ctx, FeatureSetting, &enabled)
	if err != nil {
		return false, fmt.Errorf("read onboarding feature setting: %w", err)
	}
	return found && enabled, nil
}

func stateKey(owner assistantwire.OnboardingOwnerID) string {
	return stateKeyPrefix + base64.RawURLEncoding.EncodeToString([]byte(owner))
}

func validIdentifier(value string, limit int) bool {
	return value != "" && len(value) <= limit && strings.TrimSpace(value) == value &&
		!strings.ContainsAny(value, "\x00\r\n")
}

func validOwner(owner assistantwire.OnboardingOwnerID) bool {
	return validIdentifier(string(owner), maxOwnerBytes)
}

func validDevice(device assistantwire.OnboardingDeviceID) bool {
	return validIdentifier(string(device), maxDeviceBytes)
}

func validReceipt(receipt assistantwire.OnboardingReceiptID) bool {
	return validIdentifier(string(receipt), maxReceiptBytes)
}

func decodeRecord(raw json.RawMessage, owner assistantwire.OnboardingOwnerID) (stateRecord, error) {
	var rec stateRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return rec, fmt.Errorf("decode onboarding state: %w", err)
	}
	if err := rec.validate(owner); err != nil {
		return stateRecord{}, err
	}
	return rec, nil
}

func (rec stateRecord) validate(owner assistantwire.OnboardingOwnerID) error {
	if rec.Version != stateVersion || rec.OwnerID != owner || !validOwner(rec.OwnerID) {
		return errors.New("onboarding state has an incompatible version or owner")
	}
	if rec.StartedAt.IsZero() || rec.UpdatedAt.IsZero() || rec.UpdatedAt.Before(rec.StartedAt) {
		return errors.New("onboarding state has invalid lifecycle timestamps")
	}
	if len(rec.Steps) != len(stepIDs) {
		return errors.New("onboarding state does not contain the ordered setup steps")
	}
	seen := make(map[assistantwire.OnboardingReceiptID]struct{}, len(rec.Receipts))
	for i, step := range rec.Steps {
		if step.ID != stepIDs[i] || !step.Status.Valid() {
			return errors.New("onboarding state contains an unknown or out-of-order step")
		}
		if step.Status == assistantwire.OnboardingStepPending && !step.UpdatedAt.IsZero() ||
			step.Status != assistantwire.OnboardingStepPending && step.UpdatedAt.IsZero() {
			return errors.New("onboarding state has an invalid step timestamp")
		}
	}
	previousReceiptAt := rec.StartedAt
	for i, receipt := range rec.Receipts {
		if !validReceipt(receipt.ID) || !validDevice(receipt.DeviceID) || !receipt.Action.Valid() || receipt.CreatedAt.IsZero() {
			return errors.New("onboarding state contains an invalid receipt")
		}
		if _, exists := seen[receipt.ID]; exists {
			return errors.New("onboarding state contains a duplicate receipt")
		}
		seen[receipt.ID] = struct{}{}
		if receipt.CreatedAt.Before(previousReceiptAt) {
			return errors.New("onboarding state contains a backdated receipt")
		}
		previousReceiptAt = receipt.CreatedAt
		if i == 0 {
			if receipt.Action != assistantwire.OnboardingActionStart || receipt.StepID != "" ||
				!receipt.CreatedAt.Equal(rec.StartedAt) {
				return errors.New("onboarding state does not begin with a start receipt")
			}
			continue
		}
		step, ok := rec.step(receipt.StepID)
		if !ok || receipt.Action == assistantwire.OnboardingActionStart {
			return errors.New("onboarding receipt names no valid step action")
		}
		if receipt.Action == assistantwire.OnboardingActionComplete && step.Status != assistantwire.OnboardingStepCompleted ||
			receipt.Action == assistantwire.OnboardingActionSkip && step.Status != assistantwire.OnboardingStepSkipped ||
			!step.UpdatedAt.Equal(receipt.CreatedAt) {
			return errors.New("onboarding receipt does not match its step")
		}
	}
	if len(rec.Receipts) == 0 || !rec.UpdatedAt.Equal(rec.Receipts[len(rec.Receipts)-1].CreatedAt) {
		return errors.New("onboarding state is missing its latest receipt")
	}
	return nil
}

// mutationTime keeps a newly committed step at or after both lifecycle bounds. The caller reads now inside the
// UpdateSetting row lock, after decoding the latest committed record.
func (rec stateRecord) mutationTime(now time.Time) time.Time {
	if now.Before(rec.StartedAt) {
		now = rec.StartedAt
	}
	if now.Before(rec.UpdatedAt) {
		now = rec.UpdatedAt
	}
	return now
}

func (rec stateRecord) wire(enabled bool) assistantwire.OnboardingState {
	status := assistantwire.OnboardingNotStarted
	if !rec.StartedAt.IsZero() {
		status = assistantwire.OnboardingInProgress
	}
	next := rec.nextStep()
	if !rec.StartedAt.IsZero() && next == "" {
		status = assistantwire.OnboardingComplete
	}
	completedAt := time.Time{}
	if status == assistantwire.OnboardingComplete {
		completedAt = rec.UpdatedAt
	}
	steps := slices.Clone(rec.Steps)
	receipts := slices.Clone(rec.Receipts)
	if steps == nil {
		steps = []assistantwire.OnboardingStep{}
	}
	if receipts == nil {
		receipts = []assistantwire.OnboardingReceipt{}
	}
	return assistantwire.OnboardingState{
		Version: stateVersion, Enabled: enabled, OwnerID: rec.OwnerID, Status: status, NextStepID: next,
		Steps: steps, Receipts: receipts, StartedAt: rec.StartedAt, UpdatedAt: rec.UpdatedAt, CompletedAt: completedAt,
	}
}

func disabledReply(owner assistantwire.OnboardingOwnerID) assistantwire.OnboardingReply {
	return assistantwire.OnboardingReply{State: emptyRecord(owner).wire(false)}
}

func receiptReply(rec stateRecord, receipt assistantwire.OnboardingReceipt, duplicate bool) assistantwire.OnboardingReply {
	return assistantwire.OnboardingReply{State: rec.wire(true), Receipt: &receipt, Duplicate: duplicate}
}
