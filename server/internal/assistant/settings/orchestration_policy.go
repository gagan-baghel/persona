package settings

import (
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
)

const (
	// OrchestrationPolicyKey is the persona_settings key for the assistant's task orchestration policy.
	OrchestrationPolicyKey = "assistant.orchestration_policy"
	// PrioritizeOwnerRequestsKey is the opt-in persona_settings key that elevates hub-verified owner-requested to-dos.
	PrioritizeOwnerRequestsKey = "assistant.prioritize_owner_requests"

	// OrchestrationGuided is the default tier preserving step-by-step workflow guidance.
	OrchestrationGuided = "guided"
	// OrchestrationAutonomous is the opt-in full-autonomy tier requiring explicit owner confirmation via Settings REST.
	OrchestrationAutonomous = "autonomous"
	// LegacyOrchestrationModelLed is the retired balanced tier. Its behaviour is part of autonomous now; a stored or
	// written model_led (in any case or spacing) reads as guided, is accepted on write as guided, and is rewritten to
	// guided once at startup (RetireModelLedPolicy). It never appears in an option list.
	LegacyOrchestrationModelLed = "model_led"

	// CodeAutonomousConfirmRequired is the stable HTTP 400 error code when escalating to autonomous without explicit confirmation.
	CodeAutonomousConfirmRequired = "autonomous_confirmation_required"
	// NoticeModelLedRetired is the orchestration_policy_notice a response carries when a model_led write or the
	// startup migration made the policy guided, so a client can tell the owner once.
	NoticeModelLedRetired = "model_led_retired"
)

// IsLegacyModelLed reports whether policy names the retired model_led tier, in any case or spacing.
func IsLegacyModelLed(policy string) bool {
	return strings.EqualFold(strings.TrimSpace(policy), LegacyOrchestrationModelLed)
}

// ValidOrchestrationPolicy reports whether policy may be written: guided, autonomous, or the retired model_led
// (accepted only so older clients and scripts keep working; it is stored as guided).
func ValidOrchestrationPolicy(policy string) bool {
	return policy == OrchestrationGuided || policy == OrchestrationAutonomous || IsLegacyModelLed(policy)
}

// NormalizeOrchestrationPolicy resolves any saved policy string to one of the two tiers, failing safe to guided.
func NormalizeOrchestrationPolicy(policy string) string {
	if policy == OrchestrationAutonomous {
		return OrchestrationAutonomous
	}
	return OrchestrationGuided
}

// UsesModelLedOrchestration reports whether policy uses the Model-Led principles and ceremony softening the retired
// model_led tier introduced. They are part of autonomous now, so this is true exactly under autonomous.
func UsesModelLedOrchestration(policy string) bool {
	return IsAutonomousOrchestration(policy)
}

// RetireModelLedPolicy rewrites a stored assistant settings object whose orchestration_policy is model_led to guided.
// It touches no other field (each keeps its stored bytes) and reports whether it changed anything, so running it again
// is a no-op. guided is a value every older build accepts, so rolling back after it is safe.
func RetireModelLedPolicy(stored map[string]json.RawMessage) bool {
	raw, ok := stored["orchestration_policy"]
	if !ok {
		return false
	}
	var policy string
	if json.Unmarshal(raw, &policy) != nil || !IsLegacyModelLed(policy) {
		return false
	}
	stored["orchestration_policy"] = json.RawMessage(`"` + OrchestrationGuided + `"`)
	return true
}

// OrchestrationPolicyNotice is the orchestration_policy_notice for a write of raw: NoticeModelLedRetired when it names
// model_led, else empty.
func OrchestrationPolicyNotice(raw json.RawMessage) string {
	var policy string
	if raw != nil && json.Unmarshal(raw, &policy) == nil && IsLegacyModelLed(policy) {
		return NoticeModelLedRetired
	}
	return ""
}

// IsAutonomousOrchestration reports whether policy is explicitly set to the opt-in autonomous tier.
func IsAutonomousOrchestration(policy string) bool {
	return NormalizeOrchestrationPolicy(policy) == OrchestrationAutonomous
}

