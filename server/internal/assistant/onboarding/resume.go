package onboarding

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Resume reads the owner's durable progress without writing it. A missing record answers not_started so a client can
// offer Start; a disabled feature does not even read the owner's state key.
func (s *Service) Resume(ctx context.Context, owner assistantwire.OnboardingOwnerID) (assistantwire.OnboardingReply, error) {
	if !validOwner(owner) {
		return assistantwire.OnboardingReply{}, ErrInvalidOwner
	}
	enabled, err := s.enabled(ctx)
	if err != nil || !enabled {
		return disabledReply(owner), err
	}
	var raw json.RawMessage
	found, err := s.store.Setting(ctx, stateKey(owner), &raw)
	if err != nil {
		return assistantwire.OnboardingReply{}, fmt.Errorf("read onboarding state: %w", err)
	}
	if !found {
		reply := disabledReply(owner)
		reply.State.Enabled = true
		return reply, nil
	}
	rec, err := decodeRecord(raw, owner)
	if err != nil {
		return assistantwire.OnboardingReply{}, err
	}
	return assistantwire.OnboardingReply{State: rec.wire(true)}, nil
}

// Start creates the owner's progress once. Repeating Start, even from another device, returns the original start
// receipt without changing the stored record or resetting settled steps.
func (s *Service) Start(ctx context.Context, owner assistantwire.OnboardingOwnerID,
	req assistantwire.OnboardingStartRequest) (assistantwire.OnboardingReply, error) {
	if !validOwner(owner) {
		return assistantwire.OnboardingReply{}, ErrInvalidOwner
	}
	if !validDevice(req.DeviceID) {
		return assistantwire.OnboardingReply{}, ErrInvalidDevice
	}
	if !validReceipt(req.ReceiptID) {
		return assistantwire.OnboardingReply{}, ErrInvalidReceipt
	}
	enabled, err := s.enabled(ctx)
	if err != nil || !enabled {
		return disabledReply(owner), err
	}
	var reply assistantwire.OnboardingReply
	_, err = s.store.UpdateSetting(ctx, stateKey(owner), func(raw json.RawMessage) (json.RawMessage, error) {
		if len(raw) == 0 {
			// Read the clock only after the first-write lock is held, so a waiting writer cannot backdate this record.
			rec := startedRecord(owner, req.DeviceID, req.ReceiptID, s.now().UTC())
			reply = receiptReply(rec, rec.Receipts[0], false)
			return json.Marshal(rec)
		}
		rec, err := decodeRecord(raw, owner)
		if err != nil {
			return nil, err
		}
		if previous, ok := rec.receipt(req.ReceiptID); ok {
			if !receiptMatches(previous, req.DeviceID, assistantwire.OnboardingActionStart, "") {
				return nil, ErrReceiptConflict
			}
			reply = receiptReply(rec, previous, true)
			return nil, nil
		}
		reply = receiptReply(rec, rec.Receipts[0], true)
		return nil, nil
	})
	if err != nil {
		return assistantwire.OnboardingReply{}, err
	}
	return reply, nil
}

// Complete marks the next pending step complete and returns its durable receipt.
func (s *Service) Complete(ctx context.Context, owner assistantwire.OnboardingOwnerID,
	req assistantwire.OnboardingStepRequest) (assistantwire.OnboardingReply, error) {
	return s.apply(ctx, owner, req, assistantwire.OnboardingActionComplete)
}

// Skip marks the next pending step skipped and returns its durable receipt.
func (s *Service) Skip(ctx context.Context, owner assistantwire.OnboardingOwnerID,
	req assistantwire.OnboardingStepRequest) (assistantwire.OnboardingReply, error) {
	return s.apply(ctx, owner, req, assistantwire.OnboardingActionSkip)
}

func (s *Service) apply(ctx context.Context, owner assistantwire.OnboardingOwnerID,
	req assistantwire.OnboardingStepRequest, action assistantwire.OnboardingAction) (assistantwire.OnboardingReply, error) {
	if !validOwner(owner) {
		return assistantwire.OnboardingReply{}, ErrInvalidOwner
	}
	if !validDevice(req.DeviceID) {
		return assistantwire.OnboardingReply{}, ErrInvalidDevice
	}
	if !validReceipt(req.ReceiptID) {
		return assistantwire.OnboardingReply{}, ErrInvalidReceipt
	}
	if !req.StepID.Valid() {
		return assistantwire.OnboardingReply{}, ErrUnknownStep
	}
	enabled, err := s.enabled(ctx)
	if err != nil || !enabled {
		return disabledReply(owner), err
	}
	var reply assistantwire.OnboardingReply
	_, err = s.store.UpdateSetting(ctx, stateKey(owner), func(raw json.RawMessage) (json.RawMessage, error) {
		if len(raw) == 0 {
			return nil, ErrNotStarted
		}
		rec, err := decodeRecord(raw, owner)
		if err != nil {
			return nil, err
		}
		// The clock belongs inside the row lock: this request may have waited behind a newer Start or step.
		now := rec.mutationTime(s.now().UTC())
		receipt, duplicate, changed, err := rec.settle(req.DeviceID, req.ReceiptID, req.StepID, action, now)
		if err != nil {
			return nil, err
		}
		reply = receiptReply(rec, receipt, duplicate)
		if !changed {
			return nil, nil
		}
		return json.Marshal(rec)
	})
	if err != nil {
		return assistantwire.OnboardingReply{}, err
	}
	return reply, nil
}
