package attentionmetrics

import (
	"context"
	"errors"
	"testing"
	"time"

	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

type settingsOnlyStore struct{}

func (settingsOnlyStore) Setting(_ context.Context, key string, out any) (bool, error) {
	switch key {
	case acceptanceSettingKey:
		asks := out.(*map[string]acceptanceAsk)
		*asks = map[string]acceptanceAsk{}
	case askTodosSettingKey:
		rows := out.(*[]storedAskTodo)
		*rows = nil
	default:
		return false, nil
	}
	return true, nil
}

type reconcileEnabledStore struct{ settingsOnlyStore }

func (reconcileEnabledStore) AttentionReconcileProposals(context.Context, time.Time, time.Time) ([]db.AttentionReconcileProposal, error) {
	return []db.AttentionReconcileProposal{{CreatedAt: at(3), Status: "confirmed"}, {CreatedAt: at(2), Status: "dismissed"}}, nil
}

type reconcileFailingStore struct{ settingsOnlyStore }

func (reconcileFailingStore) AttentionReconcileProposals(context.Context, time.Time, time.Time) ([]db.AttentionReconcileProposal, error) {
	return nil, errors.New("optional table unreadable")
}

func TestReadFeatureDetectsOptionalReconcileSource(t *testing.T) {
	without := Read(context.Background(), settingsOnlyStore{}, testNow).Window7
	if without.Sources.Interruptions != w.AttentionSourceUnavailable || without.Sources.Acceptance != w.AttentionSourceAvailable ||
		without.Sources.Confirmations != w.AttentionSourceUnavailable || without.Sources.Reconcile != w.AttentionSourceUnavailable {
		t.Fatalf("store without optional interfaces = %+v", without.Sources)
	}
	if without.Interruptions.Total != 0 || without.Guardrails.Reconcile.Available {
		t.Fatalf("store without reconcile = %+v", without)
	}

	with := Read(context.Background(), reconcileEnabledStore{}, testNow).Window7
	if with.Sources.Reconcile != w.AttentionSourceAvailable || !with.Guardrails.Reconcile.Available ||
		with.Guardrails.Reconcile.Confirmed != 1 || with.Guardrails.Reconcile.Dismissed != 1 || with.Guardrails.Reconcile.DismissalRate == nil || *with.Guardrails.Reconcile.DismissalRate != 0.5 {
		t.Fatalf("feature-detected reconcile = %+v", with.Guardrails.Reconcile)
	}

	failed := Read(context.Background(), reconcileFailingStore{}, testNow).Window7
	if failed.Sources.Reconcile != w.AttentionSourceUnavailable || failed.Guardrails.Reconcile.Available ||
		failed.Sources.Acceptance != w.AttentionSourceAvailable || failed.Sources.Interruptions != w.AttentionSourceUnavailable {
		t.Fatalf("optional reconcile error damaged other sources: %+v", failed)
	}
}
