package settings

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// RetiredModelLedBundleKey was the read-only persona_settings preview of the model_led enablement bundle.
const RetiredModelLedBundleKey = "assistant.model_led_bundle"

// ErrModelLedBundleRetired is persona_settings' answer to any action on RetiredModelLedBundleKey.
var ErrModelLedBundleRetired = i18n.ErrEnglish("assistant-profile.model_led_bundle_retired")

// ModelLedBundleRoutes answers the retired bundle routes: GET 404 and POST 410, both model_led_retired. Neither reads
// or changes any setting.
//
// Deprecated: Keep the HTTP replies until assistant.model-led-bundle-get and
// assistant.model-led-bundle-post are cleared. Stored policy migration is separate.
func ModelLedBundleRoutes(handle func(string, http.HandlerFunc)) {
	handle(assistantwire.RouteModelLedBundlePreview, func(w http.ResponseWriter, _ *http.Request) {
		apierr.WriteCode(w, http.StatusNotFound, NoticeModelLedRetired, ErrModelLedBundleRetired)
	})
	handle(assistantwire.RouteModelLedBundleApply, func(w http.ResponseWriter, _ *http.Request) {
		apierr.WriteCode(w, http.StatusGone, NoticeModelLedRetired, ErrModelLedBundleRetired)
	})
}

// ModelLedRetirementOperation names the one-time startup move of a stored model_led to guided in the decision history.
const ModelLedRetirementOperation = "migration.retire_model_led"

// ModelLedRetirementSummary is the decision-history summary of that move.
const ModelLedRetirementSummary = OrchestrationPolicyKey + ": the retired model_led tier was moved to guided on startup"

// SettingsStore reads and writes one stored setting as JSON.
type SettingsStore interface {
	Setting(ctx context.Context, key string, out any) (bool, error)
	PutSetting(ctx context.Context, key string, v any) error
}

// RetireStoredModelLed is the one-time move of the assistant settings stored under key from model_led (any case or
// spacing) to guided: RetireModelLedPolicy, so only orchestration_policy changes. When st keeps the decision history
// the move is recorded there first (operation ModelLedRetirementOperation, interaction id newID()), as the owner's own
// audited settings changes are; if that record cannot be written nothing is saved, and the next start tries again.
// It reports whether the stored value moved. The caller holds the settings write lock.
func RetireStoredModelLed(ctx context.Context, st SettingsStore, key string, newID func() string, logf func(string, ...any)) (bool, error) {
	var stored map[string]json.RawMessage
	if found, err := st.Setting(ctx, key, &stored); err != nil || !found {
		return false, err
	}
	before := stored["orchestration_policy"]
	if !RetireModelLedPolicy(stored) {
		return false, nil
	}
	save := func(ctx context.Context) error { return st.PutSetting(ctx, key, stored) }
	writer, ok := st.(decisionHistory)
	if !ok {
		return true, save(ctx)
	}
	after := json.RawMessage(`"` + OrchestrationGuided + `"`)
	restore, _ := json.Marshal(map[string]any{"action": "set", "key": OrchestrationPolicyKey, "value": after})
	audit := NewReversibleAudit(ModelLedRetirementOperation, ToolName, ModelLedRetirementOperation, OrchestrationPolicyKey,
		before, after, ToolName, restore, "")
	err := ApplyReversibleWith(ctx, writer, proto.Interaction{ID: newID(), Summary: ModelLedRetirementSummary}, audit, logf, save)
	return err == nil, err
}
