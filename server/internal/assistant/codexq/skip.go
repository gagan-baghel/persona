package codexq

import (
	"context"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/askround"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// SkipHistory reports whether Persona closed an exact native call, including cards with a different set of remaining questions.
type SkipHistory interface {
	SkippedCodexQuestion(context.Context, proto.Interaction) (bool, error)
}

// SkippedCall checks the durable call history on a bounded context when the store supports it.
func SkippedCall(ctx context.Context, store any, ix proto.Interaction, timeout time.Duration) (bool, error) {
	history, ok := store.(SkipHistory)
	if !ok || !ix.IsNativeCodexQuestion() {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return history.SkippedCodexQuestion(ctx, ix)
}

// SkipOutcomeStore records an interaction outcome and reads it back.
type SkipOutcomeStore interface {
	FinishInteractionOccurrence(context.Context, proto.Interaction, string, *proto.Resolution) (matched, currentTerminal bool, err error)
	InteractionOutcome(context.Context, string) (string, *proto.Resolution, error)
}

// PersistSkip verifies the saved cancellation before the manager retires the card.
func PersistSkip(ctx context.Context, store SkipOutcomeStore, ix proto.Interaction, r proto.Resolution, by string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(db.WithEndedBy(context.WithoutCancel(ctx), by), timeout)
	defer cancel()
	matched, _, err := store.FinishInteractionOccurrence(ctx, ix, "cancelled", &r)
	if err != nil {
		return err
	}
	if !matched {
		return askround.ErrInteractionIDReused
	}
	_, kept, err := store.InteractionOutcome(ctx, ix.ID)
	if err != nil {
		return err
	}
	if kept == nil || !kept.IsQuestionCancel() {
		return askround.ErrInteractionIDReused
	}
	return nil
}

// allowSkip derives the manager's action from the node's stable occurrence evidence.
func allowSkip(ix proto.Interaction, p proto.CodexInteractions, canStoreSkip bool) proto.Interaction {
	if ix.IsNativeCodexQuestion() {
		ix.CanCancel = canStoreSkip && p.NativeEvidence && !ix.CreatedAt.IsZero() &&
			slices.Contains(p.SkippableQuestions, proto.CodexQuestionID(ix.ID))
	}
	return ix
}

// RestoreListedIntent also consults the durable skip for the call if its remaining indices changed the card ID.
func RestoreListedIntent(ctx context.Context, store any, rec *db.InteractionRecord, ix proto.Interaction,
	sameOccurrence func(a, b proto.Interaction) bool, timeout time.Duration,
) (intent *db.CodexQuestionIntent, skip bool, err error) {
	intent, skip = RestoreIntent(rec, ix, sameOccurrence)
	if skip {
		return nil, true, nil
	}
	skipped, err := SkippedCall(ctx, store, ix, timeout)
	return intent, skipped || err != nil, err
}
