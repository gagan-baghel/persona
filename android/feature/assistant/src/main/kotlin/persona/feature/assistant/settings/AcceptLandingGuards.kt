package persona.feature.assistant.settings

import androidx.annotation.StringRes
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcon
import persona.feature.assistant.R

/**
 * The three independent, default-off deterministic acceptance-landing guard switches (#30002, #30007).
 * Each maps to its own optional boolean field on `GET` / `PUT /api/v1/assistant` and writes sparsely on toggle.
 */
internal enum class AcceptLandingGuardSwitch(
    val tag: String,
    @StringRes val title: Int,
    @StringRes val subtitle: Int,
) {
    GoalLandingCheck(
        tag = "governance-switch-accept-goal-landing-check",
        title = R.string.assistant_governance_accept_goal_landing_check,
        subtitle = R.string.assistant_governance_accept_goal_landing_check_caption,
    ),
    UnlandedFollowupRequired(
        tag = "governance-switch-accept-unlanded-followup-required",
        title = R.string.assistant_governance_accept_unlanded_followup_required,
        subtitle = R.string.assistant_governance_accept_unlanded_followup_required_caption,
    ),
    HandoffRequiresStructure(
        tag = "governance-switch-handoff-requires-structure",
        title = R.string.assistant_governance_handoff_requires_structure,
        subtitle = R.string.assistant_governance_handoff_requires_structure_caption,
    );

    fun icon(): PhIcon = when (this) {
        GoalLandingCheck -> PersonaIcons.goal
        UnlandedFollowupRequired -> PersonaIcons.followOn
        HandoffRequiresStructure -> PersonaIcons.workflow
    }

    /** Returns the hub-reported boolean, or null when omitted by an older hub (row stays hidden). */
    fun value(config: AssistantConfig): Boolean? = when (this) {
        GoalLandingCheck -> config.acceptGoalLandingCheck
        UnlandedFollowupRequired -> config.acceptUnlandedFollowupRequired
        HandoffRequiresStructure -> config.handoffRequiresStructure
    }

    /** Returns a sparse update payload containing only this switch field. */
    fun update(on: Boolean): AssistantConfigUpdate = when (this) {
        GoalLandingCheck -> AssistantConfigUpdate(acceptGoalLandingCheck = on)
        UnlandedFollowupRequired -> AssistantConfigUpdate(acceptUnlandedFollowupRequired = on)
        HandoffRequiresStructure -> AssistantConfigUpdate(handoffRequiresStructure = on)
    }

    fun with(config: AssistantConfig, on: Boolean?): AssistantConfig = when (this) {
        GoalLandingCheck -> config.copy(acceptGoalLandingCheck = on)
        UnlandedFollowupRequired -> config.copy(acceptUnlandedFollowupRequired = on)
        HandoffRequiresStructure -> config.copy(handoffRequiresStructure = on)
    }
}