// ValidateOrchestrationPolicyHTTP parses orchestration_policy on PUT/PATCH /api/v1/assistant and enforces
// explicit owner confirmation (confirm_autonomous=true) whenever writing autonomous.
// Downgrades to guided succeed immediately without confirmation; the retired model_led is stored as guided.
func ValidateOrchestrationPolicyHTTP(raw json.RawMessage, confirmAutonomous *bool, out *string) (string, error) {
	if raw == nil {
		return "", nil
	}
	var policy string
	if err := json.Unmarshal(raw, &policy); err != nil || !ValidOrchestrationPolicy(policy) {
		return "", i18n.Err("assistant-profile.bad_orchestration_policy")
	}
	if policy == OrchestrationAutonomous && (confirmAutonomous == nil || !*confirmAutonomous) {
		return CodeAutonomousConfirmRequired, i18n.Err("assistant-profile.autonomous_confirmation_required")
	}
	*out = NormalizeOrchestrationPolicy(policy)
	return "", nil
}

// ValidateOrchestrationPolicyToolWrite parses orchestration_policy writes coming from AI/MCP tools
// (persona_settings single set and batch). It unconditionally blocks escalating to autonomous so
// no AI or MCP tool — including an assistant already in autonomous mode — can self-escalate. The retired model_led
// is accepted as guided (ModelLedRetiredToolNote says so to the caller).
func ValidateOrchestrationPolicyToolWrite(raw json.RawMessage) (string, error) {
	var policy string
	if err := json.Unmarshal(raw, &policy); err != nil || !ValidOrchestrationPolicy(policy) {
		return "", i18n.Err("assistant-profile.bad_orchestration_policy")
	}
	if policy == OrchestrationAutonomous {
		return "", i18n.Err("assistant-profile.autonomous_owner_settings_only")
	}
	return NormalizeOrchestrationPolicy(policy), nil
}

// ModelLedRetiredToolNote is what persona_settings adds to a model_led write's card and result.
const ModelLedRetiredToolNote = " (model_led was retired and is treated as guided; its behaviour is part of autonomous, which only the owner can turn on in App or Web Settings)"

// OrchestrationPolicyCardText formats the owner confirmation card text for a persona_settings tier switch.
func OrchestrationPolicyCardText(l i18n.Lang, before, after string) string {
	return i18n.T(l, "assistant-settings_tool.change_orchestration_policy", i18n.Args{"before": before, "after": after})
}

// OrchestrationPolicyAppliedSummary describes the applied tier change returned to persona_settings callers.
func OrchestrationPolicyAppliedSummary(policy string) string {
	return OrchestrationPolicyKey + " is " + policy + " for new supervision turns and task checks"
}

// AutopullIdleAppliedSummary describes the applied autopull_idle_directions change returned to persona_settings callers.
func AutopullIdleAppliedSummary(key string, next bool) string {
	return key + " is " + boolWord(next) + " (active only when " + OrchestrationPolicyKey + " is " + OrchestrationAutonomous + " and auto_supervision_mode is all or outcomes)"
}

// AutopullReplenishAppliedSummary describes the applied autopull_replenish_idle_directions change returned to persona_settings callers.
func AutopullReplenishAppliedSummary(key string, next bool, supervisionModeAll, idleKey string) string {
	return key + " is " + boolWord(next) + " (active only when " + OrchestrationPolicyKey + " is " + OrchestrationAutonomous + ", auto_supervision_mode is " + supervisionModeAll + ", and " + idleKey + " is true)"
}

// PrioritizeOwnerRequestsAppliedSummary describes the applied prioritize_owner_requests change returned to persona_settings callers.
func PrioritizeOwnerRequestsAppliedSummary(key string, next bool) string {
	return key + " is " + boolWord(next) + " (when true, hub-verified owner-requested to-dos without an explicit owner priority override sort ahead of non-owner items across ready backlog hints, autopull, competing dispatch/retry queues, and priority-ordered views while honoring dependencies, due constraints, and admission limits)"
}

func boolWord(v bool) string {
	if v {
		return "true"
	}
	return "false"
}
