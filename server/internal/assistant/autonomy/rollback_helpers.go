package autonomy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/externalsourcestore"
	w "github.com/nwverse/persona/server/internal/assistantwire"
)

// CheckTrustAfter verifies that the live tasks.trust set still equals expectedAfter.
func CheckTrustAfter(have map[string]bool, expectedAfter []string) error {
	if !stringSlicesEqual(sortedStringSlice(have), expectedAfter) {
		return fmt.Errorf("%w: tasks.trust changed since audited write", ErrRollbackConflict)
	}
	return nil
}

// RestoreTrustSet verifies have matches expectedAfter and replaces its contents with restoreBefore.
func RestoreTrustSet(have map[string]bool, expectedAfter, restoreBefore []string) error {
	if err := CheckTrustAfter(have, expectedAfter); err != nil {
		return err
	}
	clear(have)
	for _, k := range restoreBefore {
		have[k] = true
	}
	return nil
}

// WatchRollbackStore is the narrow store surface needed to digest and revert watch_source writes.
type WatchRollbackStore interface {
	ExternalWatch(context.Context, w.ExternalWatchID) (w.ExternalWatch, bool, error)
	DeleteExternalWatch(context.Context, w.ExternalWatchID) error
	SetExternalWatchStatus(context.Context, w.ExternalWatchID, w.ExternalWatchStatus, time.Time) (w.ExternalWatch, error)
}

// DigestWatch computes a stable digest of a watch's user-configurable definition and status.
func DigestWatch(watch w.ExternalWatch) (string, error) {
	raw, err := json.Marshal(struct {
		ID              w.ExternalWatchID     `json:"id"`
		Title           string                `json:"title"`
		ExternalRef     w.ExternalRef         `json:"external_ref"`
		PreFilter       w.ExternalPreFilter   `json:"pre_filter"`
		OnMatch         w.ExternalWatchAction `json:"on_match"`
		OneShot         bool                  `json:"one_shot"`
		Instruction     string                `json:"instruction"`
		Status          w.ExternalWatchStatus `json:"status"`
		NewConversation bool                  `json:"new_conversation"`
		Space           string                `json:"space"`
	}{
		ID:              watch.ID,
		Title:           watch.Title,
		ExternalRef:     watch.ExternalRef,
		PreFilter:       watch.PreFilter,
		OnMatch:         watch.OnMatch,
		OneShot:         watch.OneShot,
		Instruction:     watch.Instruction,
		Status:          watch.Status,
		NewConversation: watch.NewConversation,
		Space:           watch.Space,
	})
	if err != nil {
		return "", err
	}
	return CanonicalDigest(raw)
}

// RollbackWatch reverts an autonomous watch_source create or resume after verifying expectedAfterDigest.
func RollbackWatch(ctx context.Context, st WatchRollbackStore, action, watchID, expectedAfterDigest string) error {
	if st == nil {
		return ErrRollbackUnavailable
	}
	id := w.ExternalWatchID(watchID)
	cur, found, err := st.ExternalWatch(ctx, id)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("%w: watch %s no longer exists", ErrRollbackConflict, watchID)
	}
	curDigest, err := DigestWatch(cur)
	if err != nil {
		return err
	}
	if curDigest != expectedAfterDigest {
		return fmt.Errorf("%w: watch %s changed since audited action", ErrRollbackConflict, watchID)
	}
	switch action {
	case "create":
		return st.DeleteExternalWatch(ctx, id)
	case "resume":
		_, err := st.SetExternalWatchStatus(ctx, id, w.ExternalWatchPaused, time.Now().UTC())
		return err
	default:
		return ErrNotReversible
	}
}

// ExternalSourceRollbackStore is the narrow store surface needed to revert external_sources_write mutations.
type ExternalSourceRollbackStore interface {
	ExternalSourcePolicies(context.Context, []w.ExternalRef, w.ExternalBindingID) ([]w.ExternalScopedPolicy, *w.ExternalBinding, error)
	CreateExternalBinding(context.Context, w.ExternalBindingInput) (w.ExternalBinding, error)
	ChangeExternalBinding(context.Context, w.ExternalBinding, *w.ExternalBindingInput) error
	ChangeExternalSourcePolicy(context.Context, w.ExternalScopedPolicy, w.ExternalPolicy) error
}

// RollbackExternalSources reverts an autonomous external_sources_write mutation using CAS dirty-write checks.
func RollbackExternalSources(ctx context.Context, st ExternalSourceRollbackStore, action string, beforeRaw, afterRaw json.RawMessage, expectedAfterDigest string) error {
	if st == nil {
		return ErrRollbackUnavailable
	}
	if got, err := CanonicalDigest(afterRaw); err != nil || got != expectedAfterDigest {
		return fmt.Errorf("%w: external source rollback snapshot mismatch", ErrRollbackConflict)
	}
	switch action {
	case "set_policy":
		var before, after w.ExternalScopedPolicy
		if json.Unmarshal(beforeRaw, &before) != nil || json.Unmarshal(afterRaw, &after) != nil {
			return ErrNotReversible
		}
		err := st.ChangeExternalSourcePolicy(ctx, before, after.Policy)
		if errors.Is(err, externalsourcestore.ErrChangeStale) {
			return fmt.Errorf("%w: external source policy changed since audited action", ErrRollbackConflict)
		}
		return err
	case "create_binding":
		var after w.ExternalBinding
		if json.Unmarshal(afterRaw, &after) != nil || after.ID == "" {
			return ErrNotReversible
		}
		err := st.ChangeExternalBinding(ctx, after, nil)
		if errors.Is(err, externalsourcestore.ErrChangeStale) {
			return fmt.Errorf("%w: external source binding %s changed since audited action", ErrRollbackConflict, after.ID)
		}
		return err
	case "update_binding":
		var before, after w.ExternalBinding
		if json.Unmarshal(beforeRaw, &before) != nil || json.Unmarshal(afterRaw, &after) != nil || after.ID == "" {
			return ErrNotReversible
		}
		restore := before.ExternalBindingInput
		err := st.ChangeExternalBinding(ctx, after, &restore)
		if errors.Is(err, externalsourcestore.ErrChangeStale) {
			return fmt.Errorf("%w: external source binding %s changed since audited action", ErrRollbackConflict, after.ID)
		}
		return err
	case "delete_binding":
		var before w.ExternalBinding
		if json.Unmarshal(beforeRaw, &before) != nil {
			return ErrNotReversible
		}
		_, existing, err := st.ExternalSourcePolicies(ctx, []w.ExternalRef{}, before.ID)
		if err != nil {
			return err
		}
		if existing != nil {
			return fmt.Errorf("%w: external source binding %s already exists", ErrRollbackConflict, before.ID)
		}
		_, err = st.CreateExternalBinding(ctx, before.ExternalBindingInput)
		if errors.Is(err, externalsourcestore.ErrBindingExists) {
			return fmt.Errorf("%w: external source binding conflict during restore", ErrRollbackConflict)
		}
		return err
	default:
		return ErrNotReversible
	}
}
